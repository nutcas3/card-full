package issuing

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/shopspring/decimal"

	"full_card/internal/ledger"
)

func ValidateClearingRequest(request ClearingRequest) error {
	if strings.TrimSpace(request.IdempotencyKey) == "" {
		return fmt.Errorf("%w: idempotency key is required", ErrInvalidAuthorization)
	}
	if strings.TrimSpace(request.CardID) == "" {
		return fmt.Errorf("%w: card id is required", ErrInvalidAuthorization)
	}
	if !request.Amount.IsPositive() {
		return fmt.Errorf("%w: amount must be positive", ErrInvalidAuthorization)
	}
	if len(request.Currency) != 3 || strings.ToUpper(request.Currency) != request.Currency {
		return fmt.Errorf("%w: currency must be an uppercase ISO 4217 code", ErrInvalidAuthorization)
	}
	if strings.TrimSpace(request.STAN) == "" || strings.TrimSpace(request.RRN) == "" {
		return fmt.Errorf("%w: stan and rrn are required", ErrInvalidAuthorization)
	}
	if strings.TrimSpace(request.SettlementAccountID) == "" {
		return fmt.Errorf("%w: settlement account id is required", ErrInvalidAuthorization)
	}
	return nil
}

func clearingRequestHash(request ClearingRequest) (string, error) {
	canonical := struct {
		CardID              string `json:"card_id"`
		Amount              string `json:"amount"`
		Currency            string `json:"currency"`
		STAN                string `json:"stan"`
		RRN                 string `json:"rrn"`
		SettlementAccountID string `json:"settlement_account_id"`
		OccurredAt          string `json:"occurred_at"`
	}{
		CardID:              request.CardID,
		Amount:              request.Amount.String(),
		Currency:            request.Currency,
		STAN:                request.STAN,
		RRN:                 request.RRN,
		SettlementAccountID: request.SettlementAccountID,
		OccurredAt:          request.OccurredAt.UTC().Format(time.RFC3339Nano),
	}
	encoded, err := json.Marshal(canonical)
	if err != nil {
		return "", fmt.Errorf("marshal clearing request: %w", err)
	}
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:]), nil
}

func (s *DecisionService) Clear(ctx context.Context, request ClearingRequest) (ClearingRecord, error) {
	if err := ValidateClearingRequest(request); err != nil {
		return ClearingRecord{}, err
	}
	if request.OccurredAt.IsZero() {
		request.OccurredAt = time.Now().UTC()
	}
	requestHash, err := clearingRequestHash(request)
	if err != nil {
		return ClearingRecord{}, err
	}

	if existing, err := clearingByIdempotencyKey(ctx, s.db, request.IdempotencyKey); err == nil {
		if existing.RequestHash != requestHash {
			return ClearingRecord{}, fmt.Errorf("%w: %s", ErrIdempotencyConflict, request.IdempotencyKey)
		}
		return existing, nil
	} else if !errors.Is(err, ErrNotFound) {
		return ClearingRecord{}, err
	}

	card, err := s.cards.GetCard(ctx, request.CardID)
	if err != nil {
		return ClearingRecord{}, err
	}

	authorization, authErr := authorizationByNetworkReference(ctx, s.db, card.ID, request.STAN, request.RRN)
	clearable := authErr == nil && (authorization.Status == AuthorizationStatusApproved || authorization.Status == AuthorizationStatusPartiallyCleared) && authorization.HoldID != ""
	if authErr != nil && !errors.Is(authErr, ErrNotFound) {
		return ClearingRecord{}, authErr
	}

	var record ClearingRecord
	if clearable {
		record, err = s.captureClearedAuthorization(ctx, request, requestHash, authorization)
		if errors.Is(err, ledger.ErrInvalidState) {
			record, err = s.forcePostLinked(ctx, request, requestHash, authorization.ID)
		}
	} else {
		linkedAuthorization := ""
		if authErr == nil {
			linkedAuthorization = authorization.ID
		}
		record, err = s.forcePost(ctx, request, requestHash, card, linkedAuthorization)
	}
	if err != nil {
		return ClearingRecord{}, err
	}
	return record, nil
}

