package main

import (
	"context"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"full_card/internal/acquiring"
	"full_card/internal/authn"
	"full_card/internal/cardholder"
	"full_card/internal/config"
	"full_card/internal/database"
	"full_card/internal/events"
	"full_card/internal/fx"
	"full_card/internal/invoicing"
	"full_card/internal/issuing"
	"full_card/internal/ledger"
	"full_card/internal/payouts"
	"full_card/internal/reconciliation"
	"full_card/internal/server"
	"full_card/internal/settlement"
	"full_card/internal/stablecoin"
	"full_card/internal/tax"
)

func gracefulShutdown(apiServer *http.Server, done chan bool, cfg config.Config) {
	// Create context that listens for the interrupt signal from the OS.
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	// Listen for the interrupt signal.
	<-ctx.Done()

	log.Println("shutting down gracefully, press Ctrl+C again to force")
	stop() // Allow Ctrl+C to force shutdown

	// The context is used to inform the server it has a bounded time to finish
	// the request it is currently handling
	shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
	defer cancel()
	if err := apiServer.Shutdown(shutdownCtx); err != nil {
		log.Printf("Server forced to shutdown with error: %v", err)
	}

	log.Println("Server exiting")

	// Notify the main goroutine that the shutdown is complete
	done <- true
}

// sandboxPayoutService wires payout orchestration with the PesaLink
// simulator when the rail accounts are configured. The simulator is the only
// transport until participant credentials exist, so wiring is explicit.
func sandboxPayoutService(db database.Service, ledgerService *ledger.SQLService) *payouts.Service {
	debtor := os.Getenv("PESALINK_DEBTOR_ACCOUNT")
	clearingAccount := os.Getenv("PESALINK_CLEARING_ACCOUNT_ID")
	if debtor == "" || clearingAccount == "" {
		return nil
	}
	rail := payouts.NewPesaLinkRail(payouts.NewPesaLinkSimulator(), debtor)
	return payouts.NewService(db.DB(), ledgerService, nil, map[string]payouts.Rail{"PESALINK": rail}, map[string]string{"PESALINK": clearingAccount})
}

// sandboxAcquiringService wires the acquiring transaction service when the
// acquirer platform accounts are configured. Until the ISO 8583 switch
// adapter exists, authorizations are approved by the static sandbox adapter,
// which must be explicitly enabled because it approves everything upstream.
func sandboxAcquiringService(db database.Service, ledgerService *ledger.SQLService, taxEngine tax.Engine, taxStore *tax.SQLStore) *acquiring.Service {
	receivable := os.Getenv("ACQUIRER_SCHEME_RECEIVABLE_ACCOUNT_ID")
	revenue := os.Getenv("ACQUIRER_REVENUE_ACCOUNT_ID")
	liability := os.Getenv("ACQUIRER_TAX_LIABILITY_ACCOUNT_ID")
	if receivable == "" || revenue == "" || liability == "" || os.Getenv("ACQUIRING_STATIC_APPROVALS") != "true" {
		return nil
	}
	return acquiring.NewService(db.DB(), acquiring.NewSQLStore(db.DB()), ledgerService, acquiring.StaticAuthorizer{}, taxEngine, taxStore, acquiring.AcquirerAccounts{
		SchemeReceivableAccountID: receivable,
		RevenueAccountID:          revenue,
		TaxLiabilityAccountID:     liability,
	})
}

// sandboxFxService wires FX quotes and conversions when the house
// conversion positions are configured. Variance accounts capture realized
// gain/loss in the platform quote currency.
func sandboxFxService(db database.Service, ledgerService *ledger.SQLService) *fx.Service {
	gain := os.Getenv("FX_VARIANCE_GAIN_ACCOUNT_ID")
	loss := os.Getenv("FX_VARIANCE_LOSS_ACCOUNT_ID")
	usdCounterparty := os.Getenv("FX_USD_COUNTERPARTY_ACCOUNT_ID")
	if gain == "" || loss == "" || usdCounterparty == "" {
		return nil
	}
	counterparties := map[string]string{"USD": usdCounterparty}
	if kes := os.Getenv("FX_KES_COUNTERPARTY_ACCOUNT_ID"); kes != "" {
		counterparties["KES"] = kes
	}
	return fx.NewService(db.DB(), ledgerService, fx.Accounts{
		CounterpartyAccounts:  counterparties,
		VarianceGainAccountID: gain,
		VarianceLossAccountID: loss,
	})
}

// sandboxTreasuryService wires stablecoin treasury transfers with the
// provider simulator when the chain settlement accounts are configured.
// Production providers are gated on credentials and network certification.
func sandboxTreasuryService(db database.Service, ledgerService *ledger.SQLService) *stablecoin.Service {
	usdc := os.Getenv("TREASURY_USDC_SETTLEMENT_ACCOUNT_ID")
	if usdc == "" || os.Getenv("STABLECOIN_SIMULATOR") != "true" {
		return nil
	}
	return stablecoin.NewService(db.DB(), ledgerService, stablecoin.NewSimulator(), map[string]string{"USDC": usdc}, 12)
}

func treasuryServiceWithEvents(db database.Service, ledgerService *ledger.SQLService, emitter *events.Emitter) *stablecoin.Service {
	service := sandboxTreasuryService(db, ledgerService)
	if service != nil {
		service.WithEvents(emitter)
	}
	return service
}

