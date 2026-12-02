package ledger

import (
	"context"
	"fmt"
	"time"

	"github.com/shopspring/decimal"
	"github.com/uptrace/bun"
)

func (s *SQLService) Balance(ctx context.Context, accountID string) (decimal.Decimal, error) {
	account, err := getAccount(ctx, s.db, accountID)
	if err != nil {
		return decimal.Zero, err
	}
	return accountBalance(ctx, s.db, account)
}

func (s *SQLService) AvailableBalance(ctx context.Context, accountID string) (decimal.Decimal, error) {
	account, err := getAccount(ctx, s.db, accountID)
	if err != nil {
		return decimal.Zero, err
	}
	balance, err := accountBalance(ctx, s.db, account)
	if err != nil {
		return decimal.Zero, err
	}
	held, err := activeHoldAmount(ctx, s.db, account.ID, s.now().UTC())
	if err != nil {
		return decimal.Zero, err
	}
	return balance.Sub(held), nil
}

func accountBalance(ctx context.Context, conn bun.IConn, account Account) (decimal.Decimal, error) {
	var signed decimal.Decimal
	if err := conn.QueryRowContext(ctx, `
		SELECT COALESCE(SUM(CASE WHEN direction = 'DEBIT' THEN amount ELSE -amount END), 0)
		FROM postings
		WHERE account_id = ?::uuid`, account.ID).Scan(&signed); err != nil {
		return decimal.Zero, fmt.Errorf("calculate balance for account %s: %w", account.ID, err)
	}
	if account.NormalBalance == NormalBalanceCredit {
		signed = signed.Neg()
	}
	return signed, nil
}

func activeHoldAmount(ctx context.Context, conn bun.IConn, accountID string, at time.Time) (decimal.Decimal, error) {
	var held decimal.Decimal
	if err := conn.QueryRowContext(ctx, `
		SELECT COALESCE(SUM(amount - captured_amount), 0)
		FROM ledger_holds
		WHERE account_id = ?::uuid
		  AND status = 'ACTIVE'
		  AND (expires_at IS NULL OR expires_at > ?)`, accountID, at).Scan(&held); err != nil {
		return decimal.Zero, fmt.Errorf("calculate active holds for account %s: %w", accountID, err)
	}
	return held, nil
}
