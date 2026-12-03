// Package settlement computes net merchant settlement obligations from
// acquiring activity and drives the merchant payout lifecycle. The merchant
// payable ledger balance is the source of truth for the net obligation:
// captures credit it net of fees and reserve, refunds debit it at gross, and
// completed payouts debit it as funds leave.
package settlement

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/shopspring/decimal"
	"github.com/uptrace/bun"

	"full_card/internal/events"
	"full_card/internal/ledger"
	"full_card/internal/payouts"
)

var (
	ErrInvalidRequest      = errors.New("settlement: invalid request")
	ErrNotFound            = errors.New("settlement: not found")
	ErrIdempotencyConflict = errors.New("settlement: idempotency key conflict")
)

type BatchStatus string

const (
	BatchCalculated    BatchStatus = "CALCULATED"
	BatchPayoutCreated BatchStatus = "PAYOUT_CREATED"
	BatchSettled       BatchStatus = "SETTLED"
	BatchFailed        BatchStatus = "FAILED"
)

type Batch struct {
	ID              string          `json:"id"`
	IdempotencyKey  string          `json:"idempotency_key"`
	MerchantID      string          `json:"merchant_id"`
	AssetCode       string          `json:"asset_code"`
	CutoffAt        time.Time       `json:"cutoff_at"`
	GrossCaptured   decimal.Decimal `json:"gross_captured"`
	Refunds         decimal.Decimal `json:"refunds"`
	ReserveReleased decimal.Decimal `json:"reserve_released"`
	PayoutAmount    decimal.Decimal `json:"payout_amount"`
	MerchantBalance decimal.Decimal `json:"merchant_balance"`
	ReserveBalance  decimal.Decimal `json:"reserve_balance"`
	Status          BatchStatus     `json:"status"`
	PayoutID        string          `json:"payout_id,omitempty"`
	RequestHash     string          `json:"request_hash"`
	CreatedAt       time.Time       `json:"created_at"`
	UpdatedAt       time.Time       `json:"updated_at"`
}

type GenerateRequest struct {
	IdempotencyKey       string          `json:"idempotency_key"`
	MerchantID           string          `json:"merchant_id"`
	CutoffAt             time.Time       `json:"cutoff_at"`
	ReserveReleaseAmount decimal.Decimal `json:"reserve_release_amount"`
	Rail                 string          `json:"rail"`
	Destination          map[string]any  `json:"destination"`
}

// MerchantAccounts resolves the merchant's settlement and reserve ledger
// accounts. Implemented by the acquiring merchant store.
type MerchantAccounts interface {
	GetMerchant(ctx context.Context, id string) (Merchant, error)
}

// Merchant is the settlement-relevant projection of an acquiring merchant.
type Merchant struct {
	ID                  string
	SettlementAccountID string
	ReserveAccountID    string
	AssetCode           string
}

// MerchantResolver adapts any merchant store with a GetMerchant method
// returning these fields.
type MerchantResolver func(ctx context.Context, id string) (Merchant, error)

func (f MerchantResolver) GetMerchant(ctx context.Context, id string) (Merchant, error) {
	return f(ctx, id)
}

// PayoutCreator is the payouts module port.
type PayoutCreator interface {
	Create(ctx context.Context, request payouts.CreateRequest) (payouts.Payout, error)
	Get(ctx context.Context, payoutID string) (payouts.Payout, error)
}

type Service struct {
	db        *bun.DB
	ledger    ledger.Service
	merchants MerchantAccounts
	payouts   PayoutCreator
	events    *events.Emitter
}

// WithEvents wires domain-event emission for batch lifecycle events.
func (s *Service) WithEvents(emitter *events.Emitter) {
	s.events = emitter
}

func NewService(db *bun.DB, ledgerService ledger.Service, merchants MerchantAccounts, payoutService PayoutCreator) *Service {
	return &Service{db: db, ledger: ledgerService, merchants: merchants, payouts: payoutService}
}