func main() {
	migrateOnly := flag.Bool("migrate", false, "apply database migrations and exit")
	flag.Parse()

	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("load configuration: %v", err)
	}

	db := database.NewWithDSN(cfg.Database.DSN())
	defer func() {
		if err := db.Close(); err != nil {
			log.Printf("close database: %v", err)
		}
	}()

	if *migrateOnly {
		if err := database.RunMigrations(context.Background(), db, cfg.MigrationsPath); err != nil {
			log.Fatalf("run migrations: %v", err)
		}
		log.Println("migrations applied")
		return
	}

	taxEngine, err := tax.NewFileEngine(cfg.TaxRulesPath)
	if err != nil {
		log.Fatalf("load tax rule packages: %v", err)
	}

	ledgerService := ledger.NewSQLService(db.DB())
	cardStore := issuing.NewSQLStore(db.DB())
	decisionService := issuing.NewDecisionService(db.DB(), cardStore, ledgerService)
	taxStore := tax.NewSQLStore(db.DB())

	merchantStore := acquiring.NewSQLStore(db.DB())
	payoutService := sandboxPayoutService(db, ledgerService)
	settlementService := settlement.NewService(db.DB(), ledgerService, settlement.MerchantResolver(func(ctx context.Context, id string) (settlement.Merchant, error) {
		merchant, err := merchantStore.GetMerchant(ctx, id)
		if err != nil {
			return settlement.Merchant{}, err
		}
		return settlement.Merchant{
			ID:                  merchant.ID,
			SettlementAccountID: merchant.SettlementAccountID,
			ReserveAccountID:    merchant.ReserveAccountID,
			AssetCode:           "KES",
		}, nil
	}), payoutService)

	// Authentication is enforced by default; AUTH_DISABLED=true is an
	// explicit development escape hatch, never acceptable in production.
	var authenticator authn.Authenticator
	if os.Getenv("AUTH_DISABLED") != "true" {
		apiKeys := authn.NewAPIKeyAuthenticator(db.DB())
		authenticator = apiKeys
		// OIDC composes with API keys when configured: services keep keys,
		// operators use the identity provider.
		if issuer, audience, jwksURL := os.Getenv("OIDC_ISSUER"), os.Getenv("OIDC_AUDIENCE"), os.Getenv("OIDC_JWKS_URL"); issuer != "" && audience != "" && jwksURL != "" {
			authenticator = authn.ChainAuthenticator{Authenticators: []authn.Authenticator{apiKeys, authn.NewOIDCAuthenticator(issuer, audience, jwksURL)}}
		}
	}

	// Domain-event emission: modules enqueue lifecycle events into the
	// outbox at state transitions; the dispatcher delivers at-least-once.
	outbox := events.NewSQLOutbox(db.DB())
	emitter := events.NewEmitter(outbox)
	payoutService.WithEvents(emitter)
	settlementService.WithEvents(emitter)
	acquiringService := sandboxAcquiringService(db, ledgerService, taxEngine, taxStore)
	if acquiringService != nil {
		acquiringService.WithEvents(emitter)
	}

	apiServer := server.NewServer(cfg, server.Dependencies{
		Authenticator:  authenticator,
		Callbacks:      server.CallbackSecretsFromEnv(),
		Audit:          server.NewSQLAuditStore(db.DB()),
		Database:       db,
		TaxEngine:      taxEngine,
		TaxStore:       taxStore,
		Parties:        cardholder.NewSQLStore(db.DB()),
		Cards:          cardStore,
		Authorizations: decisionService,
		Merchants:      merchantStore,
		Acquiring:      acquiringService,
		Payouts:        payoutService,
		Settlements:    settlementService,
		Invoicing:      invoicing.NewService(db.DB(), invoicing.NewSimulator()),
		Reconciliation: reconciliation.NewService(db.DB(), os.Getenv("RECONCILIATION_SUSPENSE_ACCOUNT_ID")),
		Fx:             sandboxFxService(db, ledgerService),
		Treasury:       treasuryServiceWithEvents(db, ledgerService, emitter),
	})

	// Outbox dispatcher: at-least-once delivery. Signed webhook delivery is
	// configured through WEBHOOK_SECRET plus WEBHOOK_ENDPOINTS entries of the
	// form prefix=url comma-separated (empty prefix is the catch-all);
	// without them the structured-log publisher keeps events flowing.
	var publisher events.Publisher = events.LogPublisher{}
	if secret, endpoints := os.Getenv("WEBHOOK_SECRET"), os.Getenv("WEBHOOK_ENDPOINTS"); secret != "" && endpoints != "" {
		mapping := map[string]string{}
		for _, entry := range strings.Split(endpoints, ",") {
			prefix, url, _ := strings.Cut(entry, "=")
			mapping[strings.TrimSpace(prefix)] = strings.TrimSpace(url)
		}
		publisher = events.NewWebhookPublisher(secret, mapping)
	}
	outboxDispatcher := events.NewDispatcher(outbox, publisher)
	dispatcherCtx, stopDispatcher := context.WithCancel(context.Background())
	defer stopDispatcher()
	go outboxDispatcher.Run(dispatcherCtx)

	// Create a done channel to signal when the shutdown is complete
	done := make(chan bool, 1)

	// Run graceful shutdown in a separate goroutine
	go gracefulShutdown(apiServer, done, cfg)

	err = apiServer.ListenAndServe()
	if err != nil && err != http.ErrServerClosed {
		log.Fatalf("http server error: %s", err)
	}

	// Wait for the graceful shutdown to complete
	<-done
	log.Println("Graceful shutdown complete.")
}
