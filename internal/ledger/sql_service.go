package ledger

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/uptrace/bun"
	"github.com/uptrace/bun/driver/pgdriver"
)

type rowScanner interface {
	Scan(destination ...any) error
}

type SQLService struct {
	db  *bun.DB
	now func() time.Time
}

func NewSQLService(db *bun.DB) *SQLService {
	return &SQLService{
		db: db,
		now: func() time.Time {
			return time.Now().UTC()
		},
	}
}

func (s *SQLService) runSerializable(ctx context.Context, fn func(context.Context, bun.Tx) error) error {
	var err error
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			timer := time.NewTimer(time.Duration(attempt) * 10 * time.Millisecond)
			select {
			case <-ctx.Done():
				timer.Stop()
				return ctx.Err()
			case <-timer.C:
			}
		}

		err = s.db.RunInTx(ctx, &sql.TxOptions{Isolation: sql.LevelSerializable}, fn)
		if !isRetryableTransactionError(err) {
			return err
		}
	}
	return err
}

func isRetryableTransactionError(err error) bool {
	if err == nil {
		return false
	}
	var pgErr pgdriver.Error
	if !errors.As(err, &pgErr) {
		return false
	}
	switch pgErr.Field('C') {
	case "40001", "40P01":
		return true
	default:
		return false
	}
}

func nullableString(value string) any {
	if value == "" {
		return nil
	}
	return value
}
