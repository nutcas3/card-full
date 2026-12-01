package ledger

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/uptrace/bun"
	"github.com/uptrace/bun/driver/pgdriver"
)

func (s *SQLService) ReverseJournal(ctx context.Context, request ReverseJournalRequest) (JournalEntry, error) {
	if strings.TrimSpace(request.IdempotencyKey) == "" {
		return JournalEntry{}, fmt.Errorf("%w: idempotency key is required", ErrInvalidJournal)
	}
	if strings.TrimSpace(request.Reason) == "" {
		return JournalEntry{}, fmt.Errorf("%w: reversal reason is required", ErrInvalidJournal)
	}

	var reversal JournalEntry
	err := s.runSerializable(ctx, func(txCtx context.Context, tx bun.Tx) error {
		var err error
		reversal, err = s.reverseJournalTx(txCtx, tx, request)
		return err
	})
	if err != nil {
		return JournalEntry{}, err
	}
	return reversal, nil
}

func (s *SQLService) reverseJournalTx(ctx context.Context, tx bun.Tx, request ReverseJournalRequest) (JournalEntry, error) {
	original, err := getJournalForUpdate(ctx, tx, request.JournalID)
	if err != nil {
		return JournalEntry{}, err
	}
	if original.Status != JournalStatusPosted {
		return JournalEntry{}, fmt.Errorf("%w: journal %s has status %s", ErrInvalidState, original.ID, original.Status)
	}
	originalPostings, err := getJournalPostings(ctx, tx, original.ID)
	if err != nil {
		return JournalEntry{}, err
	}

	reversalPostings := make([]Posting, 0, len(originalPostings))
	for _, posting := range originalPostings {
		direction := PostingDirectionDebit
		if posting.Direction == PostingDirectionDebit {
			direction = PostingDirectionCredit
		}
		reversalPostings = append(reversalPostings, Posting{
			AccountID: posting.AccountID,
			AssetCode: posting.AssetCode,
			Amount:    posting.Amount,
			Direction: direction,
			Sequence:  posting.Sequence,
		})
	}

	metadata := make(map[string]any, len(original.Metadata)+1)
	for key, value := range original.Metadata {
		metadata[key] = value
	}
	metadata["reversed_journal_type"] = original.Type

	reversal := JournalEntry{
		IdempotencyKey:         request.IdempotencyKey,
		Type:                   original.Type + "_REVERSAL",
		ReferenceType:          original.ReferenceType,
		ReferenceID:            original.ReferenceID,
		Status:                 JournalStatusPosted,
		OccurredAt:             original.OccurredAt,
		ReversesJournalEntryID: original.ID,
		ReversalReason:         request.Reason,
		Metadata:               metadata,
	}

	existingReversalID, err := reversalIDForJournal(ctx, tx, original.ID)
	if err != nil {
		return JournalEntry{}, err
	}
	if existingReversalID != "" {
		existing, err := getJournalByIdempotencyKey(ctx, tx, request.IdempotencyKey)
		if err == nil && existing.ID == existingReversalID && existing.RequestHash == journalRequestHash(reversal, reversalPostings) {
			return existing, nil
		}
		return JournalEntry{}, fmt.Errorf("%w: journal entry %s", ErrJournalAlreadyReversed, original.ID)
	}

	posted, err := s.postJournalTx(ctx, tx, reversal, reversalPostings, journalRequestHash(reversal, reversalPostings))
	if isSingleReversalConflict(err) {
		return JournalEntry{}, fmt.Errorf("%w: journal entry %s", ErrJournalAlreadyReversed, original.ID)
	}
	if err != nil {
		return JournalEntry{}, err
	}
	return posted, nil
}

func getJournalForUpdate(ctx context.Context, tx bun.Tx, journalID string) (JournalEntry, error) {
	if !isUUID(journalID) {
		return JournalEntry{}, fmt.Errorf("%w: journal id must be a UUID", ErrInvalidJournal)
	}
	entry, err := scanJournal(tx.QueryRowContext(ctx, `SELECT `+journalColumns+` FROM journal_entries WHERE id = ?::uuid FOR UPDATE`, journalID))
	if err == sql.ErrNoRows {
		return JournalEntry{}, fmt.Errorf("%w: journal entry %s", ErrNotFound, journalID)
	}
	return entry, err
}

func reversalIDForJournal(ctx context.Context, conn bun.IConn, journalID string) (string, error) {
	var id string
	err := conn.QueryRowContext(ctx, `SELECT id::text FROM journal_entries WHERE reverses_journal_entry_id = ?::uuid LIMIT 1`, journalID).Scan(&id)
	if err == sql.ErrNoRows {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("lookup reversal for journal %s: %w", journalID, err)
	}
	return id, nil
}

func isSingleReversalConflict(err error) bool {
	var pgErr pgdriver.Error
	if !errors.As(err, &pgErr) || pgErr.Field('C') != "23505" {
		return false
	}
	if constraint := pgErr.Field('n'); constraint != "" {
		return constraint == "idx_journal_entries_single_reversal"
	}
	return strings.Contains(pgErr.Error(), "idx_journal_entries_single_reversal")
}

func isUUID(value string) bool {
	_, err := normalizeUUID(value)
	return err == nil
}
