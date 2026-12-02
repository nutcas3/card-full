package invoicing

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	"github.com/shopspring/decimal"
	"github.com/uptrace/bun"
)

type CreateInvoiceRequest struct {
	IdempotencyKey string            `json:"idempotency_key"`
	MerchantID     string            `json:"merchant_id"`
	CustomerTaxID  string            `json:"customer_tax_id,omitempty"`
	AssetCode      string            `json:"asset_code"`
	Lines          []CreateLineInput `json:"lines"`
}

type Service struct {
	db        *bun.DB
	authority TaxAuthorityClient
}

func NewService(db *bun.DB, authority TaxAuthorityClient) *Service {
	return &Service{db: db, authority: authority}
}

func hashInvoiceRequest(request CreateInvoiceRequest) string {
	var amounts []string
	for _, line := range request.Lines {
		amounts = append(amounts, line.Description+":"+line.Amount.String()+":"+line.TaxAmount.String())
	}
	sum := sha256.Sum256([]byte(strings.Join(append([]string{
		"invoice", request.IdempotencyKey, request.MerchantID, request.CustomerTaxID, request.AssetCode,
	}, amounts...), "|")))
	return hex.EncodeToString(sum[:])
}

// Create validates and persists a draft invoice. Financial mutations happen
// at finalize time; drafts may be corrected by creating a new draft.
func (s *Service) Create(ctx context.Context, request CreateInvoiceRequest) (Invoice, error) {
	if request.IdempotencyKey == "" || request.MerchantID == "" || request.AssetCode == "" || len(request.Lines) == 0 {
		return Invoice{}, fmt.Errorf("%w: key, merchant, asset and at least one line are required", ErrInvalidInvoice)
	}
	var subtotal, taxTotal decimal.Decimal
	for index, line := range request.Lines {
		if line.Description == "" || line.Amount.IsNegative() || line.TaxAmount.IsNegative() {
			return Invoice{}, fmt.Errorf("%w: line %d needs a description and non-negative amounts", ErrInvalidInvoice, index+1)
		}
		if line.Exempt && line.TaxAmount.IsPositive() {
			return Invoice{}, fmt.Errorf("%w: exempt line %d cannot carry tax", ErrInvalidInvoice, index+1)
		}
		subtotal = subtotal.Add(line.Amount)
		taxTotal = taxTotal.Add(line.TaxAmount)
	}
	requestHash := hashInvoiceRequest(request)
	if existing, err := s.invoiceByKey(ctx, request.IdempotencyKey); err == nil {
		if existing.RequestHash != requestHash {
			return Invoice{}, fmt.Errorf("%w: invoice key %s reused with a different payload", ErrIdempotencyConflict, request.IdempotencyKey)
		}
		return existing, nil
	}
	var invoice Invoice
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		row := tx.QueryRowContext(ctx, `
			INSERT INTO invoices (idempotency_key, merchant_id, customer_tax_id, asset_code, status, subtotal, tax_total, total, request_hash)
			VALUES (?, ?::uuid, ?, ?, 'DRAFT', ?, ?, ?, ?)
			RETURNING id::text, created_at`,
			request.IdempotencyKey, request.MerchantID, nullableString(request.CustomerTaxID), request.AssetCode,
			subtotal, taxTotal, subtotal.Add(taxTotal), requestHash)
		if err := row.Scan(&invoice.ID, &invoice.CreatedAt); err != nil {
			return err
		}
		for index, line := range request.Lines {
			if _, err := tx.ExecContext(ctx, `
				INSERT INTO invoice_lines (invoice_id, sequence, description, amount, tax_amount, exempt, fee_reference_type, fee_reference_id, tax_calculation_id)
				VALUES (?::uuid, ?, ?, ?, ?, ?, ?, ?, ?::uuid)`,
				invoice.ID, index+1, line.Description, line.Amount, line.TaxAmount, line.Exempt,
				nullableString(line.FeeReferenceType), nullableString(line.FeeReferenceID), nullableUUID(line.TaxCalculationID)); err != nil {
				return fmt.Errorf("insert line %d: %w", index+1, err)
			}
		}
		return nil
	})
	if err != nil {
		if strings.Contains(err.Error(), "duplicate key") {
			if existing, lookupErr := s.invoiceByKey(ctx, request.IdempotencyKey); lookupErr == nil {
				return existing, nil
			}
			return Invoice{}, fmt.Errorf("%w: invoice key %s reused", ErrIdempotencyConflict, request.IdempotencyKey)
		}
		return Invoice{}, fmt.Errorf("create invoice: %w", err)
	}
	return s.Get(ctx, invoice.ID)
}

