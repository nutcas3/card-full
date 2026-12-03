package issuing

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/shopspring/decimal"
	"github.com/uptrace/bun"
)

func saveAuthorization(ctx context.Context, conn bun.IConn, authorization Authorization) (Authorization, error) {
	row := conn.QueryRowContext(ctx, `
		INSERT INTO card_authorizations (
			idempotency_key, card_id, amount, asset_code, mcc, country, channel, stan, rrn,
			status, response_code, reason, hold_id, request_hash, occurred_at, expires_at, fx_estimate
		)
		VALUES (?, ?::uuid, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?::uuid, ?, ?, ?, ?::jsonb)
		RETURNING `+authorizationColumns,
		authorization.IdempotencyKey,
		authorization.CardID,
		authorization.Amount,
		authorization.AssetCode,
		nullableString(authorization.MCC),
		nullableString(authorization.Country),
		string(authorization.Channel),
		authorization.STAN,
		authorization.RRN,
		string(authorization.Status),
		authorization.ResponseCode,
		nullableString(authorization.Reason),
		nullableUUID(authorization.HoldID),
		authorization.RequestHash,
		authorization.OccurredAt.UTC(),
		nullableTime(authorization.ExpiresAt),
		fxEstimateJSON(authorization),
	)
	return scanAuthorization(row)
}

func authorizationByIdempotencyKey(ctx context.Context, conn bun.IConn, key string) (Authorization, error) {
	authorization, err := scanAuthorization(conn.QueryRowContext(ctx, `SELECT `+authorizationColumns+` FROM card_authorizations WHERE idempotency_key = ?`, key))
	if err == sql.ErrNoRows {
		return Authorization{}, fmt.Errorf("%w: authorization key %s", ErrNotFound, key)
	}
	return authorization, err
}

func authorizationByNetworkReference(ctx context.Context, conn bun.IConn, cardID, stan, rrn string) (Authorization, error) {
	authorization, err := scanAuthorization(conn.QueryRowContext(ctx, `
		SELECT `+authorizationColumns+` FROM card_authorizations
		WHERE card_id = ?::uuid AND stan = ? AND rrn = ?
		ORDER BY occurred_at DESC LIMIT 1`, cardID, stan, rrn))
	if err == sql.ErrNoRows {
		return Authorization{}, fmt.Errorf("%w: authorization %s/%s", ErrNotFound, stan, rrn)
	}
	return authorization, err
}

type velocityStats struct {
	Count int32
	Total decimal.Decimal
}

func authorizationVelocityStats(ctx context.Context, conn bun.IConn, cardID string, since time.Time) (velocityStats, error) {
	var stats velocityStats
	err := conn.QueryRowContext(ctx, `
		SELECT COUNT(*)::int, COALESCE(SUM(amount), 0)
		FROM card_authorizations
		WHERE card_id = ?::uuid AND occurred_at >= ? AND status IN ('APPROVED', 'PARTIALLY_CLEARED', 'CLEARED')`,
		cardID, since.UTC()).Scan(&stats.Count, &stats.Total)
	if err != nil {
		return velocityStats{}, fmt.Errorf("query authorization velocity: %w", err)
	}
	return stats, nil
}

const authorizationColumns = `id::text, idempotency_key, card_id::text, amount, asset_code, COALESCE(mcc, ''), COALESCE(country, ''), channel, stan, rrn, status, response_code, COALESCE(reason, ''), COALESCE(hold_id::text, ''), request_hash, occurred_at, expires_at, created_at, updated_at, fx_estimate`

func scanAuthorization(row interface{ Scan(...any) error }) (Authorization, error) {
	var authorization Authorization
	var status, channel string
	var expiresAt sql.NullTime
	var fxEstimate []byte
	if err := row.Scan(
		&authorization.ID,
		&authorization.IdempotencyKey,
		&authorization.CardID,
		&authorization.Amount,
		&authorization.AssetCode,
		&authorization.MCC,
		&authorization.Country,
		&channel,
		&authorization.STAN,
		&authorization.RRN,
		&status,
		&authorization.ResponseCode,
		&authorization.Reason,
		&authorization.HoldID,
		&authorization.RequestHash,
		&authorization.OccurredAt,
		&expiresAt,
		&authorization.CreatedAt,
		&authorization.UpdatedAt,
		&fxEstimate,
	); err != nil {
		return Authorization{}, err
	}
	if len(fxEstimate) > 0 {
		var estimate FXEstimate
		if err := json.Unmarshal(fxEstimate, &estimate); err == nil {
			authorization.FXEstimate = &estimate
		}
	}
	authorization.Status = AuthorizationStatus(status)
	authorization.Channel = Channel(channel)
	if expiresAt.Valid {
		value := expiresAt.Time
		authorization.ExpiresAt = &value
	}
	return authorization, nil
}

func nullableUUID(value string) any {
	if value == "" {
		return nil
	}
	return value
}

func nullableTime(value *time.Time) any {
	if value == nil {
		return nil
	}
	return value.UTC()
}

func nullableString(value string) any {
	if value == "" {
		return nil
	}
	return value
}

func authorizationByID(ctx context.Context, conn bun.IConn, id string) (Authorization, error) {
	authorization, err := scanAuthorization(conn.QueryRowContext(ctx, `SELECT `+authorizationColumns+` FROM card_authorizations WHERE id = ?::uuid`, id))
	if err == sql.ErrNoRows {
		return Authorization{}, fmt.Errorf("%w: authorization %s", ErrNotFound, id)
	}
	return authorization, err
}

func transitionAuthorizationStatus(ctx context.Context, conn bun.IConn, id string, expected, target AuthorizationStatus) (Authorization, bool, error) {
	authorization, err := scanAuthorization(conn.QueryRowContext(ctx, `
		UPDATE card_authorizations SET status = ?, updated_at = NOW()
		WHERE id = ?::uuid AND status = ?
		RETURNING `+authorizationColumns, string(target), id, string(expected)))
	if err == sql.ErrNoRows {
		return Authorization{}, false, nil
	}
	if err != nil {
		return Authorization{}, false, fmt.Errorf("transition authorization %s to %s: %w", id, target, err)
	}
	return authorization, true, nil
}

func expirableAuthorizations(ctx context.Context, conn bun.IConn, now time.Time) ([]Authorization, error) {
	rows, err := conn.QueryContext(ctx, `
		SELECT `+authorizationColumns+` FROM card_authorizations
		WHERE status = 'APPROVED' AND expires_at IS NOT NULL AND expires_at <= ?
		ORDER BY expires_at`, now.UTC())
	if err != nil {
		return nil, fmt.Errorf("query expirable authorizations: %w", err)
	}
	defer rows.Close()
	authorizations := make([]Authorization, 0)
	for rows.Next() {
		authorization, err := scanAuthorization(rows)
		if err != nil {
			return nil, err
		}
		authorizations = append(authorizations, authorization)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("scan expirable authorizations: %w", err)
	}
	return authorizations, nil
}

func fxEstimateJSON(authorization Authorization) any {
	if authorization.FXEstimate == nil {
		return nil
	}
	encoded, err := json.Marshal(authorization.FXEstimate)
	if err != nil {
		return nil
	}
	return string(encoded)
}