func hashRequest(request GenerateRequest) string {
	sum := sha256.Sum256([]byte(strings.Join([]string{
		"settlement", request.IdempotencyKey, request.MerchantID, request.CutoffAt.UTC().Format(time.RFC3339Nano),
		request.ReserveReleaseAmount.String(), request.Rail,
	}, "|")))
	return hex.EncodeToString(sum[:])
}

// Generate computes the net settlement obligation for a merchant, marks the
// covered acquiring events settled, optionally releases reserve into the
// payable balance first, and creates the payout instruction when the net
// obligation is positive. The merchant payable balance is authoritative —
// it already nets capture waterfalls, refunds, and previously paid amounts.
func (s *Service) Generate(ctx context.Context, request GenerateRequest) (Batch, error) {
	if request.IdempotencyKey == "" || request.MerchantID == "" || request.CutoffAt.IsZero() {
		return Batch{}, fmt.Errorf("%w: key, merchant and cutoff are required", ErrInvalidRequest)
	}
	if request.ReserveReleaseAmount.IsNegative() {
		return Batch{}, fmt.Errorf("%w: reserve release cannot be negative", ErrInvalidRequest)
	}
	requestHash := hashRequest(request)
	if existing, err := s.batchByKey(ctx, request.IdempotencyKey); err == nil {
		if existing.RequestHash != requestHash {
			return Batch{}, fmt.Errorf("%w: settlement key %s reused with a different payload", ErrIdempotencyConflict, request.IdempotencyKey)
		}
		return existing, nil
	}
	merchant, err := s.merchants.GetMerchant(ctx, request.MerchantID)
	if err != nil {
		return Batch{}, err
	}
	if request.ReserveReleaseAmount.IsPositive() {
		if err := s.releaseReserve(ctx, merchant, request); err != nil {
			return Batch{}, err
		}
	}
	balance, err := s.ledger.Balance(ctx, merchant.SettlementAccountID)
	if err != nil {
		return Batch{}, fmt.Errorf("read merchant payable balance: %w", err)
	}
	var reserveBalance decimal.Decimal
	if merchant.ReserveAccountID != "" {
		reserveBalance, err = s.ledger.Balance(ctx, merchant.ReserveAccountID)
		if err != nil {
			return Batch{}, fmt.Errorf("read reserve balance: %w", err)
		}
	}
	payoutAmount := balance
	if payoutAmount.IsNegative() {
		payoutAmount = decimal.Zero
	}
	if !payoutAmount.IsPositive() || request.Rail == "" || s.payouts == nil {
		// Nothing to pay out, no rail requested, or payouts unconfigured:
		// record the calculation only.
		batch, err := s.insertBatch(ctx, request, requestHash, merchant, balance, reserveBalance, payoutAmount)
		if err != nil {
			return Batch{}, err
		}
		return batch, nil
	}
	batch, err := s.insertBatch(ctx, request, requestHash, merchant, balance, reserveBalance, payoutAmount)
	if err != nil {
		return Batch{}, err
	}
	payout, err := s.payouts.Create(ctx, payouts.CreateRequest{
		IdempotencyKey:    "settlement-payout:" + batch.IdempotencyKey,
		MerchantID:        request.MerchantID,
		Rail:              request.Rail,
		Amount:            payoutAmount,
		AssetCode:         merchant.AssetCode,
		Destination:       request.Destination,
		SourceAccountID:   merchant.SettlementAccountID,
		SettlementBatchID: batch.ID,
	})
	if err != nil {
		return Batch{}, fmt.Errorf("create settlement payout: %w", err)
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE settlement_batches SET status = 'PAYOUT_CREATED', payout_id = ?::uuid, updated_at = NOW() WHERE id = ?::uuid`, payout.ID, batch.ID); err != nil {
		return Batch{}, fmt.Errorf("link settlement payout: %w", err)
	}
	batch.Status = BatchPayoutCreated
	batch.PayoutID = payout.ID
	return batch, nil
}

func (s *Service) insertBatch(ctx context.Context, request GenerateRequest, requestHash string, merchant Merchant, balance, reserveBalance, payoutAmount decimal.Decimal) (Batch, error) {
	var batch Batch
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		row := tx.QueryRowContext(ctx, `
			INSERT INTO settlement_batches (idempotency_key, merchant_id, asset_code, cutoff_at, gross_captured, refunds, reserve_released, payout_amount, merchant_balance, reserve_balance, status, request_hash)
			VALUES (?, ?::uuid, ?, ?, ?, ?, ?, ?, ?, ?, 'CALCULATED', ?)
			RETURNING id::text, created_at, updated_at`,
			request.IdempotencyKey, request.MerchantID, merchant.AssetCode, request.CutoffAt.UTC(),
			decimal.Zero, decimal.Zero, request.ReserveReleaseAmount, payoutAmount, balance, reserveBalance, requestHash)
		if err := row.Scan(&batch.ID, &batch.CreatedAt, &batch.UpdatedAt); err != nil {
			return err
		}
		result, err := tx.ExecContext(ctx, `
			UPDATE acquiring_events SET settlement_batch_id = ?::uuid
			WHERE settlement_batch_id IS NULL AND occurred_at < ?
			  AND transaction_id IN (SELECT id FROM acquiring_transactions WHERE merchant_id = ?::uuid)`,
			batch.ID, request.CutoffAt.UTC(), request.MerchantID)
		if err != nil {
			return fmt.Errorf("mark events settled: %w", err)
		}
		_ = result
		return nil
	})
	if err != nil {
		if strings.Contains(err.Error(), "duplicate key") {
			if existing, lookupErr := s.batchByKey(ctx, request.IdempotencyKey); lookupErr == nil && existing.RequestHash == requestHash {
				return existing, nil
			}
			return Batch{}, fmt.Errorf("%w: settlement key %s reused with a different payload", ErrIdempotencyConflict, request.IdempotencyKey)
		}
		return Batch{}, fmt.Errorf("insert settlement batch: %w", err)
	}
	batch.IdempotencyKey = request.IdempotencyKey
	batch.MerchantID = request.MerchantID
	batch.AssetCode = merchant.AssetCode
	batch.CutoffAt = request.CutoffAt.UTC()
	batch.ReserveReleased = request.ReserveReleaseAmount
	batch.PayoutAmount = payoutAmount
	batch.MerchantBalance = balance
	batch.ReserveBalance = reserveBalance
	batch.Status = BatchCalculated
	batch.RequestHash = requestHash
	return batch, nil
}

func (s *Service) releaseReserve(ctx context.Context, merchant Merchant, request GenerateRequest) error {
	postings := []ledger.Posting{
		{AccountID: merchant.ReserveAccountID, AssetCode: merchant.AssetCode, Direction: ledger.PostingDirectionDebit, Amount: request.ReserveReleaseAmount, Sequence: 1},
		{AccountID: merchant.SettlementAccountID, AssetCode: merchant.AssetCode, Direction: ledger.PostingDirectionCredit, Amount: request.ReserveReleaseAmount, Sequence: 2},
	}
	_, err := s.ledger.PostJournal(ctx, ledger.JournalEntry{
		IdempotencyKey: "settlement-reserve-release:" + request.IdempotencyKey,
		Type:           "RESERVE_RELEASE",
		ReferenceType:  "settlement_batch",
		ReferenceID:    request.IdempotencyKey,
		Status:         ledger.JournalStatusPosted,
		OccurredAt:     time.Now().UTC(),
	}, postings)
	if err != nil {
		return fmt.Errorf("post reserve release: %w", err)
	}
	return nil
}

// Refresh synchronizes the batch with its payout: settled payouts settle the
// batch, failed payouts fail it. Batches without payouts stay CALCULATED.
func (s *Service) Refresh(ctx context.Context, batchID string) (Batch, error) {
	batch, err := s.Get(ctx, batchID)
	if err != nil {
		return Batch{}, err
	}
	if batch.PayoutID == "" || batch.Status == BatchSettled || batch.Status == BatchFailed {
		return batch, nil
	}
	payout, err := s.payouts.Get(ctx, batch.PayoutID)
	if err != nil {
		return Batch{}, err
	}
	var status BatchStatus
	switch payout.Status {
	case payouts.StatusSettled, payouts.StatusClosed:
		status = BatchSettled
	case payouts.StatusFailed:
		status = BatchFailed
	default:
		return batch, nil
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE settlement_batches SET status = ?, updated_at = NOW() WHERE id = ?::uuid`, string(status), batch.ID); err != nil {
		return Batch{}, err
	}
	batch.Status = status
	s.events.Emit(ctx, "settlement.batch."+strings.ToLower(string(status)), "settlement_batch", batch.ID, map[string]any{
		"merchant_id": batch.MerchantID, "payout_id": batch.PayoutID, "payout_amount": batch.PayoutAmount.String(),
		"asset_code": batch.AssetCode, "status": string(status),
	})
	return batch, nil
}