// Finalize assigns the gapless sequence number and freezes the invoice.
func (s *Service) Finalize(ctx context.Context, invoiceID string) (Invoice, error) {
	invoice, err := s.Get(ctx, invoiceID)
	if err != nil {
		return Invoice{}, err
	}
	if invoice.Status == StatusFinalized {
		return invoice, nil
	}
	if invoice.Status != StatusDraft {
		return Invoice{}, fmt.Errorf("%w: cannot finalize invoice in %s", ErrInvalidTransition, invoice.Status)
	}
	if !invoice.Total.IsPositive() {
		return Invoice{}, fmt.Errorf("%w: cannot finalize a zero-total invoice", ErrInvalidInvoice)
	}
	err = s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		var sequence int64
		if err := tx.QueryRowContext(ctx, `UPDATE invoice_sequences SET next_number = next_number + 1 WHERE id = 1 RETURNING next_number - 1`).Scan(&sequence); err != nil {
			return fmt.Errorf("assign invoice sequence: %w", err)
		}
		result, err := tx.ExecContext(ctx, `
			UPDATE invoices SET sequence_number = ?, status = 'FINALIZED', finalized_at = NOW(), updated_at = NOW()
			WHERE id = ?::uuid AND status = 'DRAFT'`, sequence, invoiceID)
		if err != nil {
			return err
		}
		affected, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if affected == 0 {
			return fmt.Errorf("%w: invoice %s already finalized concurrently", ErrInvalidTransition, invoiceID)
		}
		return nil
	})
	if err != nil {
		return Invoice{}, err
	}
	return s.Get(ctx, invoiceID)
}

// Submit sends a finalized invoice to the tax authority through the adapter
// and records the outcome. Resubmission of an already-accepted invoice is a
// no-op; rejected invoices stay rejected and require a credit note plus a new
// invoice rather than mutation.
func (s *Service) Submit(ctx context.Context, invoiceID string) (Invoice, error) {
	invoice, err := s.Get(ctx, invoiceID)
	if err != nil {
		return Invoice{}, err
	}
	switch invoice.Status {
	case StatusAccepted, StatusSubmitted:
		return invoice, nil
	case StatusFinalized:
	default:
		return Invoice{}, fmt.Errorf("%w: cannot submit invoice in %s", ErrInvalidTransition, invoice.Status)
	}
	if s.authority == nil {
		return Invoice{}, fmt.Errorf("%w: no tax authority client configured", ErrInvalidInvoice)
	}
	lines, err := s.lines(ctx, invoice.ID)
	if err != nil {
		return Invoice{}, err
	}
	result, err := s.authority.SubmitInvoice(ctx, InvoiceSubmission{
		InvoiceID:      invoice.ID,
		SequenceNumber: invoice.SequenceNumber,
		CustomerTaxID:  invoice.CustomerTaxID,
		AssetCode:      invoice.AssetCode,
		Subtotal:       invoice.Subtotal,
		TaxTotal:       invoice.TaxTotal,
		Total:          invoice.Total,
		Lines:          lines,
	})
	if err != nil {
		return Invoice{}, fmt.Errorf("submit invoice to authority: %w", err)
	}
	status := StatusSubmitted
	if result.Accepted {
		status = StatusAccepted
	} else if result.RejectionReason != "" {
		status = StatusRejected
	}
	if _, err := s.db.ExecContext(ctx, `
		UPDATE invoices SET status = ?, authority_reference = ?, rejection_reason = ?, updated_at = NOW() WHERE id = ?::uuid`,
		string(status), nullableString(result.AuthorityReference), nullableString(result.RejectionReason), invoice.ID); err != nil {
		return Invoice{}, fmt.Errorf("record authority outcome: %w", err)
	}
	return s.Get(ctx, invoiceID)
}

// IssueCreditNote corrects a finalized-or-submitted invoice. Credit notes are
// the only correction mechanism: finalized invoices are immutable.
func (s *Service) IssueCreditNote(ctx context.Context, idempotencyKey, invoiceID string, amount decimal.Decimal, reason string) (CreditNote, error) {
	if idempotencyKey == "" || !amount.IsPositive() || reason == "" {
		return CreditNote{}, fmt.Errorf("%w: key, positive amount and reason are required", ErrInvalidInvoice)
	}
	if existing, err := s.creditNoteByKey(ctx, idempotencyKey); err == nil {
		return existing, nil
	}
	invoice, err := s.Get(ctx, invoiceID)
	if err != nil {
		return CreditNote{}, err
	}
	switch invoice.Status {
	case StatusFinalized, StatusSubmitted, StatusAccepted:
	default:
		return CreditNote{}, fmt.Errorf("%w: cannot credit-note invoice in %s", ErrInvalidTransition, invoice.Status)
	}
	if amount.GreaterThan(invoice.Total) {
		return CreditNote{}, fmt.Errorf("%w: credit note exceeds invoice total", ErrInvalidInvoice)
	}
	var note CreditNote
	err = s.db.QueryRowContext(ctx, `
		INSERT INTO credit_notes (idempotency_key, invoice_id, amount, reason, status)
		VALUES (?, ?::uuid, ?, ?, 'FINALIZED')
		RETURNING id::text, created_at`, idempotencyKey, invoiceID, amount, reason).Scan(&note.ID, &note.CreatedAt)
	if err != nil {
		if strings.Contains(err.Error(), "duplicate key") {
			return s.creditNoteByKey(ctx, idempotencyKey)
		}
		return CreditNote{}, fmt.Errorf("create credit note: %w", err)
	}
	if s.authority != nil && invoice.AuthorityReference != "" {
		result, err := s.authority.SubmitCreditNote(ctx, CreditNoteSubmission{
			CreditNoteID:     note.ID,
			InvoiceReference: invoice.AuthorityReference,
			Amount:           amount,
			Reason:           reason,
		})
		if err != nil {
			return CreditNote{}, fmt.Errorf("submit credit note to authority: %w", err)
		}
		status := "SUBMITTED"
		if result.Accepted {
			status = "ACCEPTED"
		} else if result.RejectionReason != "" {
			status = "REJECTED"
		}
		if _, err := s.db.ExecContext(ctx, `UPDATE credit_notes SET status = ?, authority_reference = ?, updated_at = NOW() WHERE id = ?::uuid`,
			status, nullableString(result.AuthorityReference), note.ID); err != nil {
			return CreditNote{}, err
		}
	}
	return s.creditNoteByKey(ctx, idempotencyKey)
}

