package idempotency

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/uptrace/bun"
)

var (
	ErrNotFound        = errors.New("idempotency record not found")
	ErrRequestConflict = errors.New("idempotency key was used with a different request")
	ErrInProgress      = errors.New("idempotency record is already in progress")
	ErrFailed          = errors.New("idempotency record previously failed")
	ErrInvalidRecord   = errors.New("invalid idempotency record")
	ErrInvalidState    = errors.New("invalid idempotency record state")
)

type RecordStatus string

const (
	RecordStatusInProgress RecordStatus = "IN_PROGRESS"
	RecordStatusCompleted  RecordStatus = "COMPLETED"
	RecordStatusFailed     RecordStatus = "FAILED"
)

type Record struct {
	Scope          string          `json:"scope"`
	Key            string          `json:"key"`
	RequestHash    string          `json:"request_hash"`
	Status         RecordStatus    `json:"status"`
	ResponseStatus int             `json:"response_status,omitempty"`
	ResponseBody   json.RawMessage `json:"response_body,omitempty"`
	CreatedAt      time.Time       `json:"created_at"`
	UpdatedAt      time.Time       `json:"updated_at"`
	CompletedAt    *time.Time      `json:"completed_at,omitempty"`
}

type SQLStore struct {
	db  *bun.DB
	now func() time.Time
}

func NewSQLStore(db *bun.DB) *SQLStore {
	return &SQLStore{
		db: db,
		now: func() time.Time {
			return time.Now().UTC()
		},
	}
}

func RequestHash(payload []byte) string {
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:])
}

func (s *SQLStore) Begin(ctx context.Context, scope, key, requestHash string) (Record, bool, error) {
	if err := validateRequest(scope, key, requestHash); err != nil {
		return Record{}, false, err
	}

	row := s.db.QueryRowContext(ctx, `
		INSERT INTO idempotency_records (scope, key, request_hash, status)
		VALUES (?, ?, ?, 'IN_PROGRESS'::idempotency_record_status)
		ON CONFLICT (scope, key) DO NOTHING
		RETURNING `+recordColumns, scope, key, requestHash)
	record, err := scanRecord(row)
	if err == nil {
		return record, true, nil
	}
	if err != sql.ErrNoRows {
		return Record{}, false, fmt.Errorf("begin idempotency record: %w", err)
	}

	existing, err := s.Get(ctx, scope, key)
	if err != nil {
		return Record{}, false, err
	}
	if existing.RequestHash != requestHash {
		return Record{}, false, fmt.Errorf("%w: scope %s key %s", ErrRequestConflict, scope, key)
	}
	switch existing.Status {
	case RecordStatusCompleted:
		return existing, false, nil
	case RecordStatusInProgress:
		return existing, false, fmt.Errorf("%w: scope %s key %s", ErrInProgress, scope, key)
	case RecordStatusFailed:
		return existing, false, fmt.Errorf("%w: scope %s key %s", ErrFailed, scope, key)
	default:
		return Record{}, false, fmt.Errorf("%w: unsupported status %s", ErrInvalidState, existing.Status)
	}
}

func (s *SQLStore) Complete(ctx context.Context, scope, key string, responseStatus int, responseBody []byte) (Record, error) {
	if strings.TrimSpace(scope) == "" || strings.TrimSpace(key) == "" {
		return Record{}, fmt.Errorf("%w: scope and key are required", ErrInvalidRecord)
	}
	if responseStatus < 100 || responseStatus > 599 {
		return Record{}, fmt.Errorf("%w: response status must be between 100 and 599", ErrInvalidRecord)
	}
	if len(responseBody) > 0 && !json.Valid(responseBody) {
		return Record{}, fmt.Errorf("%w: response body must be valid JSON", ErrInvalidRecord)
	}

	now := s.now().UTC()
	row := s.db.QueryRowContext(ctx, `
		UPDATE idempotency_records
		SET status = 'COMPLETED'::idempotency_record_status,
		    response_status = ?,
		    response_body = ?::jsonb,
		    updated_at = ?,
		    completed_at = ?
		WHERE scope = ? AND key = ? AND status = 'IN_PROGRESS'::idempotency_record_status
		RETURNING `+recordColumns, responseStatus, nullableBytes(responseBody), now, now, scope, key)
	record, err := scanRecord(row)
	if err == sql.ErrNoRows {
		return Record{}, fmt.Errorf("%w: scope %s key %s is not in progress", ErrInvalidState, scope, key)
	}
	if err != nil {
		return Record{}, fmt.Errorf("complete idempotency record: %w", err)
	}
	return record, nil
}

func (s *SQLStore) Fail(ctx context.Context, scope, key string) (Record, error) {
	if strings.TrimSpace(scope) == "" || strings.TrimSpace(key) == "" {
		return Record{}, fmt.Errorf("%w: scope and key are required", ErrInvalidRecord)
	}
	now := s.now().UTC()
	row := s.db.QueryRowContext(ctx, `
		UPDATE idempotency_records
		SET status = 'FAILED'::idempotency_record_status, updated_at = ?, completed_at = ?
		WHERE scope = ? AND key = ? AND status = 'IN_PROGRESS'::idempotency_record_status
		RETURNING `+recordColumns, now, now, scope, key)
	record, err := scanRecord(row)
	if err == sql.ErrNoRows {
		return Record{}, fmt.Errorf("%w: scope %s key %s is not in progress", ErrInvalidState, scope, key)
	}
	if err != nil {
		return Record{}, fmt.Errorf("fail idempotency record: %w", err)
	}
	return record, nil
}

func (s *SQLStore) Get(ctx context.Context, scope, key string) (Record, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+recordColumns+` FROM idempotency_records WHERE scope = ? AND key = ?`, scope, key)
	record, err := scanRecord(row)
	if err == sql.ErrNoRows {
		return Record{}, fmt.Errorf("%w: scope %s key %s", ErrNotFound, scope, key)
	}
	return record, err
}

const recordColumns = "scope, key, request_hash, status, COALESCE(response_status, 0), response_body, created_at, updated_at, completed_at"

func scanRecord(row interface{ Scan(...any) error }) (Record, error) {
	var record Record
	var status string
	var responseBody []byte
	var completedAt sql.NullTime
	if err := row.Scan(
		&record.Scope,
		&record.Key,
		&record.RequestHash,
		&status,
		&record.ResponseStatus,
		&responseBody,
		&record.CreatedAt,
		&record.UpdatedAt,
		&completedAt,
	); err != nil {
		return Record{}, err
	}
	record.Status = RecordStatus(status)
	record.ResponseBody = append(json.RawMessage(nil), responseBody...)
	if completedAt.Valid {
		value := completedAt.Time
		record.CompletedAt = &value
	}
	return record, nil
}

func validateRequest(scope, key, requestHash string) error {
	if strings.TrimSpace(scope) == "" {
		return fmt.Errorf("%w: scope is required", ErrInvalidRecord)
	}
	if strings.TrimSpace(key) == "" {
		return fmt.Errorf("%w: key is required", ErrInvalidRecord)
	}
	if len(requestHash) != 64 {
		return fmt.Errorf("%w: request hash must be 64 hex characters", ErrInvalidRecord)
	}
	return nil
}

func nullableBytes(value []byte) any {
	if len(value) == 0 {
		return nil
	}
	return string(value)
}
