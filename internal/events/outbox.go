package events

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/uptrace/bun"
)

var (
	ErrNoPublisher    = errors.New("no event publisher configured")
	ErrInvalidEvent   = errors.New("invalid outbox event")
	ErrNotFound       = errors.New("outbox event not found")
	ErrInvalidState   = errors.New("invalid outbox event state")
	ErrInvalidPayload = errors.New("invalid outbox event payload")
)

type OutboxStatus string

const (
	OutboxStatusPending   OutboxStatus = "PENDING"
	OutboxStatusPublished OutboxStatus = "PUBLISHED"
	OutboxStatusFailed    OutboxStatus = "FAILED"
)

type Event struct {
	ID            string         `json:"id"`
	Type          string         `json:"type"`
	AggregateType string         `json:"aggregate_type,omitempty"`
	AggregateID   string         `json:"aggregate_id,omitempty"`
	Payload       map[string]any `json:"payload"`
	OccurredAt    time.Time      `json:"occurred_at"`
	Status        OutboxStatus   `json:"status,omitempty"`
	Attempts      int            `json:"attempts,omitempty"`
	LastError     string         `json:"last_error,omitempty"`
	CreatedAt     time.Time      `json:"created_at,omitempty"`
	UpdatedAt     time.Time      `json:"updated_at,omitempty"`
	PublishedAt   *time.Time     `json:"published_at,omitempty"`
}

type Publisher interface {
	Publish(ctx context.Context, event Event) error
}

type NoopPublisher struct{}

func (NoopPublisher) Publish(context.Context, Event) error { return nil }

type SQLOutbox struct {
	db  *bun.DB
	now func() time.Time
}

func NewSQLOutbox(db *bun.DB) *SQLOutbox {
	return &SQLOutbox{
		db: db,
		now: func() time.Time {
			return time.Now().UTC()
		},
	}
}

func (s *SQLOutbox) Enqueue(ctx context.Context, event Event) (Event, error) {
	return s.EnqueueTx(ctx, s.db, event)
}

func (s *SQLOutbox) EnqueueTx(ctx context.Context, conn bun.IConn, event Event) (Event, error) {
	if event.OccurredAt.IsZero() {
		event.OccurredAt = s.now().UTC()
	}
	if err := validateEvent(event); err != nil {
		return Event{}, err
	}
	payload, err := json.Marshal(event.Payload)
	if err != nil {
		return Event{}, fmt.Errorf("%w: %v", ErrInvalidPayload, err)
	}

	row := conn.QueryRowContext(ctx, `
		INSERT INTO outbox_events (type, aggregate_type, aggregate_id, payload, occurred_at, status)
		VALUES (?, ?, ?, ?::jsonb, ?, 'PENDING'::outbox_event_status)
		RETURNING `+eventColumns,
		event.Type,
		nullableString(event.AggregateType),
		nullableString(event.AggregateID),
		string(payload),
		event.OccurredAt.UTC(),
	)
	event, err = scanEvent(row)
	if err != nil {
		return Event{}, fmt.Errorf("enqueue outbox event: %w", err)
	}
	return event, nil
}