func (s *Service) Get(ctx context.Context, invoiceID string) (Invoice, error) {
	invoice, err := scanInvoice(s.db.QueryRowContext(ctx, `SELECT `+invoiceColumns+` FROM invoices WHERE id = ?::uuid`, invoiceID))
	if err == sql.ErrNoRows {
		return Invoice{}, fmt.Errorf("%w: invoice %s", ErrNotFound, invoiceID)
	}
	if err != nil {
		return Invoice{}, err
	}
	lines, err := s.lines(ctx, invoice.ID)
	if err != nil {
		return Invoice{}, err
	}
	invoice.Lines = lines
	return invoice, nil
}

func (s *Service) invoiceByKey(ctx context.Context, key string) (Invoice, error) {
	invoice, err := scanInvoice(s.db.QueryRowContext(ctx, `SELECT `+invoiceColumns+` FROM invoices WHERE idempotency_key = ?`, key))
	if err == sql.ErrNoRows {
		return Invoice{}, fmt.Errorf("%w: key %s", ErrNotFound, key)
	}
	return invoice, err
}

func (s *Service) lines(ctx context.Context, invoiceID string) ([]Line, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id::text, sequence, description, amount, tax_amount, exempt, COALESCE(fee_reference_type, ''), COALESCE(fee_reference_id, ''), COALESCE(tax_calculation_id::text, '')
		FROM invoice_lines WHERE invoice_id = ?::uuid ORDER BY sequence`, invoiceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var lines []Line
	for rows.Next() {
		var line Line
		if err := rows.Scan(&line.ID, &line.Sequence, &line.Description, &line.Amount, &line.TaxAmount, &line.Exempt, &line.FeeReferenceType, &line.FeeReferenceID, &line.TaxCalculationID); err != nil {
			return nil, err
		}
		lines = append(lines, line)
	}
	return lines, rows.Err()
}

func (s *Service) creditNoteByKey(ctx context.Context, key string) (CreditNote, error) {
	var note CreditNote
	err := s.db.QueryRowContext(ctx, `
		SELECT id::text, idempotency_key, invoice_id::text, amount, reason, status, COALESCE(authority_reference, ''), created_at
		FROM credit_notes WHERE idempotency_key = ?`, key).Scan(
		&note.ID, &note.IdempotencyKey, &note.InvoiceID, &note.Amount, &note.Reason, &note.Status, &note.AuthorityReference, &note.CreatedAt)
	if err == sql.ErrNoRows {
		return CreditNote{}, fmt.Errorf("%w: credit note %s", ErrNotFound, key)
	}
	return note, err
}

const invoiceColumns = `id::text, idempotency_key, merchant_id::text, COALESCE(customer_tax_id, ''), COALESCE(sequence_number, 0), asset_code, status, subtotal, tax_total, total, COALESCE(authority_reference, ''), COALESCE(rejection_reason, ''), request_hash, finalized_at, created_at`

func scanInvoice(row interface{ Scan(...any) error }) (Invoice, error) {
	var invoice Invoice
	var status string
	var finalizedAt *time.Time
	if err := row.Scan(
		&invoice.ID, &invoice.IdempotencyKey, &invoice.MerchantID, &invoice.CustomerTaxID, &invoice.SequenceNumber,
		&invoice.AssetCode, &status, &invoice.Subtotal, &invoice.TaxTotal, &invoice.Total,
		&invoice.AuthorityReference, &invoice.RejectionReason, &invoice.RequestHash, &finalizedAt, &invoice.CreatedAt,
	); err != nil {
		return Invoice{}, err
	}
	invoice.Status = Status(status)
	invoice.FinalizedAt = finalizedAt
	return invoice, nil
}

func nullableString(value string) any {
	if value == "" {
		return nil
	}
	return value
}

func nullableUUID(value string) any {
	if value == "" {
		return nil
	}
	return value
}
