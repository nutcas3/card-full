package ledger

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/uptrace/bun"
)

const accountColumns = "id::text, class, normal_balance, COALESCE(owner_type, ''), COALESCE(owner_id, ''), asset_code, status, metadata, created_at, updated_at"

func (s *SQLService) CreateAccount(ctx context.Context, account Account) (Account, error) {
	if account.Status == "" {
		account.Status = AccountStatusActive
	}
	if err := ValidateAccount(account); err != nil {
		return Account{}, err
	}
	if _, err := s.GetAsset(ctx, account.AssetCode); err != nil {
		return Account{}, err
	}

	metadata, err := marshalMetadata(account.Metadata)
	if err != nil {
		return Account{}, fmt.Errorf("marshal account metadata: %w", err)
	}

	row := s.db.QueryRowContext(ctx, `
		INSERT INTO ledger_accounts (class, normal_balance, owner_type, owner_id, asset_code, status, metadata)
		VALUES (?::ledger_account_class, ?::normal_balance_direction, ?, ?, ?, ?, ?::jsonb)
		RETURNING `+accountColumns,
		string(account.Class),
		string(account.NormalBalance),
		nullableString(account.OwnerType),
		nullableString(account.OwnerID),
		account.AssetCode,
		string(account.Status),
		string(metadata),
	)
	return scanAccount(row)
}

func (s *SQLService) GetAccount(ctx context.Context, accountID string) (Account, error) {
	return getAccount(ctx, s.db, accountID)
}

func getAccount(ctx context.Context, conn bun.IConn, accountID string) (Account, error) {
	if _, err := uuid.Parse(accountID); err != nil {
		return Account{}, fmt.Errorf("%w: account id must be a UUID", ErrInvalidAccount)
	}
	row := conn.QueryRowContext(ctx, `SELECT `+accountColumns+` FROM ledger_accounts WHERE id = ?`, accountID)
	account, err := scanAccount(row)
	if err == sql.ErrNoRows {
		return Account{}, fmt.Errorf("%w: ledger account %s", ErrNotFound, accountID)
	}
	return account, err
}

func lockAccount(ctx context.Context, conn bun.IConn, accountID string) (Account, error) {
	if _, err := uuid.Parse(accountID); err != nil {
		return Account{}, fmt.Errorf("%w: account id must be a UUID", ErrInvalidAccount)
	}
	row := conn.QueryRowContext(ctx, `SELECT `+accountColumns+` FROM ledger_accounts WHERE id = ? FOR UPDATE`, accountID)
	account, err := scanAccount(row)
	if err == sql.ErrNoRows {
		return Account{}, fmt.Errorf("%w: ledger account %s", ErrNotFound, accountID)
	}
	return account, err
}

func scanAccount(row rowScanner) (Account, error) {
	var account Account
	var class, normalBalance, status string
	var metadataBytes []byte
	if err := row.Scan(
		&account.ID,
		&class,
		&normalBalance,
		&account.OwnerType,
		&account.OwnerID,
		&account.AssetCode,
		&status,
		&metadataBytes,
		&account.CreatedAt,
		&account.UpdatedAt,
	); err != nil {
		return Account{}, err
	}

	metadata, err := unmarshalMetadata(metadataBytes)
	if err != nil {
		return Account{}, fmt.Errorf("unmarshal account metadata: %w", err)
	}
	account.Class = AccountClass(class)
	account.NormalBalance = NormalBalance(normalBalance)
	account.Status = AccountStatus(status)
	account.Metadata = metadata
	if strings.TrimSpace(account.ID) == "" {
		return Account{}, fmt.Errorf("%w: scanned account id is empty", ErrInvalidAccount)
	}
	return account, nil
}
