package ledger

import (
	"context"
	"database/sql"
	"fmt"
	"full_card/internal/platformerrors"
	"sort"
	"strings"

	"github.com/google/uuid"
	"github.com/uptrace/bun"
)

const journalColumns = "id::text, idempotency_key, type, COALESCE(reference_type, ''), COALESCE(reference_id, ''), status, occurred_at, posted_at, COALESCE(reverses_journal_entry_id::text, ''), COALESCE(reversal_reason, ''), COALESCE(request_hash, ''), metadata, created_at"
const postingColumns = "id::text, journal_entry_id::text, account_id::text, asset_code, amount, direction, sequence, created_at"

func (s *SQLService) PostJournal(ctx context.Context, entry JournalEntry, postings []Posting) (JournalEntry, error) {
	if entry.Status == "" {
		entry.Status = JournalStatusPosted
	}
	if err := ValidateJournalEntry(entry); err != nil {
		return JournalEntry{}, err
	}
	if entry.Status != JournalStatusPosted {
		return JournalEntry{}, fmt.Errorf("%w: journal must be posted", ErrInvalidJournal)
	}
	if err := ValidateJournal(postings); err != nil {
		return JournalEntry{}, err
	}

	requestHash := journalRequestHash(entry, postings)
	var posted JournalEntry
	err := s.runSerializable(ctx, func(txCtx context.Context, tx bun.Tx) error {
		var err error
		posted, err = s.postJournalTx(txCtx, tx, entry, postings, requestHash)
		return err
	})
	if err != nil {
		return JournalEntry{}, err
	}
	return posted, nil
}

func (s *SQLService) postJournalTx(ctx context.Context, tx bun.Tx, entry JournalEntry, postings []Posting, requestHash string) (JournalEntry, error) {
	metadata, err := marshalMetadata(entry.Metadata)
	if err != nil {
		return JournalEntry{}, platformerrors.E("ledger.post_journal.marshal_metadata", err)
	}

	row := tx.QueryRowContext(ctx, `
		INSERT INTO journal_entries (
			idempotency_key, type, reference_type, reference_id, status, occurred_at, posted_at,
			reverses_journal_entry_id, reversal_reason, request_hash, metadata
		)
		VALUES (?, ?, ?, ?, ?::journal_entry_status, ?, ?, ?::uuid, ?, ?, ?::jsonb)
		ON CONFLICT (idempotency_key) DO NOTHING
		RETURNING `+journalColumns,
		entry.IdempotencyKey,
		entry.Type,
		nullableString(entry.ReferenceType),
		nullableString(entry.ReferenceID),
		string(JournalStatusPosted),
		entry.OccurredAt.UTC(),
		s.now().UTC(),
		nullableString(entry.ReversesJournalEntryID),
		nullableString(entry.ReversalReason),
		requestHash,
		string(metadata),
	)
	posted, err := scanJournal(row)
	if err == sql.ErrNoRows {
		existing, lookupErr := getJournalByIdempotencyKey(ctx, tx, entry.IdempotencyKey)
		if lookupErr != nil {
			return JournalEntry{}, lookupErr
		}
		if existing.RequestHash != requestHash {
			return JournalEntry{}, fmt.Errorf("%w: journal key %s", ErrIdempotencyConflict, entry.IdempotencyKey)
		}
		return existing, nil
	}
	if err != nil {
		return JournalEntry{}, platformerrors.E("ledger.post_journal.insert_entry", err)
	}

	accounts, assets, err := s.lockAndValidatePostingAccounts(ctx, tx, postings)
	if err != nil {
		return JournalEntry{}, err
	}
	for _, posting := range postings {
		account := accounts[posting.AccountID]
		asset := assets[posting.AssetCode]
		if account.AssetCode != posting.AssetCode {
			return JournalEntry{}, fmt.Errorf("%w: posting asset %s does not match account asset %s", ErrInvalidPosting, posting.AssetCode, account.AssetCode)
		}
		if err := ValidateAmountScale(posting.Amount, asset.Scale); err != nil {
			return JournalEntry{}, err
		}

		if _, err := tx.ExecContext(ctx, `
			INSERT INTO postings (journal_entry_id, account_id, asset_code, amount, direction, sequence)
			VALUES (?::uuid, ?::uuid, ?, ?, ?::posting_direction, ?)`,
			posted.ID,
			posting.AccountID,
			posting.AssetCode,
			posting.Amount,
			string(posting.Direction),
			posting.Sequence,
		); err != nil {
			return JournalEntry{}, platformerrors.E("ledger.post_journal.insert_posting", err)
		}
	}
	return posted, nil
}

