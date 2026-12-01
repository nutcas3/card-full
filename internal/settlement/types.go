package settlement

import (
	"context"
	"errors"
	"time"

	"github.com/shopspring/decimal"
)

type Status string

const (
	StatusOpen      Status = "OPEN"
	StatusGenerated Status = "GENERATED"
	StatusSubmitted Status = "SUBMITTED"
	StatusSettled   Status = "SETTLED"
	StatusFailed    Status = "FAILED"
)

type Obligation struct {
	ID           string          `json:"id"`
	Counterparty string          `json:"counterparty"`
	Rail         string          `json:"rail"`
	Amount       decimal.Decimal `json:"amount"`
	Asset        string          `json:"asset"`
	DueAt        time.Time       `json:"due_at"`
	Status       Status          `json:"status"`
}

type Batch struct {
	ID          string       `json:"id"`
	Rail        string       `json:"rail"`
	Asset       string       `json:"asset"`
	Status      Status       `json:"status"`
	Obligations []Obligation `json:"obligations"`
	CreatedAt   time.Time    `json:"created_at"`
}

type Service interface {
	Generate(ctx context.Context, rail, asset string, cutoff time.Time) (Batch, error)
}

var ErrNotImplemented = errors.New("settlement service is not implemented yet")

type StarterService struct{}

func (StarterService) Generate(context.Context, string, string, time.Time) (Batch, error) {
	return Batch{}, ErrNotImplemented
}
