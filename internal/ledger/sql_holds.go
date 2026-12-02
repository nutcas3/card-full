package ledger

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/uptrace/bun"
)

const holdColumns = "id::text, account_id::text, asset_code, amount, captured_amount, status, COALESCE(reference_type, ''), COALESCE(reference_id, ''), idempotency_key, expires_at, COALESCE(captured_journal_entry_id::text, ''), COALESCE(release_journal_entry_id::text, ''), COALESCE(request_hash, ''), metadata, created_at, updated_at, released_at"

func (s *SQLService) PlaceHold(ctx context.Context, hold Hold) (Hold, error) {
	if hold.Status == "" {
		hold.Status = HoldStatusActive
	}
	if err := ValidateHold(hold); err != nil {
		return Hold{}, err
	}
	if hold.Status != HoldStatusActive {
		return Hold{}, fmt.Errorf("%w: new hold must be active", ErrInvalidHold)
	}
	if hold.ExpiresAt != nil && !hold.ExpiresAt.After(s.now()) {
		return Hold{}, fmt.Errorf("%w: expires_at must be in the future", ErrInvalidHold)
	}

	requestHash := holdRequestHash(hold)
	var placed Hold
	err := s.runSerializable(ctx, func(txCtx context.Context, tx bun.Tx) error {
		var err error
		placed, err = s.placeHoldTx(txCtx, tx, hold, requestHash)
		return err
	})
	if err != nil {
		return Hold{}, err
	}
	return placed, nil
}

func (s *SQLService) placeHoldTx(ctx context.Context, tx bun.Tx, hold Hold, requestHash string) (Hold, error) {
	account, err := lockAccount(ctx, tx, hold.AccountID)
	if err != nil {
		return Hold{}, err
	}
	if account.Status != AccountStatusActive {
		return Hold{}, fmt.Errorf("%w: account %s has status %s", ErrAccountNotActive, account.ID, account.Status)
	}
	if account.AssetCode != hold.AssetCode {
		return Hold{}, fmt.Errorf("%w: hold asset %s does not match account asset %s", ErrInvalidHold, hold.AssetCode, account.AssetCode)
	}
	asset, err := getAsset(ctx, tx, hold.AssetCode)
	if err != nil {
		return Hold{}, err
	}
	if err := ValidateAmountScale(hold.Amount, asset.Scale); err != nil {
		return Hold{}, err
	}

	existing, err := getHoldByIdempotencyKey(ctx, tx, hold.IdempotencyKey)
	if err == nil {
		if existing.RequestHash != requestHash {
			return Hold{}, fmt.Errorf("%w: hold key %s", ErrIdempotencyConflict, hold.IdempotencyKey)
		}
		return existing, nil
	}
	if !errors.Is(err, ErrNotFound) {
		return Hold{}, err
	}

	balance, err := accountBalance(ctx, tx, account)
	if err != nil {
		return Hold{}, err
	}
	held, err := activeHoldAmount(ctx, tx, account.ID, s.now().UTC())
	if err != nil {
		return Hold{}, err
	}
	if balance.Sub(held).Cmp(hold.Amount) < 0 {
		return Hold{}, fmt.Errorf("%w: account %s available %s is below hold amount %s", ErrInsufficientFunds, account.ID, balance.Sub(held), hold.Amount)
	}

	metadata, err := marshalMetadata(hold.Metadata)
	if err != nil {
		return Hold{}, fmt.Errorf("marshal hold metadata: %w", err)
	}
	row := tx.QueryRowContext(ctx, `
		INSERT INTO ledger_holds (
			account_id, asset_code, amount, status, reference_type, reference_id,
			idempotency_key, expires_at, request_hash, metadata
		)
		VALUES (?::uuid, ?, ?, 'ACTIVE'::ledger_hold_status, ?, ?, ?, ?, ?, ?::jsonb)
		ON CONFLICT (idempotency_key) DO NOTHING
		RETURNING `+holdColumns,
		hold.AccountID,
		hold.AssetCode,
		hold.Amount,
		nullableString(hold.ReferenceType),
		nullableString(hold.ReferenceID),
		hold.IdempotencyKey,
		nullableTime(hold.ExpiresAt),
		requestHash,
		string(metadata),
	)
	placed, err := scanHold(row)
	if err == sql.ErrNoRows {
		existing, lookupErr := getHoldByIdempotencyKey(ctx, tx, hold.IdempotencyKey)
		if lookupErr != nil {
			return Hold{}, lookupErr
		}
		if existing.RequestHash != requestHash {
			return Hold{}, fmt.Errorf("%w: hold key %s", ErrIdempotencyConflict, hold.IdempotencyKey)
		}
		return existing, nil
	}
	if err != nil {
		return Hold{}, fmt.Errorf("insert hold: %w", err)
	}
	return placed, nil
}

