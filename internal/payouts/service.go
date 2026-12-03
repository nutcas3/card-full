package payouts

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/shopspring/decimal"
	"github.com/uptrace/bun"

	"full_card/internal/events"
	"full_card/internal/ledger"
)

type CreateRequest struct {
	IdempotencyKey    string          `json:"idempotency_key"`
	MerchantID        string          `json:"merchant_id"`
	Rail              string          `json:"rail"`
	Amount            decimal.Decimal `json:"amount"`
	AssetCode         string          `json:"asset_code"`
	Destination       map[string]any  `json:"destination"`
	SourceAccountID   string          `json:"source_account_id"`
	SettlementBatchID string          `json:"settlement_batch_id,omitempty"`
}

// Service orchestrates payouts through the rail-agnostic state machine:
// compliance screening, ledger hold reservation, rail submission, and
// provider-status-driven settlement. Settlement captures the hold into the
// rail clearing account; failure releases it, so funds are never both paid
// out and available.
type Service struct {
	db           *bun.DB
	ledger       ledger.Service
	screener     Screener
	rails        map[string]Rail
	railAccounts map[string]string
	events       *events.Emitter
}

// WithEvents wires domain-event emission for payout state transitions.
func (s *Service) WithEvents(emitter *events.Emitter) {
	s.events = emitter
}

func NewService(db *bun.DB, ledgerService ledger.Service, screener Screener, rails map[string]Rail, railAccounts map[string]string) *Service {
	if screener == nil {
		screener = PassThroughScreener()
	}
	return &Service{db: db, ledger: ledgerService, screener: screener, rails: rails, railAccounts: railAccounts}
}

func hashRequest(request CreateRequest) string {
	destination, _ := json.Marshal(request.Destination)
	parts := []string{
		"payout", request.IdempotencyKey, request.MerchantID, request.Rail, request.Amount.String(),
		request.AssetCode, string(destination), request.SourceAccountID, request.SettlementBatchID,
	}
	sum := sha256.Sum256([]byte(strings.Join(parts, "|")))
	return hex.EncodeToString(sum[:])
}

func (s *Service) Create(ctx context.Context, request CreateRequest) (Payout, error) {
	if request.IdempotencyKey == "" || request.MerchantID == "" || request.Rail == "" || !request.Amount.IsPositive() || request.AssetCode == "" || request.SourceAccountID == "" {
		return Payout{}, fmt.Errorf("%w: key, merchant, rail, positive amount, asset and source account are required", ErrInvalidPayout)
	}
	rail, ok := s.rails[request.Rail]
	if !ok {
		return Payout{}, fmt.Errorf("%w: unknown rail %q", ErrInvalidPayout, request.Rail)
	}
	if _, ok := s.railAccounts[request.Rail]; !ok {
		return Payout{}, fmt.Errorf("%w: no clearing account configured for rail %q", ErrInvalidPayout, request.Rail)
	}
	requestHash := hashRequest(request)
	if existing, err := s.payoutByKey(ctx, request.IdempotencyKey); err == nil {
		if existing.RequestHash != requestHash {
			return Payout{}, fmt.Errorf("%w: payout key %s reused with a different payload", ErrIdempotencyConflict, request.IdempotencyKey)
		}
		return existing, nil
	}
	payout, err := s.insert(ctx, request, requestHash)
	if err != nil {
		if strings.Contains(err.Error(), "duplicate key") {
			if existing, lookupErr := s.payoutByKey(ctx, request.IdempotencyKey); lookupErr == nil && existing.RequestHash == requestHash {
				return existing, nil
			}
			return Payout{}, fmt.Errorf("%w: payout key %s reused with a different payload", ErrIdempotencyConflict, request.IdempotencyKey)
		}
		return Payout{}, fmt.Errorf("persist payout: %w", err)
	}
	if err := s.screener.ScreenDestination(ctx, request.Destination); err != nil {
		s.failEarly(ctx, payout.ID, fmt.Sprintf("compliance screening: %v", err))
		return Payout{}, fmt.Errorf("compliance screening: %w", err)
	}
	payout, err = s.transition(ctx, payout.ID, StatusComplianceChecked)
	if err != nil {
		return Payout{}, err
	}
	hold, err := s.ledger.PlaceHold(ctx, ledger.Hold{
		AccountID:      request.SourceAccountID,
		AssetCode:      request.AssetCode,
		Amount:         request.Amount,
		ReferenceType:  "payout",
		ReferenceID:    payout.ID,
		IdempotencyKey: "payout-hold:" + payout.IdempotencyKey,
	})
	if err != nil {
		s.failEarly(ctx, payout.ID, fmt.Sprintf("reserve funds: %v", err))
		return Payout{}, fmt.Errorf("reserve payout funds: %w", err)
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE payouts SET hold_id = ?::uuid WHERE id = ?::uuid`, hold.ID, payout.ID); err != nil {
		return Payout{}, fmt.Errorf("link payout hold: %w", err)
	}
	payout, err = s.transition(ctx, payout.ID, StatusFundsReserved)
	if err != nil {
		return Payout{}, err
	}
	submission, err := rail.Submit(ctx, payout)
	if err != nil {
		s.failWithRelease(ctx, payout.ID, hold.ID, fmt.Sprintf("rail submission: %v", err))
		return Payout{}, fmt.Errorf("submit payout to rail: %w", err)
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE payouts SET provider_reference = ?, updated_at = NOW() WHERE id = ?::uuid`, submission.ProviderReference, payout.ID); err != nil {
		return Payout{}, fmt.Errorf("store provider reference: %w", err)
	}
	payout, err = s.transition(ctx, payout.ID, StatusSubmitted)
	if err != nil {
		return Payout{}, err
	}
	if !submission.Accepted {
		s.failWithRelease(ctx, payout.ID, hold.ID, nullableReason(submission.FailureReason))
		return s.Get(ctx, payout.ID)
	}
	return payout, nil
}