func (s *SQLService) lockAndValidatePostingAccounts(ctx context.Context, tx bun.Tx, postings []Posting) (map[string]Account, map[string]Asset, error) {
	accountIDs := make(map[string]struct{})
	assetCodes := make(map[string]struct{})
	for _, posting := range postings {
		accountIDs[posting.AccountID] = struct{}{}
		assetCodes[posting.AssetCode] = struct{}{}
	}

	orderedAccountIDs := make([]string, 0, len(accountIDs))
	for accountID := range accountIDs {
		orderedAccountIDs = append(orderedAccountIDs, accountID)
	}
	sort.Strings(orderedAccountIDs)

	accounts := make(map[string]Account, len(accountIDs))
	for _, accountID := range orderedAccountIDs {
		account, err := lockAccount(ctx, tx, accountID)
		if err != nil {
			return nil, nil, err
		}
		if account.Status != AccountStatusActive {
			return nil, nil, fmt.Errorf("%w: account %s has status %s", ErrAccountNotActive, account.ID, account.Status)
		}
		accounts[account.ID] = account
	}

	assets := make(map[string]Asset, len(assetCodes))
	for assetCode := range assetCodes {
		asset, err := getAsset(ctx, tx, assetCode)
		if err != nil {
			return nil, nil, err
		}
		assets[asset.Code] = asset
	}
	return accounts, assets, nil
}

func (s *SQLService) GetJournal(ctx context.Context, journalID string) (JournalEntry, []Posting, error) {
	entry, err := getJournal(ctx, s.db, journalID)
	if err != nil {
		return JournalEntry{}, nil, err
	}
	postings, err := getJournalPostings(ctx, s.db, entry.ID)
	if err != nil {
		return JournalEntry{}, nil, err
	}
	return entry, postings, nil
}

func getJournal(ctx context.Context, conn bun.IConn, journalID string) (JournalEntry, error) {
	if _, err := uuid.Parse(journalID); err != nil {
		return JournalEntry{}, fmt.Errorf("%w: journal id must be a UUID", ErrInvalidJournal)
	}
	entry, err := scanJournal(conn.QueryRowContext(ctx, `SELECT `+journalColumns+` FROM journal_entries WHERE id = ?::uuid`, journalID))
	if err == sql.ErrNoRows {
		return JournalEntry{}, fmt.Errorf("%w: journal entry %s", ErrNotFound, journalID)
	}
	return entry, err
}

func getJournalByIdempotencyKey(ctx context.Context, conn bun.IConn, key string) (JournalEntry, error) {
	entry, err := scanJournal(conn.QueryRowContext(ctx, `SELECT `+journalColumns+` FROM journal_entries WHERE idempotency_key = ?`, key))
	if err == sql.ErrNoRows {
		return JournalEntry{}, fmt.Errorf("%w: journal key %s", ErrNotFound, key)
	}
	return entry, err
}

func getJournalPostings(ctx context.Context, conn bun.IConn, journalID string) ([]Posting, error) {
	rows, err := conn.QueryContext(ctx, `SELECT `+postingColumns+` FROM postings WHERE journal_entry_id = ?::uuid ORDER BY sequence`, journalID)
	if err != nil {
		return nil, fmt.Errorf("query journal postings: %w", err)
	}
	defer rows.Close()

	postings := make([]Posting, 0)
	for rows.Next() {
		posting, err := scanPosting(rows)
		if err != nil {
			return nil, err
		}
		postings = append(postings, posting)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("scan journal postings: %w", err)
	}
	return postings, nil
}

func scanJournal(row rowScanner) (JournalEntry, error) {
	var entry JournalEntry
	var status string
	var postedAt sql.NullTime
	var metadataBytes []byte
	if err := row.Scan(
		&entry.ID,
		&entry.IdempotencyKey,
		&entry.Type,
		&entry.ReferenceType,
		&entry.ReferenceID,
		&status,
		&entry.OccurredAt,
		&postedAt,
		&entry.ReversesJournalEntryID,
		&entry.ReversalReason,
		&entry.RequestHash,
		&metadataBytes,
		&entry.CreatedAt,
	); err != nil {
		return JournalEntry{}, err
	}
	metadata, err := unmarshalMetadata(metadataBytes)
	if err != nil {
		return JournalEntry{}, fmt.Errorf("unmarshal journal metadata: %w", err)
	}
	entry.Status = JournalStatus(status)
	if postedAt.Valid {
		entry.PostedAt = postedAt.Time
	}
	entry.Metadata = metadata
	return entry, nil
}

func scanPosting(row rowScanner) (Posting, error) {
	var posting Posting
	var direction string
	if err := row.Scan(
		&posting.ID,
		&posting.JournalEntryID,
		&posting.AccountID,
		&posting.AssetCode,
		&posting.Amount,
		&direction,
		&posting.Sequence,
		&posting.CreatedAt,
	); err != nil {
		return Posting{}, err
	}
	posting.Direction = PostingDirection(direction)
	return posting, nil
}

func normalizeUUID(value string) (string, error) {
	parsed, err := uuid.Parse(strings.TrimSpace(value))
	if err != nil {
		return "", err
	}
	return parsed.String(), nil
}
