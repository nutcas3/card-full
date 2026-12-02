package ledger

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"

	"github.com/shopspring/decimal"
	"github.com/uptrace/bun"
)

func ValidateCaptureHoldRequest(request CaptureHoldRequest) error {
	if request.HoldID == "" {
		return fmt.Errorf("%w: hold id is required", ErrInvalidHold)
	}
	if !request.Amount.IsPositive() {
		return fmt.Errorf("%w: capture amount must be positive", ErrInvalidHold)
	}
	if request.CounterpartyAccountID == "" {
		return fmt.Errorf("%w: counterparty account id is required", ErrInvalidHold)
	}
	if request.Entry.IdempotencyKey == "" {
		return fmt.Errorf("%w: capture journal idempotency key is required", ErrInvalidJournal)
	}
	return nil
}

func (s *SQLService) CaptureHold(ctx context.Context, request CaptureHoldRequest) (CaptureResult, error) {
	if err := ValidateCaptureHoldRequest(request); err != nil {
		return CaptureResult{}, err
	}
	entry := request.Entry
	if entry.Status == "" {
		entry.Status = JournalStatusPosted
	}
	if err := ValidateJournalEntry(entry); err != nil {
		return CaptureResult{}, err
	}
	if entry.Status != JournalStatusPosted {
		return CaptureResult{}, fmt.Errorf("%w: capture journal must be posted", ErrInvalidJournal)
	}

	var result CaptureResult
	err := s.runSerializable(ctx, func(txCtx context.Context, tx bun.Tx) error {
		var err error
		result, err = s.captureHoldTx(txCtx, tx, request, entry)
		return err
	})
	if err != nil {
		return CaptureResult{}, err
	}
	return result, nil
}

func (s *SQLService) captureHoldTx(ctx context.Context, tx bun.Tx, request CaptureHoldRequest, entry JournalEntry) (CaptureResult, error) {
	hold, err := lockHold(ctx, tx, request.HoldID)
	if err != nil {
		return CaptureResult{}, err
	}

	if existing, err := getJournalByIdempotencyKey(ctx, tx, entry.IdempotencyKey); err == nil {
		expectedHash := captureJournalRequestHash(entry, hold, request)
		if existing.RequestHash != expectedHash {
			return CaptureResult{}, fmt.Errorf("%w: capture key %s", ErrIdempotencyConflict, entry.IdempotencyKey)
		}
		return CaptureResult{Hold: hold, Journal: existing}, nil
	} else if !errors.Is(err, ErrNotFound) {
		return CaptureResult{}, err
	}

	if hold.Status != HoldStatusActive {
		return CaptureResult{}, fmt.Errorf("%w: hold %s has status %s", ErrInvalidState, hold.ID, hold.Status)
	}
	remaining := hold.Amount.Sub(hold.CapturedAmount)
	if request.Amount.GreaterThan(remaining) {
		return CaptureResult{}, fmt.Errorf("%w: capture amount %s exceeds remaining hold amount %s", ErrInvalidHold, request.Amount, remaining)
	}
	if request.CounterpartyAccountID == hold.AccountID {
		return CaptureResult{}, fmt.Errorf("%w: counterparty account must differ from the hold account", ErrInvalidPosting)
	}

	postings := []Posting{
		{AccountID: hold.AccountID, AssetCode: hold.AssetCode, Amount: request.Amount, Direction: PostingDirectionDebit, Sequence: 1},
		{AccountID: request.CounterpartyAccountID, AssetCode: hold.AssetCode, Amount: request.Amount, Direction: PostingDirectionCredit, Sequence: 2},
	}
	requestHash := captureJournalRequestHash(entry, hold, request)
	journal, err := s.postJournalTx(ctx, tx, entry, postings, requestHash)
	if err != nil {
		return CaptureResult{}, err
	}

	newCaptured := hold.CapturedAmount.Add(request.Amount)
	consumed := newConsumedByCapture(hold, newCaptured, request.ReleaseRemainder)
	status := HoldStatusActive
	if consumed {
		status = HoldStatusCaptured
	}
	row := tx.QueryRowContext(ctx, `
		UPDATE ledger_holds
		SET captured_amount = ?, status = ?::ledger_hold_status, captured_journal_entry_id = ?::uuid, updated_at = NOW()
		WHERE id = ?::uuid
		RETURNING `+holdColumns,
		newCaptured,
		string(status),
		journal.ID,
		hold.ID,
	)
	updated, err := scanHold(row)
	if err != nil {
		return CaptureResult{}, fmt.Errorf("update captured hold %s: %w", hold.ID, err)
	}
	return CaptureResult{Hold: updated, Journal: journal}, nil
}

func newConsumedByCapture(hold Hold, newCaptured decimal.Decimal, releaseRemainder bool) bool {
	if releaseRemainder {
		return true
	}
	return newCaptured.GreaterThanOrEqual(hold.Amount)
}

func captureJournalRequestHash(entry JournalEntry, hold Hold, request CaptureHoldRequest) string {
	postings := []Posting{
		{AccountID: hold.AccountID, AssetCode: hold.AssetCode, Amount: request.Amount, Direction: PostingDirectionDebit, Sequence: 1},
		{AccountID: request.CounterpartyAccountID, AssetCode: hold.AssetCode, Amount: request.Amount, Direction: PostingDirectionCredit, Sequence: 2},
	}
	base := journalRequestHash(entry, postings)
	sum := sha256.Sum256([]byte(base + ":" + hold.ID + ":" + strconv.FormatBool(request.ReleaseRemainder)))
	return hex.EncodeToString(sum[:])
}
