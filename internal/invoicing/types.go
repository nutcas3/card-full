package invoicing

import (
	"context"
	"errors"
	"time"

	"github.com/shopspring/decimal"
)

type InvoiceStatus string

const (
	InvoiceStatusDraft     InvoiceStatus = "DRAFT"
	InvoiceStatusFinalized InvoiceStatus = "FINALIZED"
	InvoiceStatusSubmitted InvoiceStatus = "SUBMITTED"
	InvoiceStatusAccepted  InvoiceStatus = "ACCEPTED"
	InvoiceStatusRejected  InvoiceStatus = "REJECTED"
)

type Line struct {
	Description     string          `json:"description"`
	FeeAssessmentID string          `json:"fee_assessment_id,omitempty"`
	NetAmount       decimal.Decimal `json:"net_amount"`
	TaxAmount       decimal.Decimal `json:"tax_amount"`
	GrossAmount     decimal.Decimal `json:"gross_amount"`
	Currency        string          `json:"currency"`
}

type Invoice struct {
	ID                 string        `json:"id"`
	Number             string        `json:"number"`
	CustomerID         string        `json:"customer_id"`
	Status             InvoiceStatus `json:"status"`
	Lines              []Line        `json:"lines"`
	AuthorityReference string        `json:"authority_reference,omitempty"`
	CreatedAt          time.Time     `json:"created_at"`
	FinalizedAt        time.Time     `json:"finalized_at,omitempty"`
}

type AuthoritySubmission struct {
	InvoiceID string `json:"invoice_id"`
	Payload   []byte `json:"payload"`
}

type AuthorityResult struct {
	Reference string `json:"reference"`
	Status    string `json:"status"`
	Raw       []byte `json:"raw,omitempty"`
}

type TaxAuthorityClient interface {
	SubmitInvoice(ctx context.Context, submission AuthoritySubmission) (AuthorityResult, error)
	Status(ctx context.Context, authorityReference string) (AuthorityResult, error)
}

var ErrNotImplemented = errors.New("tax authority client is not implemented yet")

type StarterAuthorityClient struct{}

func (StarterAuthorityClient) SubmitInvoice(context.Context, AuthoritySubmission) (AuthorityResult, error) {
	return AuthorityResult{}, ErrNotImplemented
}
func (StarterAuthorityClient) Status(context.Context, string) (AuthorityResult, error) {
	return AuthorityResult{}, ErrNotImplemented
}