// Refresh polls the rail for provider status and settles or fails the payout:
// settlement captures the reserved hold into the rail clearing account and
// closes the payout; failure releases the hold so merchant funds become
// available again.
func (s *Service) Refresh(ctx context.Context, payoutID string) (Payout, error) {
	payout, err := s.Get(ctx, payoutID)
	if err != nil {
		return Payout{}, err
	}
	switch payout.Status {
	case StatusSubmitted, StatusAccepted, StatusPending:
	default:
		return payout, nil
	}
	rail, ok := s.rails[payout.Rail]
	if !ok {
		return Payout{}, fmt.Errorf("%w: unknown rail %q", ErrInvalidPayout, payout.Rail)
	}
	status, err := rail.Status(ctx, payout.ProviderReference)
	if err != nil {
		return Payout{}, fmt.Errorf("poll rail status: %w", err)
	}
	if status.Settled {
		if _, err := s.ledger.CaptureHold(ctx, ledger.CaptureHoldRequest{
			HoldID:                payout.HoldID,
			Amount:                payout.Amount,
			CounterpartyAccountID: s.railAccounts[payout.Rail],
			ReleaseRemainder:      true,
			Entry: ledger.JournalEntry{
				IdempotencyKey: "payout-settle:" + payout.IdempotencyKey,
				Type:           "PAYOUT_SETTLEMENT",
				ReferenceType:  "payout",
				ReferenceID:    payout.ID,
				Status:         ledger.JournalStatusPosted,
				OccurredAt:     time.Now().UTC(),
			},
		}); err != nil {
			return Payout{}, fmt.Errorf("settle payout hold: %w", err)
		}
		if _, err := s.transition(ctx, payout.ID, StatusSettled); err != nil {
			return Payout{}, err
		}
		return s.transition(ctx, payout.ID, StatusClosed)
	}
	if status.Failed {
		s.failWithRelease(ctx, payout.ID, payout.HoldID, nullableReason(status.FailureReason))
		return s.Get(ctx, payout.ID)
	}
	return payout, nil
}

func (s *Service) failEarly(ctx context.Context, payoutID, reason string) {
	if _, err := s.db.ExecContext(ctx, `UPDATE payouts SET status = 'FAILED', failure_reason = ?, updated_at = NOW() WHERE id = ?::uuid`, reason, payoutID); err != nil {
		return
	}
	_, _ = s.transition(ctx, payoutID, StatusClosed)
}