func (s *SQLOutbox) ClaimPending(ctx context.Context, limit int) ([]Event, error) {
	if limit <= 0 || limit > 500 {
		return nil, fmt.Errorf("%w: limit must be between 1 and 500", ErrInvalidEvent)
	}

	var claimed []Event
	err := s.db.RunInTx(ctx, nil, func(txCtx context.Context, tx bun.Tx) error {
		rows, err := tx.QueryContext(txCtx, `
			SELECT `+eventColumns+`
			FROM outbox_events
			WHERE status = 'PENDING'::outbox_event_status
			ORDER BY created_at
			LIMIT ?
			FOR UPDATE SKIP LOCKED`, limit)
		if err != nil {
			return fmt.Errorf("query pending outbox events: %w", err)
		}
		for rows.Next() {
			event, err := scanEvent(rows)
			if err != nil {
				rows.Close()
				return err
			}
			claimed = append(claimed, event)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return fmt.Errorf("scan pending outbox events: %w", err)
		}
		if err := rows.Close(); err != nil {
			return fmt.Errorf("close pending outbox rows: %w", err)
		}

		now := s.now().UTC()
		for index := range claimed {
			if _, err := tx.ExecContext(txCtx, `
				UPDATE outbox_events
				SET attempts = attempts + 1, updated_at = ?
				WHERE id = ?::uuid`, now, claimed[index].ID); err != nil {
				return fmt.Errorf("claim outbox event %s: %w", claimed[index].ID, err)
			}
			claimed[index].Attempts++
			claimed[index].UpdatedAt = now
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return claimed, nil
}

func (s *SQLOutbox) MarkPublished(ctx context.Context, eventID string) (Event, error) {
	if _, err := uuid.Parse(eventID); err != nil {
		return Event{}, fmt.Errorf("%w: event id must be a UUID", ErrInvalidEvent)
	}
	now := s.now().UTC()
	row := s.db.QueryRowContext(ctx, `
		UPDATE outbox_events
		SET status = 'PUBLISHED'::outbox_event_status, updated_at = ?, published_at = ?, last_error = NULL
		WHERE id = ?::uuid AND status = 'PENDING'::outbox_event_status
		RETURNING `+eventColumns, now, now, eventID)
	event, err := scanEvent(row)
	if err == sql.ErrNoRows {
		return Event{}, fmt.Errorf("%w: event %s is not pending", ErrInvalidState, eventID)
	}
	if err != nil {
		return Event{}, fmt.Errorf("mark outbox event published: %w", err)
	}
	return event, nil
}

func (s *SQLOutbox) MarkFailed(ctx context.Context, eventID string, cause string) (Event, error) {
	if _, err := uuid.Parse(eventID); err != nil {
		return Event{}, fmt.Errorf("%w: event id must be a UUID", ErrInvalidEvent)
	}
	if strings.TrimSpace(cause) == "" {
		return Event{}, fmt.Errorf("%w: failure cause is required", ErrInvalidEvent)
	}
	now := s.now().UTC()
	row := s.db.QueryRowContext(ctx, `
		UPDATE outbox_events
		SET status = 'FAILED'::outbox_event_status, updated_at = ?, last_error = ?
		WHERE id = ?::uuid AND status = 'PENDING'::outbox_event_status
		RETURNING `+eventColumns, now, cause, eventID)
	event, err := scanEvent(row)
	if err == sql.ErrNoRows {
		return Event{}, fmt.Errorf("%w: event %s is not pending", ErrInvalidState, eventID)
	}
	if err != nil {
		return Event{}, fmt.Errorf("mark outbox event failed: %w", err)
	}
	return event, nil
}

func (s *SQLOutbox) Get(ctx context.Context, eventID string) (Event, error) {
	if _, err := uuid.Parse(eventID); err != nil {
		return Event{}, fmt.Errorf("%w: event id must be a UUID", ErrInvalidEvent)
	}
	row := s.db.QueryRowContext(ctx, `SELECT `+eventColumns+` FROM outbox_events WHERE id = ?::uuid`, eventID)
	event, err := scanEvent(row)
	if err == sql.ErrNoRows {
		return Event{}, fmt.Errorf("%w: outbox event %s", ErrNotFound, eventID)
	}
	return event, err
}

const eventColumns = "id::text, type, COALESCE(aggregate_type, ''), COALESCE(aggregate_id, ''), payload, occurred_at, status, attempts, COALESCE(last_error, ''), created_at, updated_at, published_at"

func scanEvent(row interface{ Scan(...any) error }) (Event, error) {
	var event Event
	var status string
	var payloadBytes []byte
	var publishedAt sql.NullTime
	if err := row.Scan(
		&event.ID,
		&event.Type,
		&event.AggregateType,
		&event.AggregateID,
		&payloadBytes,
		&event.OccurredAt,
		&status,
		&event.Attempts,
		&event.LastError,
		&event.CreatedAt,
		&event.UpdatedAt,
		&publishedAt,
	); err != nil {
		return Event{}, err
	}
	if len(payloadBytes) > 0 {
		if err := json.Unmarshal(payloadBytes, &event.Payload); err != nil {
			return Event{}, fmt.Errorf("unmarshal outbox payload: %w", err)
		}
	}
	event.Status = OutboxStatus(status)
	if publishedAt.Valid {
		value := publishedAt.Time
		event.PublishedAt = &value
	}
	return event, nil
}

func validateEvent(event Event) error {
	if strings.TrimSpace(event.Type) == "" {
		return fmt.Errorf("%w: type is required", ErrInvalidEvent)
	}
	if event.Payload == nil {
		return fmt.Errorf("%w: payload is required", ErrInvalidPayload)
	}
	if event.OccurredAt.IsZero() {
		return fmt.Errorf("%w: occurred_at is required", ErrInvalidEvent)
	}
	return nil
}

func nullableString(value string) any {
	if value == "" {
		return nil
	}
	return value
}
