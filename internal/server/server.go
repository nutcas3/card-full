package server

import (
	"context"
	"fmt"
	"github.com/shopspring/decimal"
	"net/http"
	"time"

	_ "github.com/joho/godotenv/autoload"

	"full_card/internal/acquiring"
	"full_card/internal/authn"
	"full_card/internal/cardholder"
	"full_card/internal/config"
	"full_card/internal/database"
	"full_card/internal/fx"
	"full_card/internal/invoicing"
	"full_card/internal/issuing"
	"full_card/internal/payouts"
	"full_card/internal/platformhttp"
	"full_card/internal/reconciliation"
	"full_card/internal/settlement"
	"full_card/internal/stablecoin"
	"full_card/internal/tax"
)

type partyStore interface {
	CreateParty(ctx context.Context, input cardholder.CreatePartyInput) (cardholder.Party, error)
}

type cardStore interface {
	CreateCard(ctx context.Context, input issuing.CreateCardInput) (issuing.Card, error)
	UpdateCardStatus(ctx context.Context, id string, status issuing.CardStatus) (issuing.Card, error)
	UpdateControls(ctx context.Context, id string, controls issuing.Controls) (issuing.Card, error)
}

type authorizationReader interface {
	GetAuthorization(ctx context.Context, id string) (issuing.Authorization, error)
}

type merchantStore interface {
	CreateMerchant(ctx context.Context, input acquiring.CreateMerchantInput) (acquiring.Merchant, error)
	UpdateMerchantStatus(ctx context.Context, id string, status acquiring.MerchantStatus) (acquiring.Merchant, error)
	CreateFeeSchedule(ctx context.Context, merchantID string, input acquiring.CreateFeeScheduleInput) (acquiring.FeeSchedule, error)
}

type payoutService interface {
	Create(ctx context.Context, request payouts.CreateRequest) (payouts.Payout, error)
	Get(ctx context.Context, payoutID string) (payouts.Payout, error)
	Refresh(ctx context.Context, payoutID string) (payouts.Payout, error)
	ByProviderReference(ctx context.Context, reference string) (payouts.Payout, error)
}

type settlementService interface {
	Generate(ctx context.Context, request settlement.GenerateRequest) (settlement.Batch, error)
	Get(ctx context.Context, batchID string) (settlement.Batch, error)
	Refresh(ctx context.Context, batchID string) (settlement.Batch, error)
	Position(ctx context.Context, merchantID string) (settlement.Position, error)
	PlatformPosition(ctx context.Context) ([]settlement.AssetPosition, error)
}

type invoicingService interface {
	Create(ctx context.Context, request invoicing.CreateInvoiceRequest) (invoicing.Invoice, error)
	Finalize(ctx context.Context, invoiceID string) (invoicing.Invoice, error)
	Submit(ctx context.Context, invoiceID string) (invoicing.Invoice, error)
	IssueCreditNote(ctx context.Context, idempotencyKey, invoiceID string, amount decimal.Decimal, reason string) (invoicing.CreditNote, error)
	Get(ctx context.Context, invoiceID string) (invoicing.Invoice, error)
}

type reconciliationService interface {
	RunAcquiring(ctx context.Context, idempotencyKey string, periodStart, periodEnd time.Time) (reconciliation.Run, error)
	RunTreasury(ctx context.Context, idempotencyKey string, periodStart, periodEnd time.Time) (reconciliation.Run, error)
	RunByID(ctx context.Context, runID string) (reconciliation.Run, error)
	BreaksForRun(ctx context.Context, runID string) ([]reconciliation.Break, error)
	ResolveBreak(ctx context.Context, breakID, resolution, correctionJournalID string) (reconciliation.Break, error)
	IngestEvidence(ctx context.Context, evidence reconciliation.Evidence) (reconciliation.Evidence, error)
}

type fxService interface {
	CreateQuote(ctx context.Context, request fx.CreateQuoteRequest) (fx.Quote, error)
	Convert(ctx context.Context, request fx.ConvertRequest) (fx.Conversion, error)
}

type treasuryService interface {
	Initiate(ctx context.Context, request stablecoin.InitiateRequest) (stablecoin.Transfer, error)
	Get(ctx context.Context, transferID string) (stablecoin.Transfer, error)
	Refresh(ctx context.Context, transferID string) (stablecoin.Transfer, error)
	ByProviderReference(ctx context.Context, reference string) (stablecoin.Transfer, error)
}

type acquiringService interface {
	Authorize(ctx context.Context, request acquiring.AuthorizeRequest) (acquiring.Transaction, error)
	Capture(ctx context.Context, request acquiring.CaptureRequest) (acquiring.Transaction, error)
	Reverse(ctx context.Context, idempotencyKey, transactionID string) (acquiring.Transaction, error)
	Refund(ctx context.Context, request acquiring.RefundRequest) (acquiring.Transaction, error)
	Transaction(ctx context.Context, id string) (acquiring.Transaction, error)
}

type Dependencies struct {
	Callbacks      callbackConfig
	Authenticator  authn.Authenticator
	Audit          AuditStore
	Database       database.Service
	TaxEngine      tax.Engine
	TaxStore       tax.LiabilityReader
	Parties        partyStore
	Cards          cardStore
	Authorizations authorizationReader
	Merchants      merchantStore
	Acquiring      acquiringService
	Payouts        payoutService
	Settlements    settlementService
	Invoicing      invoicingService
	Reconciliation reconciliationService
	Fx             fxService
	Treasury       treasuryService
}

type Server struct {
	callbacks callbackConfig
	port      int
	cfg       config.Config

	rateLimiter   *platformhttp.RateLimiter
	authenticator authn.Authenticator
	audit         AuditStore

	taxEngine      tax.Engine
	taxStore       tax.LiabilityReader
	parties        partyStore
	cards          cardStore
	authorizations authorizationReader
	merchants      merchantStore
	acquiring      acquiringService
	payouts        payoutService
	settlements    settlementService
	invoicing      invoicingService
	reconciliation reconciliationService
	fx             fxService
	treasury       treasuryService

	db database.Service
}

func NewServer(cfg config.Config, deps Dependencies) *http.Server {
	if deps.Database == nil {
		deps.Database = database.New()
	}
	if deps.TaxEngine == nil {
		deps.TaxEngine = tax.StarterEngine{}
	}
	newServer := &Server{
		port:           cfg.Port,
		cfg:            cfg,
		rateLimiter:    platformhttp.NewRateLimiter(100, time.Second),
		authenticator:  deps.Authenticator,
		audit:          deps.Audit,
		taxEngine:      deps.TaxEngine,
		taxStore:       deps.TaxStore,
		parties:        deps.Parties,
		cards:          deps.Cards,
		authorizations: deps.Authorizations,
		merchants:      deps.Merchants,
		acquiring:      deps.Acquiring,
		payouts:        deps.Payouts,
		settlements:    deps.Settlements,
		invoicing:      deps.Invoicing,
		reconciliation: deps.Reconciliation,
		fx:             deps.Fx,
		treasury:       deps.Treasury,
		callbacks:      deps.Callbacks,
		db:             deps.Database,
	}

	// Declare Server config
	server := &http.Server{
		Addr:         fmt.Sprintf(":%d", newServer.port),
		Handler:      newServer.Routes(),
		IdleTimeout:  time.Minute,
		ReadTimeout:  10 * time.Second,
		WriteTimeout: 30 * time.Second,
	}

	return server
}
