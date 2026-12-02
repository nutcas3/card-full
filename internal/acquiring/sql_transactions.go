package acquiring

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/shopspring/decimal"
	"github.com/uptrace/bun"
)

func saveTransaction(ctx context.Context, conn bun.IConn, txn Transaction) (Transaction, error) {
	row := conn.QueryRowContext(ctx, `
		INSERT INTO acquiring_transactions (
			idempotency_key, merchant_id, amount, asset_code, status, approval_code, response_code,
			stan, rrn, card_token_ref, fee_schedule_id, request_hash, occurred_at
		)
		VALUES (?, ?::uuid, ?, ?, ?, ?, ?, ?, ?, ?, ?::uuid, ?, ?)
		RETURNING `+transactionColumns,
		txn.IdempotencyKey, txn.MerchantID, txn.Amount, txn.AssetCode, string(txn.Status),
		nullableString(txn.ApprovalCode), txn.ResponseCode, nullableString(txn.STAN), nullableString(txn.RRN),
		txn.CardTokenRef, nullableUUID(txn.FeeScheduleID), txn.RequestHash, txn.OccurredAt.UTC())
	return scanTransaction(row)
}

func transactionByIdempotencyKey(ctx context.Context, conn bun.IConn, key string) (Transaction, error) {
	txn, err := scanTransaction(conn.QueryRowContext(ctx, `SELECT `+transactionColumns+` FROM acquiring_transactions WHERE idempotency_key = ?`, key))
	if err == sql.ErrNoRows {
		return Transaction{}, fmt.Errorf("%w: transaction key %s", ErrTransactionNotFound, key)
	}
	return txn, err
}

func transactionByID(ctx context.Context, conn bun.IConn, id string) (Transaction, error) {
	txn, err := scanTransaction(conn.QueryRowContext(ctx, `SELECT `+transactionColumns+` FROM acquiring_transactions WHERE id = ?::uuid`, id))
	if err == sql.ErrNoRows {
		return Transaction{}, fmt.Errorf("%w: transaction %s", ErrTransactionNotFound, id)
	}
	return txn, err
}

func lockTransaction(ctx context.Context, conn bun.IConn, id string) (Transaction, error) {
	txn, err := scanTransaction(conn.QueryRowContext(ctx, `SELECT `+transactionColumns+` FROM acquiring_transactions WHERE id = ?::uuid FOR UPDATE`, id))
	if err == sql.ErrNoRows {
		return Transaction{}, fmt.Errorf("%w: transaction %s", ErrTransactionNotFound, id)
	}
	return txn, err
}

func saveEvent(ctx context.Context, conn bun.IConn, event Event) (Event, error) {
	row := conn.QueryRowContext(ctx, `
		INSERT INTO acquiring_events (idempotency_key, transaction_id, type, amount, journal_entry_id, tax_calculation_id, reason, occurred_at)
		VALUES (?, ?::uuid, ?, ?, ?::uuid, ?::uuid, ?, ?)
		RETURNING `+eventColumns,
		event.IdempotencyKey, event.TransactionID, event.Type, event.Amount,
		nullableUUID(event.JournalEntryID), nullableUUID(event.TaxCalculationID), nullableString(event.Reason), event.OccurredAt.UTC())
	return scanEvent(row)
}

func eventByIdempotencyKey(ctx context.Context, conn bun.IConn, key string) (Event, error) {
	event, err := scanEvent(conn.QueryRowContext(ctx, `SELECT `+eventColumns+` FROM acquiring_events WHERE idempotency_key = ?`, key))
	if err == sql.ErrNoRows {
		return Event{}, fmt.Errorf("%w: event key %s", ErrTransactionNotFound, key)
	}
	return event, err
}

func updateTransactionAmounts(ctx context.Context, conn bun.IConn, id string, status TransactionStatus, captured, refunded decimal.Decimal) error {
	_, err := conn.ExecContext(ctx, `
		UPDATE acquiring_transactions SET status = ?, captured_amount = ?, refunded_amount = ?, updated_at = NOW()
		WHERE id = ?::uuid`, string(status), captured, refunded, id)
	if err != nil {
		return fmt.Errorf("update transaction %s amounts: %w", id, err)
	}
	return nil
}

func updateTransactionStatus(ctx context.Context, conn bun.IConn, id string, status TransactionStatus) error {
	_, err := conn.ExecContext(ctx, `UPDATE acquiring_transactions SET status = ?, updated_at = NOW() WHERE id = ?::uuid`, string(status), id)
	if err != nil {
		return fmt.Errorf("update transaction %s status: %w", id, err)
	}
	return nil
}

type Event struct {
	ID               string          `json:"id"`
	IdempotencyKey   string          `json:"idempotency_key"`
	TransactionID    string          `json:"transaction_id"`
	Type             string          `json:"type"`
	Amount           decimal.Decimal `json:"amount"`
	JournalEntryID   string          `json:"journal_entry_id,omitempty"`
	TaxCalculationID string          `json:"tax_calculation_id,omitempty"`
	Reason           string          `json:"reason,omitempty"`
	OccurredAt       time.Time       `json:"occurred_at"`
	CreatedAt        time.Time       `json:"created_at"`
}

const transactionColumns = `id::text, idempotency_key, merchant_id::text, amount, asset_code, status, captured_amount, refunded_amount, COALESCE(approval_code, ''), response_code, COALESCE(stan, ''), COALESCE(rrn, ''), card_token_ref, COALESCE(fee_schedule_id::text, ''), request_hash, occurred_at, created_at, updated_at`
const eventColumns = `id::text, idempotency_key, transaction_id::text, type, amount, COALESCE(journal_entry_id::text, ''), COALESCE(tax_calculation_id::text, ''), COALESCE(reason, ''), occurred_at, created_at`

func scanTransaction(row interface{ Scan(...any) error }) (Transaction, error) {
	var txn Transaction
	var status string
	if err := row.Scan(
		&txn.ID, &txn.IdempotencyKey, &txn.MerchantID, &txn.Amount, &txn.AssetCode, &status,
		&txn.CapturedAmount, &txn.RefundedAmount, &txn.ApprovalCode, &txn.ResponseCode,
		&txn.STAN, &txn.RRN, &txn.CardTokenRef, &txn.FeeScheduleID, &txn.RequestHash,
		&txn.OccurredAt, &txn.CreatedAt, &txn.UpdatedAt,
	); err != nil {
		return Transaction{}, err
	}
	txn.Status = TransactionStatus(status)
	return txn, nil
}

func scanEvent(row interface{ Scan(...any) error }) (Event, error) {
	var event Event
	if err := row.Scan(
		&event.ID, &event.IdempotencyKey, &event.TransactionID, &event.Type, &event.Amount,
		&event.JournalEntryID, &event.TaxCalculationID, &event.Reason, &event.OccurredAt, &event.CreatedAt,
	); err != nil {
		return Event{}, err
	}
	return event, nil
}

func nullableString(value string) any {
	if value == "" {
		return nil
	}
	return value
}
