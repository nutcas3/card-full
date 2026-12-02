package main

import (
	"context"
	"flag"
	"log"
	"net/http"
	"os/signal"
	"syscall"

	"full_card/internal/cardholder"
	"full_card/internal/config"
	"full_card/internal/database"
	"full_card/internal/issuing"
	"full_card/internal/ledger"
	"full_card/internal/server"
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

	apiServer := server.NewServer(cfg, server.Dependencies{
		Database:       db,
		TaxEngine:      taxEngine,
		TaxStore:       tax.NewSQLStore(db.DB()),
		Parties:        cardholder.NewSQLStore(db.DB()),
		Cards:          cardStore,
		Authorizations: decisionService,
	})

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
