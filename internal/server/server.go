package server

import (
	"context"
	"fmt"
	"net/http"
	"time"

	_ "github.com/joho/godotenv/autoload"

	"full_card/internal/acquiring"
	"full_card/internal/cardholder"
	"full_card/internal/config"
	"full_card/internal/database"
	"full_card/internal/issuing"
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

type acquiringService interface {
	Authorize(ctx context.Context, request acquiring.AuthorizeRequest) (acquiring.Transaction, error)
	Capture(ctx context.Context, request acquiring.CaptureRequest) (acquiring.Transaction, error)
	Reverse(ctx context.Context, idempotencyKey, transactionID string) (acquiring.Transaction, error)
	Refund(ctx context.Context, request acquiring.RefundRequest) (acquiring.Transaction, error)
	Transaction(ctx context.Context, id string) (acquiring.Transaction, error)
}

type Dependencies struct {
	Database       database.Service
	TaxEngine      tax.Engine
	TaxStore       tax.LiabilityReader
	Parties        partyStore
	Cards          cardStore
	Authorizations authorizationReader
	Merchants      merchantStore
	Acquiring      acquiringService
}

type Server struct {
	port int
	cfg  config.Config

	taxEngine      tax.Engine
	taxStore       tax.LiabilityReader
	parties        partyStore
	cards          cardStore
	authorizations authorizationReader
	merchants      merchantStore
	acquiring      acquiringService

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
		taxEngine:      deps.TaxEngine,
		taxStore:       deps.TaxStore,
		parties:        deps.Parties,
		cards:          deps.Cards,
		authorizations: deps.Authorizations,
		merchants:      deps.Merchants,
		acquiring:      deps.Acquiring,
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
