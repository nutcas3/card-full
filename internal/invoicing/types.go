package invoicing

import (
	"context"
	"errors"
	"time"

	"github.com/shopspring/decimal"
)

var (
	ErrInvalidInvoice      = errors.New("invoicing: invalid invoice")
	ErrInvalidTransition   = errors.New("invoicing: invalid status transition")
	ErrNotFound            = errors.New("invoicing: not found")
	ErrIdempotencyConflict = errors.New("invoicing: idempotency key conflict")
)

type Status string

const (
	StatusDraft     Status = "DRAFT"
	StatusFinalized Status = "FINALIZED"
	StatusSubmitted Status = "SUBMITTED"
	StatusAccepted  Status = "ACCEPTED"
	StatusRejected  Status = "REJECTED"
	StatusCancelled Status = "CANCELLED"
)

type Invoice struct {
	ID                 string          `json:"id"`
	IdempotencyKey     string          `json:"idempotency_key"`
	MerchantID         string          `json:"merchant_id"`
	CustomerTaxID      string          `json:"customer_tax_id,omitempty"`
	SequenceNumber     int64           `json:"sequence_number,omitempty"`
	AssetCode          string          `json:"asset_code"`
	Status             Status          `json:"status"`
	Subtotal           decimal.Decimal `json:"subtotal"`
	TaxTotal           decimal.Decimal `json:"tax_total"`
	Total              decimal.Decimal `json:"total"`
	AuthorityReference string          `json:"authority_reference,omitempty"`
	RequestHash        string          `json:"request_hash,omitempty"`
	RejectionReason    string          `json:"rejection_reason,omitempty"`
	Lines              []Line          `json:"lines,omitempty"`
	FinalizedAt        *time.Time      `json:"finalized_at,omitempty"`
	CreatedAt          time.Time       `json:"created_at"`
}

// Line is one invoice line. Exempt lines carry foundational financial-service
// amounts (interchange pass-through and similar exempt supplies); taxable
// lines carry gateway/acquiring/software/service amounts. Fee and tax
// references link back to the fee assessment and immutable tax calculation
// that priced the line.
type Line struct {
	ID               string          `json:"id,omitempty"`
	Sequence         int             `json:"sequence"`
	Description      string          `json:"description"`
	Amount           decimal.Decimal `json:"amount"`
	TaxAmount        decimal.Decimal `json:"tax_amount"`
	Exempt           bool            `json:"exempt"`
	FeeReferenceType string          `json:"fee_reference_type,omitempty"`
	FeeReferenceID   string          `json:"fee_reference_id,omitempty"`
	TaxCalculationID string          `json:"tax_calculation_id,omitempty"`
}

type CreateLineInput struct {
	Description      string          `json:"description"`
	Amount           decimal.Decimal `json:"amount"`
	TaxAmount        decimal.Decimal `json:"tax_amount"`
	Exempt           bool            `json:"exempt"`
	FeeReferenceType string          `json:"fee_reference_type,omitempty"`
	FeeReferenceID   string          `json:"fee_reference_id,omitempty"`
	TaxCalculationID string          `json:"tax_calculation_id,omitempty"`
}

type CreditNote struct {
	ID                 string          `json:"id"`
	IdempotencyKey     string          `json:"idempotency_key"`
	InvoiceID          string          `json:"invoice_id"`
	Amount             decimal.Decimal `json:"amount"`
	Reason             string          `json:"reason"`
	Status             string          `json:"status"`
	AuthorityReference string          `json:"authority_reference,omitempty"`
	RequestHash        string          `json:"request_hash,omitempty"`
	CreatedAt          time.Time       `json:"created_at"`
}

// Authority submission payloads and results.

type InvoiceSubmission struct {
	InvoiceID      string          `json:"invoice_id"`
	SequenceNumber int64           `json:"sequence_number"`
	CustomerTaxID  string          `json:"customer_tax_id"`
	AssetCode      string          `json:"asset_code"`
	Subtotal       decimal.Decimal `json:"subtotal"`
	TaxTotal       decimal.Decimal `json:"tax_total"`
	Total          decimal.Decimal `json:"total"`
	Lines          []Line          `json:"lines"`
}

type CreditNoteSubmission struct {
	CreditNoteID     string          `json:"credit_note_id"`
	InvoiceReference string          `json:"invoice_reference"`
	Amount           decimal.Decimal `json:"amount"`
	Reason           string          `json:"reason"`
}

type AuthorityInvoiceResult struct {
	AuthorityReference string `json:"authority_reference"`
	Accepted           bool   `json:"accepted"`
	RejectionReason    string `json:"rejection_reason,omitempty"`
}

type AuthoritySubmissionStatus struct {
	Accepted bool   `json:"accepted"`
	Rejected bool   `json:"rejected"`
	Reason   string `json:"reason,omitempty"`
}

type AuthorityCodes struct {
	ProductCodes []string  `json:"product_codes"`
	TaxTypes     []string  `json:"tax_types"`
	SyncedAt     time.Time `json:"synced_at"`
}

// TaxAuthorityClient is the eTIMS-style tax authority port. Kenya OSCU/VSCU
// initialization, device/branch metadata, and communication-key handling are
// adapter concerns; until certified credentials exist the fixture-backed
// simulator implements the same interface.
type TaxAuthorityClient interface {
	SubmitInvoice(ctx context.Context, invoice InvoiceSubmission) (AuthorityInvoiceResult, error)
	SubmitCreditNote(ctx context.Context, creditNote CreditNoteSubmission) (AuthorityInvoiceResult, error)
	Status(ctx context.Context, authorityReference string) (AuthoritySubmissionStatus, error)
	FetchCodes(ctx context.Context) (AuthorityCodes, error)
}