// failWithRelease releases the reserved hold before failing the payout so the
// merchant's funds are never stranded by a failed rail submission.
func (s *Service) failWithRelease(ctx context.Context, payoutID, holdID, reason string) {
	if holdID != "" {
		_, _ = s.ledger.ReleaseHold(ctx, holdID)
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE payouts SET status = 'FAILED', failure_reason = ?, updated_at = NOW() WHERE id = ?::uuid`, reason, payoutID); err != nil {
		return
	}
	_, _ = s.transition(ctx, payoutID, StatusClosed)
}

func nullableReason(reason string) string {
	if reason == "" {
		return "rail rejected the payout"
	}
	return reason
}

func (s *Service) transition(ctx context.Context, payoutID string, to Status) (Payout, error) {
	payout, err := s.Get(ctx, payoutID)
	if err != nil {
		return Payout{}, err
	}
	if payout.Status == to {
		return payout, nil
	}
	if err := ValidateTransition(payout.Status, to); err != nil {
		return Payout{}, err
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE payouts SET status = ?, updated_at = NOW() WHERE id = ?::uuid`, string(to), payoutID); err != nil {
		return Payout{}, fmt.Errorf("transition payout %s to %s: %w", payoutID, to, err)
	}
	payout.Status = to
	s.events.Emit(ctx, "payout."+strings.ToLower(string(to)), "payout", payoutID, map[string]any{
		"merchant_id": payout.MerchantID, "rail": payout.Rail, "amount": payout.Amount.String(),
		"asset_code": payout.AssetCode, "status": string(to),
	})
	return payout, nil
}

func (s *Service) Get(ctx context.Context, payoutID string) (Payout, error) {
	payout, err := scanPayout(s.db.QueryRowContext(ctx, `SELECT `+payoutColumns+` FROM payouts WHERE id = ?::uuid`, payoutID))
	if err == sql.ErrNoRows {
		return Payout{}, fmt.Errorf("%w: %s", ErrNotFound, payoutID)
	}
	return payout, err
}

// ByProviderReference loads the payout a provider callback refers to.
func (s *Service) ByProviderReference(ctx context.Context, reference string) (Payout, error) {
	payout, err := scanPayout(s.db.QueryRowContext(ctx, "SELECT "+payoutColumns+" FROM payouts WHERE provider_reference = ?", reference))
	if err == sql.ErrNoRows {
		return Payout{}, fmt.Errorf("%w: provider reference %s", ErrNotFound, reference)
	}
	return payout, err
}

func (s *Service) payoutByKey(ctx context.Context, key string) (Payout, error) {
	payout, err := scanPayout(s.db.QueryRowContext(ctx, `SELECT `+payoutColumns+` FROM payouts WHERE idempotency_key = ?`, key))
	if err == sql.ErrNoRows {
		return Payout{}, fmt.Errorf("%w: key %s", ErrNotFound, key)
	}
	return payout, err
}

func (s *Service) insert(ctx context.Context, request CreateRequest, requestHash string) (Payout, error) {
	destination, err := json.Marshal(request.Destination)
	if err != nil {
		return Payout{}, fmt.Errorf("%w: destination must be json-encodable", ErrInvalidPayout)
	}
	return scanPayout(s.db.QueryRowContext(ctx, `
		INSERT INTO payouts (idempotency_key, merchant_id, rail, amount, asset_code, destination, status, settlement_batch_id, request_hash)
		VALUES (?, ?::uuid, ?, ?, ?, ?::jsonb, 'CREATED', ?::uuid, ?)
		RETURNING `+payoutColumns,
		request.IdempotencyKey, request.MerchantID, request.Rail, request.Amount, request.AssetCode,
		string(destination), nullableUUID(request.SettlementBatchID), requestHash))
}

const payoutColumns = `id::text, idempotency_key, merchant_id::text, rail, amount, asset_code, destination, status, COALESCE(hold_id::text, ''), COALESCE(provider_reference, ''), COALESCE(failure_reason, ''), COALESCE(settlement_batch_id::text, ''), request_hash, created_at, updated_at`

func scanPayout(row interface{ Scan(...any) error }) (Payout, error) {
	var payout Payout
	var status string
	var destination []byte
	if err := row.Scan(
		&payout.ID, &payout.IdempotencyKey, &payout.MerchantID, &payout.Rail, &payout.Amount, &payout.AssetCode,
		&destination, &status, &payout.HoldID, &payout.ProviderReference, &payout.FailureReason,
		&payout.SettlementBatchID, &payout.RequestHash, &payout.CreatedAt, &payout.UpdatedAt,
	); err != nil {
		return Payout{}, err
	}
	payout.Status = Status(status)
	if err := json.Unmarshal(destination, &payout.Destination); err != nil {
		return Payout{}, fmt.Errorf("decode payout destination: %w", err)
	}
	return payout, nil
}

func nullableUUID(value string) any {
	if value == "" {
		return nil
	}
	return value
}