func (s *DecisionService) captureClearedAuthorization(ctx context.Context, request ClearingRequest, requestHash string, authorization Authorization) (ClearingRecord, error) {
	hold, err := s.ledger.GetHold(ctx, authorization.HoldID)
	if err != nil {
		return ClearingRecord{}, fmt.Errorf("load authorization hold: %w", err)
	}
	remaining := hold.Amount.Sub(hold.CapturedAmount)
	captureAmount := decimal.Min(request.Amount, remaining)
	if !captureAmount.IsPositive() {
		return s.forcePostLinked(ctx, request, requestHash, authorization.ID)
	}
	mismatch := request.Amount.Sub(captureAmount)
	if mismatch.IsNegative() {
		mismatch = decimal.Zero
	}

	capture, err := s.ledger.CaptureHold(ctx, ledger.CaptureHoldRequest{
		HoldID:                hold.ID,
		Amount:                captureAmount,
		CounterpartyAccountID: request.SettlementAccountID,
		ReleaseRemainder:      captureAmount.GreaterThanOrEqual(remaining),
		Entry: ledger.JournalEntry{
			IdempotencyKey: "clearing-capture:" + request.IdempotencyKey,
			Type:           "CLEARING_CAPTURE",
			ReferenceType:  "clearing_record",
			ReferenceID:    request.IdempotencyKey,
			OccurredAt:     request.OccurredAt,
		},
	})
	if err != nil {
		return ClearingRecord{}, fmt.Errorf("capture authorization hold: %w", err)
	}

	cleared := capture.Hold.CapturedAmount.GreaterThanOrEqual(authorization.Amount)
	status := ClearingStatusPartiallyCleared
	if cleared {
		status = ClearingStatusCleared
	}

	record, err := s.insertClearingRecord(ctx, ClearingRecord{
		IdempotencyKey:        request.IdempotencyKey,
		CardID:                request.CardID,
		AuthorizationID:       authorization.ID,
		Amount:                request.Amount,
		AssetCode:             request.Currency,
		STAN:                  request.STAN,
		RRN:                   request.RRN,
		Status:                status,
		CaptureJournalEntryID: capture.Journal.ID,
		MismatchAmount:        mismatch,
		RequestHash:           requestHash,
		OccurredAt:            request.OccurredAt,
	})
	if err != nil {
		return ClearingRecord{}, err
	}

	targetStatus := AuthorizationStatusPartiallyCleared
	if cleared {
		targetStatus = AuthorizationStatusCleared
	}
	if authorization.Status == AuthorizationStatusApproved || targetStatus == AuthorizationStatusCleared {
		if _, _, err := transitionAuthorizationStatus(ctx, s.db, authorization.ID, authorization.Status, targetStatus); err != nil {
			return ClearingRecord{}, fmt.Errorf("transition authorization after clearing: %w", err)
		}
	}
	return record, nil
}

func (s *DecisionService) forcePost(ctx context.Context, request ClearingRequest, requestHash string, card Card, authorizationID string) (ClearingRecord, error) {
	journal, err := s.ledger.PostJournal(ctx, ledger.JournalEntry{
		IdempotencyKey: "clearing-force-post:" + request.IdempotencyKey,
		Type:           "FORCE_POST",
		ReferenceType:  "clearing_record",
		ReferenceID:    request.IdempotencyKey,
		OccurredAt:     request.OccurredAt,
	}, []ledger.Posting{
		{AccountID: card.LedgerAccountID, AssetCode: request.Currency, Amount: request.Amount, Direction: ledger.PostingDirectionDebit, Sequence: 1},
		{AccountID: request.SettlementAccountID, AssetCode: request.Currency, Amount: request.Amount, Direction: ledger.PostingDirectionCredit, Sequence: 2},
	})
	if err != nil {
		return ClearingRecord{}, fmt.Errorf("force post clearing journal: %w", err)
	}
	return s.insertClearingRecord(ctx, ClearingRecord{
		IdempotencyKey:        request.IdempotencyKey,
		CardID:                request.CardID,
		AuthorizationID:       authorizationID,
		Amount:                request.Amount,
		AssetCode:             request.Currency,
		STAN:                  request.STAN,
		RRN:                   request.RRN,
		Status:                ClearingStatusForcePosted,
		CaptureJournalEntryID: journal.ID,
		ForcePost:             true,
		RequestHash:           requestHash,
		OccurredAt:            request.OccurredAt,
	})
}

func (s *DecisionService) forcePostLinked(ctx context.Context, request ClearingRequest, requestHash, authorizationID string) (ClearingRecord, error) {
	card, err := s.cards.GetCard(ctx, request.CardID)
	if err != nil {
		return ClearingRecord{}, err
	}
	return s.forcePost(ctx, request, requestHash, card, authorizationID)
}

func (s *DecisionService) insertClearingRecord(ctx context.Context, record ClearingRecord) (ClearingRecord, error) {
	stored, err := saveClearingRecord(ctx, s.db, record)
	if err == nil {
		return stored, nil
	}
	if existing, lookupErr := clearingByIdempotencyKey(ctx, s.db, record.IdempotencyKey); lookupErr == nil {
		if existing.RequestHash != record.RequestHash {
			return ClearingRecord{}, fmt.Errorf("%w: %s", ErrIdempotencyConflict, record.IdempotencyKey)
		}
		return existing, nil
	}
	return ClearingRecord{}, fmt.Errorf("insert clearing record: %w", err)
}