func (s *SQLService) GetHold(ctx context.Context, holdID string) (Hold, error) {
	return getHold(ctx, s.db, holdID)
}

func (s *SQLService) ReleaseHold(ctx context.Context, holdID string) (Hold, error) {
	if _, err := uuid.Parse(holdID); err != nil {
		return Hold{}, fmt.Errorf("%w: hold id must be a UUID", ErrInvalidHold)
	}

	var released Hold
	err := s.runSerializable(ctx, func(txCtx context.Context, tx bun.Tx) error {
		hold, err := lockHold(ctx, tx, holdID)
		if err != nil {
			return err
		}
		switch hold.Status {
		case HoldStatusReleased:
			released = hold
			return nil
		case HoldStatusActive:
		default:
			return fmt.Errorf("%w: hold %s has status %s", ErrInvalidState, hold.ID, hold.Status)
		}

		now := s.now().UTC()
		row := tx.QueryRowContext(ctx, `
			UPDATE ledger_holds
			SET status = 'RELEASED'::ledger_hold_status, updated_at = ?, released_at = ?
			WHERE id = ?::uuid
			RETURNING `+holdColumns, now, now, hold.ID)
		released, err = scanHold(row)
		if err != nil {
			return fmt.Errorf("release hold %s: %w", hold.ID, err)
		}
		return nil
	})
	if err != nil {
		return Hold{}, err
	}
	return released, nil
}

func getHold(ctx context.Context, conn bun.IConn, holdID string) (Hold, error) {
	if _, err := uuid.Parse(holdID); err != nil {
		return Hold{}, fmt.Errorf("%w: hold id must be a UUID", ErrInvalidHold)
	}
	hold, err := scanHold(conn.QueryRowContext(ctx, `SELECT `+holdColumns+` FROM ledger_holds WHERE id = ?::uuid`, holdID))
	if err == sql.ErrNoRows {
		return Hold{}, fmt.Errorf("%w: hold %s", ErrNotFound, holdID)
	}
	return hold, err
}

func lockHold(ctx context.Context, conn bun.IConn, holdID string) (Hold, error) {
	hold, err := scanHold(conn.QueryRowContext(ctx, `SELECT `+holdColumns+` FROM ledger_holds WHERE id = ?::uuid FOR UPDATE`, holdID))
	if err == sql.ErrNoRows {
		return Hold{}, fmt.Errorf("%w: hold %s", ErrNotFound, holdID)
	}
	return hold, err
}

func getHoldByIdempotencyKey(ctx context.Context, conn bun.IConn, key string) (Hold, error) {
	hold, err := scanHold(conn.QueryRowContext(ctx, `SELECT `+holdColumns+` FROM ledger_holds WHERE idempotency_key = ?`, key))
	if err == sql.ErrNoRows {
		return Hold{}, fmt.Errorf("%w: hold key %s", ErrNotFound, key)
	}
	return hold, err
}

func scanHold(row rowScanner) (Hold, error) {
	var hold Hold
	var status string
	var expiresAt, releasedAt sql.NullTime
	var metadataBytes []byte
	if err := row.Scan(
		&hold.ID,
		&hold.AccountID,
		&hold.AssetCode,
		&hold.Amount,
		&hold.CapturedAmount,
		&status,
		&hold.ReferenceType,
		&hold.ReferenceID,
		&hold.IdempotencyKey,
		&expiresAt,
		&hold.CapturedJournalEntryID,
		&hold.ReleaseJournalEntryID,
		&hold.RequestHash,
		&metadataBytes,
		&hold.CreatedAt,
		&hold.UpdatedAt,
		&releasedAt,
	); err != nil {
		return Hold{}, err
	}
	metadata, err := unmarshalMetadata(metadataBytes)
	if err != nil {
		return Hold{}, fmt.Errorf("unmarshal hold metadata: %w", err)
	}
	hold.Status = HoldStatus(status)
	hold.Metadata = metadata
	if expiresAt.Valid {
		value := expiresAt.Time
		hold.ExpiresAt = &value
	}
	if releasedAt.Valid {
		value := releasedAt.Time
		hold.ReleasedAt = &value
	}
	return hold, nil
}

func nullableTime(value *time.Time) any {
	if value == nil {
		return nil
	}
	return value.UTC()
}