// Position projects treasury exposure for one merchant: the payable balance
// owed, the reserve held back, and funds currently frozen by pending payouts.
func (s *Service) Position(ctx context.Context, merchantID string) (Position, error) {
	merchant, err := s.merchants.GetMerchant(ctx, merchantID)
	if err != nil {
		return Position{}, err
	}
	payable, err := s.ledger.Balance(ctx, merchant.SettlementAccountID)
	if err != nil {
		return Position{}, err
	}
	available, err := s.ledger.AvailableBalance(ctx, merchant.SettlementAccountID)
	if err != nil {
		return Position{}, err
	}
	position := Position{MerchantID: merchantID, PayableBalance: payable, AvailableBalance: available, HeldForPayouts: payable.Sub(available)}
	if merchant.ReserveAccountID != "" {
		reserve, err := s.ledger.Balance(ctx, merchant.ReserveAccountID)
		if err != nil {
			return Position{}, err
		}
		position.ReserveBalance = reserve
	}
	return position, nil
}

type Position struct {
	MerchantID       string          `json:"merchant_id"`
	PayableBalance   decimal.Decimal `json:"payable_balance"`
	AvailableBalance decimal.Decimal `json:"available_balance"`
	HeldForPayouts   decimal.Decimal `json:"held_for_payouts"`
	ReserveBalance   decimal.Decimal `json:"reserve_balance"`
}

