package issuing

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/uptrace/bun"
)

func saveClearingRecord(ctx context.Context, conn bun.IConn, record ClearingRecord) (ClearingRecord, error) {
	row := conn.QueryRowContext(ctx, `
		INSERT INTO clearing_records (
			idempotency_key, card_id, authorization_id, amount, asset_code, stan, rrn, status,
			capture_journal_entry_id, mismatch_amount, force_post, request_hash, occurred_at
		)
		VALUES (?, ?::uuid, ?::uuid, ?, ?, ?, ?, ?, ?::uuid, ?, ?, ?, ?)
		RETURNING `+clearingColumns,
		record.IdempotencyKey,
		record.CardID,
		nullableUUID(record.AuthorizationID),
		record.Amount,
		record.AssetCode,
		record.STAN,
		record.RRN,
		string(record.Status),
		nullableUUID(record.CaptureJournalEntryID),
		record.MismatchAmount,
		record.ForcePost,
		record.RequestHash,
		record.OccurredAt.UTC(),
	)
	return scanClearingRecord(row)
}

func clearingByIdempotencyKey(ctx context.Context, conn bun.IConn, key string) (ClearingRecord, error) {
	record, err := scanClearingRecord(conn.QueryRowContext(ctx, `SELECT `+clearingColumns+` FROM clearing_records WHERE idempotency_key = ?`, key))
	if err == sql.ErrNoRows {
		return ClearingRecord{}, fmt.Errorf("%w: clearing key %s", ErrNotFound, key)
	}
	return record, err
}

const clearingColumns = `id::text, idempotency_key, card_id::text, COALESCE(authorization_id::text, ''), amount, asset_code, stan, rrn, status, COALESCE(capture_journal_entry_id::text, ''), mismatch_amount, force_post, request_hash, occurred_at, created_at`

func scanClearingRecord(row interface{ Scan(...any) error }) (ClearingRecord, error) {
	var record ClearingRecord
	var status string
	if err := row.Scan(
		&record.ID,
		&record.IdempotencyKey,
		&record.CardID,
		&record.AuthorizationID,
		&record.Amount,
		&record.AssetCode,
		&record.STAN,
		&record.RRN,
		&status,
		&record.CaptureJournalEntryID,
		&record.MismatchAmount,
		&record.ForcePost,
		&record.RequestHash,
		&record.OccurredAt,
		&record.CreatedAt,
	); err != nil {
		return ClearingRecord{}, err
	}
	record.Status = ClearingStatus(status)
	return record, nil
}
