package issuing

import (
	"context"
	"errors"
	"time"

	"github.com/shopspring/decimal"
)

type CardStatus string

const (
	CardStatusPending    CardStatus = "PENDING"
	CardStatusActive     CardStatus = "ACTIVE"
	CardStatusFrozen     CardStatus = "FROZEN"
	CardStatusTerminated CardStatus = "TERMINATED"
	CardStatusExpired    CardStatus = "EXPIRED"
	CardStatusReplaced   CardStatus = "REPLACED"
)

type Controls struct {
	AllowedMCCs        []string `json:"allowed_mccs,omitempty"`
	BlockedMCCs        []string `json:"blocked_mccs,omitempty"`
	AllowedCountries   []string `json:"allowed_countries,omitempty"`
	OnlineEnabled      bool     `json:"online_enabled"`
	ContactlessEnabled bool     `json:"contactless_enabled"`
	ATMEnabled         bool     `json:"atm_enabled"`
}

type Card struct {
	ID              string     `json:"id"`
	ProgramID       string     `json:"program_id"`
	PartyID         string     `json:"party_id"`
	LedgerAccountID string     `json:"ledger_account_id"`
	BIN             string     `json:"bin"`
	Last4           string     `json:"last4"`
	TokenRef        string     `json:"token_ref"`
	Status          CardStatus `json:"status"`
	Controls        Controls   `json:"controls"`
	CreatedAt       time.Time  `json:"created_at"`
	UpdatedAt       time.Time  `json:"updated_at"`
}

type AuthorizationRequest struct {
	CardID   string          `json:"card_id"`
	Amount   decimal.Decimal `json:"amount"`
	Currency string          `json:"currency"`
	MCC      string          `json:"mcc"`
	Country  string          `json:"country"`
	STAN     string          `json:"stan"`
	RRN      string          `json:"rrn"`
}

type Decision struct {
	Approved     bool   `json:"approved"`
	ResponseCode string `json:"response_code"`
	Reason       string `json:"reason,omitempty"`
}

type DecisionService interface {
	Authorize(ctx context.Context, req AuthorizationRequest) (Decision, error)
}

var ErrNotImplemented = errors.New("issuing decision service is not implemented yet")

type StarterDecisionService struct{}

func (StarterDecisionService) Authorize(context.Context, AuthorizationRequest) (Decision, error) {
	return Decision{}, ErrNotImplemented
}