func (s *Service) Get(ctx context.Context, batchID string) (Batch, error) {
	batch, err := scanBatch(s.db.QueryRowContext(ctx, `SELECT `+batchColumns+` FROM settlement_batches WHERE id = ?::uuid`, batchID))
	if err == sql.ErrNoRows {
		return Batch{}, fmt.Errorf("%w: batch %s", ErrNotFound, batchID)
	}
	return batch, err
}

func (s *Service) batchByKey(ctx context.Context, key string) (Batch, error) {
	batch, err := scanBatch(s.db.QueryRowContext(ctx, `SELECT `+batchColumns+` FROM settlement_batches WHERE idempotency_key = ?`, key))
	if err == sql.ErrNoRows {
		return Batch{}, fmt.Errorf("%w: key %s", ErrNotFound, key)
	}
	return batch, err
}

const batchColumns = `id::text, idempotency_key, merchant_id::text, asset_code, cutoff_at, gross_captured, refunds, reserve_released, payout_amount, merchant_balance, reserve_balance, status, COALESCE(payout_id::text, ''), request_hash, created_at, updated_at`

func scanBatch(row interface{ Scan(...any) error }) (Batch, error) {
	var batch Batch
	var status string
	if err := row.Scan(
		&batch.ID, &batch.IdempotencyKey, &batch.MerchantID, &batch.AssetCode, &batch.CutoffAt,
		&batch.GrossCaptured, &batch.Refunds, &batch.ReserveReleased, &batch.PayoutAmount,
		&batch.MerchantBalance, &batch.ReserveBalance, &status, &batch.PayoutID, &batch.RequestHash,
		&batch.CreatedAt, &batch.UpdatedAt,
	); err != nil {
		return Batch{}, err
	}
	batch.Status = BatchStatus(status)
	return batch, nil
}
