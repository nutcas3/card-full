package acquiring

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/uptrace/bun"

	"full_card/internal/events"
	"full_card/internal/ledger"
	"full_card/internal/platformerrors"
	"full_card/internal/tax"
)

var (
	ErrInvalidRequest       = errors.New("acquiring: invalid request")
	ErrIdempotencyConflict  = errors.New("acquiring: idempotency key conflict")
	ErrMerchantInactive     = errors.New("acquiring: merchant is not active")
	ErrTransactionNotFound  = errors.New("acquiring: transaction not found")
	ErrInvalidCapture       = errors.New("acquiring: invalid capture")
	ErrInvalidRefund        = errors.New("acquiring: invalid refund")
	ErrInvalidReversal      = errors.New("acquiring: invalid reversal")
	errCaptureEventReplayed = errors.New("acquiring: capture event already recorded")
	errRefundEventReplayed  = errors.New("acquiring: refund event already recorded")
)

// AcquirerAccounts configures the platform-level ledger accounts acquiring
// journals post against. Merchant settlement and reserve accounts are
// resolved per-merchant. Capture journals use the net settlement model: the
// scheme remits gross less interchange and scheme costs, so the receivable
// debit is the net settlement amount and the pass-through costs are recorded
// analytically in journal metadata rather than as separate expense postings.
type AcquirerAccounts struct {
	SchemeReceivableAccountID string
	RevenueAccountID          string
	TaxLiabilityAccountID     string
}

type Service struct {
	db         *bun.DB
	merchants  *SQLStore
	ledger     ledger.Service
	authorizer Authorizer
	taxEngine  tax.Engine
	taxStore   *tax.SQLStore
	accounts   AcquirerAccounts
	fx         *FXConfig
	events     *events.Emitter
}

// WithEvents wires domain-event emission for capture lifecycle events.
func (s *Service) WithEvents(emitter *events.Emitter) {
	s.events = emitter
}

func NewService(db *bun.DB, merchants *SQLStore, ledgerService ledger.Service, authorizer Authorizer, taxEngine tax.Engine, taxStore *tax.SQLStore, accounts AcquirerAccounts) *Service {
	return &Service{
		db:         db,
		merchants:  merchants,
		ledger:     ledgerService,
		authorizer: authorizer,
		taxEngine:  taxEngine,
		taxStore:   taxStore,
		accounts:   accounts,
	}
}

func hashAuthorizationRequest(request AuthorizeRequest) string {
	sum := sha256.Sum256([]byte(strings.Join([]string{
		"acquiring-authorize", request.IdempotencyKey, request.MerchantID, request.Amount.String(),
		request.Currency, request.CardTokenRef, occurredOrNow(request.OccurredAt).Format(time.RFC3339Nano),
	}, "|")))
	return hex.EncodeToString(sum[:])
}

// Authorize validates the merchant, routes the authorization through the
// network port, and persists the outcome. Replay of the same idempotency key
// returns the original transaction without re-authorizing upstream; reuse of
// the key with a different payload is rejected.
func (s *Service) Authorize(ctx context.Context, request AuthorizeRequest) (Transaction, error) {
	if request.IdempotencyKey == "" || request.MerchantID == "" || !request.Amount.IsPositive() || request.Currency == "" || request.CardTokenRef == "" {
		return Transaction{}, fmt.Errorf("%w: key, merchant, positive amount, currency and token ref required", ErrInvalidRequest)
	}
	requestHash := hashAuthorizationRequest(request)
	if existing, err := transactionByIdempotencyKey(ctx, s.db, request.IdempotencyKey); err == nil {
		if existing.RequestHash != requestHash {
			return Transaction{}, fmt.Errorf("%w: authorization key %s reused with a different payload", ErrIdempotencyConflict, request.IdempotencyKey)
		}
		return existing, nil
	}
	merchant, err := s.merchants.GetMerchant(ctx, request.MerchantID)
	if err != nil {
		return Transaction{}, err
	}
	if merchant.Status != MerchantStatusActive {
		return Transaction{}, fmt.Errorf("%w: merchant %s is not active", ErrMerchantInactive, request.MerchantID)
	}
	schedule, err := s.merchants.ActiveFeeSchedule(ctx, request.MerchantID, occurredOrNow(request.OccurredAt))
	if err != nil {
		return Transaction{}, err
	}
	outcome, err := s.authorizer.Authorize(ctx, request)
	if err != nil {
		return Transaction{}, platformerrors.E("acquiring.authorize.route_upstream", err)
	}
	status := TransactionStatusAuthorized
	if !outcome.Approved {
		status = TransactionStatusDeclined
	}
	txn, err := saveTransaction(ctx, s.db, Transaction{
		IdempotencyKey: request.IdempotencyKey,
		MerchantID:     request.MerchantID,
		Amount:         request.Amount,
		AssetCode:      request.Currency,
		Status:         status,
		ApprovalCode:   outcome.ApprovalCode,
		ResponseCode:   outcome.ResponseCode,
		STAN:           outcome.STAN,
		RRN:            outcome.RRN,
		CardTokenRef:   request.CardTokenRef,
		FeeScheduleID:  schedule.ID,
		RequestHash:    requestHash,
		OccurredAt:     occurredOrNow(request.OccurredAt),
	})
	if err != nil {
		if strings.Contains(err.Error(), "duplicate key") {
			if existing, lookupErr := transactionByIdempotencyKey(ctx, s.db, request.IdempotencyKey); lookupErr == nil && existing.RequestHash == requestHash {
				return existing, nil
			}
			return Transaction{}, fmt.Errorf("%w: authorization key %s reused with a different payload", ErrIdempotencyConflict, request.IdempotencyKey)
		}
		return Transaction{}, platformerrors.E("acquiring.authorize.persist", err)
	}
	return txn, nil
}

// Capture moves funds for an authorized transaction using the merchant's fee
// waterfall: net settlement receivable from the scheme, pass-through expense
// accounts, merchant payable, reserve, and acquirer revenue. Fee taxes are
// evaluated against the active rule packages, persisted as an immutable
// calculation, and posted as a statutory split of revenue in a separate
// accrual journal.
func (s *Service) Capture(ctx context.Context, request CaptureRequest) (Transaction, error) {
	if request.IdempotencyKey == "" || request.TransactionID == "" || !request.Amount.IsPositive() {
		return Transaction{}, fmt.Errorf("%w: key, transaction and positive amount required", ErrInvalidRequest)
	}
	if existing, err := eventByIdempotencyKey(ctx, s.db, request.IdempotencyKey); err == nil && existing.Type == "CAPTURE" {
		return transactionByID(ctx, s.db, existing.TransactionID)
	}
	txn, err := transactionByID(ctx, s.db, request.TransactionID)
	if err != nil {
		return Transaction{}, err
	}
	if txn.Status != TransactionStatusAuthorized && txn.Status != TransactionStatusPartiallyCaptured {
		return Transaction{}, fmt.Errorf("%w: transaction %s is %s", ErrInvalidCapture, txn.ID, txn.Status)
	}
	if txn.CapturedAmount.Add(request.Amount).GreaterThan(txn.Amount) {
		return Transaction{}, fmt.Errorf("%w: capture exceeds authorized amount", ErrInvalidCapture)
	}
	merchant, err := s.merchants.GetMerchant(ctx, txn.MerchantID)
	if err != nil {
		return Transaction{}, err
	}
	schedule, err := s.merchants.ActiveFeeSchedule(ctx, txn.MerchantID, txn.OccurredAt)
	if err != nil {
		return Transaction{}, err
	}
	asset, err := s.ledger.GetAsset(ctx, txn.AssetCode)
	if err != nil {
		return Transaction{}, platformerrors.E("acquiring.capture.resolve_asset", err)
	}
	waterfall, err := CalculateWaterfall(request.Amount, schedule, merchant.ReserveRate, asset.Scale)
	if err != nil {
		return Transaction{}, err
	}
	journalID, err := s.postCaptureJournal(ctx, merchant, txn, waterfall, request)
	if err != nil {
		return Transaction{}, err
	}
	taxCalculationID, err := s.recognizeFeeTaxes(ctx, merchant, txn, waterfall, asset.Scale, request)
	if err != nil {
		return Transaction{}, err
	}
	err = s.runSerializableTx(ctx, func(ctx context.Context, conn bun.Tx) error {
		locked, err := lockTransaction(ctx, conn, txn.ID)
		if err != nil {
			return err
		}
		if _, err := eventByIdempotencyKey(ctx, conn, request.IdempotencyKey); err == nil {
			return errCaptureEventReplayed
		}
		if _, err := saveEvent(ctx, conn, Event{
			IdempotencyKey:   request.IdempotencyKey,
			TransactionID:    txn.ID,
			Type:             "CAPTURE",
			Amount:           request.Amount,
			JournalEntryID:   journalID,
			TaxCalculationID: taxCalculationID,
			OccurredAt:       occurredOrNow(request.OccurredAt),
		}); err != nil {
			return err
		}
		newCaptured := locked.CapturedAmount.Add(request.Amount)
		status := TransactionStatusPartiallyCaptured
		if newCaptured.Equal(locked.Amount) {
			status = TransactionStatusCaptured
		}
		return updateTransactionAmounts(ctx, conn, txn.ID, status, newCaptured, locked.RefundedAmount)
	})
	if err != nil {
		if errors.Is(err, errCaptureEventReplayed) || strings.Contains(err.Error(), "duplicate key") {
			return transactionByID(ctx, s.db, txn.ID)
		}
		return Transaction{}, err
	}
	s.events.Emit(ctx, "acquiring.transaction.captured", "acquiring_transaction", txn.ID, map[string]any{
		"merchant_id": txn.MerchantID, "amount": request.Amount.String(), "asset_code": txn.AssetCode,
		"journal_entry_id": journalID,
	})
	return transactionByID(ctx, s.db, txn.ID)
}

func (s *Service) postCaptureJournal(ctx context.Context, merchant Merchant, txn Transaction, waterfall FeeWaterfall, request CaptureRequest) (string, error) {
	occurredAt := occurredOrNow(request.OccurredAt)
	// Cross-currency presentments convert the merchant credit into the
	// settlement account's asset at the capture-time rate — the pass-through
	// model: merchants bear rate movement, the rate is recorded for audit.
	settlementAsset := txn.AssetCode
	settlementScale := int32(2)
	if account, err := s.ledger.GetAccount(ctx, merchant.SettlementAccountID); err == nil {
		settlementAsset = account.AssetCode
		if asset, assetErr := s.ledger.GetAsset(ctx, account.AssetCode); assetErr == nil {
			settlementScale = asset.Scale
		}
	}
	conversion, err := s.planConversion(ctx, txn.AssetCode, settlementAsset, settlementScale, waterfall.NetPayable, waterfall.ReserveAmount, occurredAt)
	if err != nil {
		return "", platformerrors.E("acquiring.capture.plan_conversion", err)
	}
	schemeNet := waterfall.Gross.Sub(waterfall.InterchangeCost).Sub(waterfall.SchemeCost)
	postings := []ledger.Posting{
		{AccountID: s.accounts.SchemeReceivableAccountID, AssetCode: txn.AssetCode, Direction: ledger.PostingDirectionDebit, Amount: schemeNet},
		{AccountID: s.accounts.RevenueAccountID, AssetCode: txn.AssetCode, Direction: ledger.PostingDirectionCredit, Amount: waterfall.AcquirerMarkup.Add(waterfall.GatewayFee)},
	}
	if conversion == nil {
		postings = append(postings, ledger.Posting{AccountID: merchant.SettlementAccountID, AssetCode: txn.AssetCode, Direction: ledger.PostingDirectionCredit, Amount: waterfall.NetPayable})
		if waterfall.ReserveAmount.IsPositive() && merchant.ReserveAccountID != "" {
			postings = append(postings, ledger.Posting{AccountID: merchant.ReserveAccountID, AssetCode: txn.AssetCode, Direction: ledger.PostingDirectionCredit, Amount: waterfall.ReserveAmount})
		}
	} else {
		postings = append(postings,
			ledger.Posting{AccountID: s.fx.positionFor(txn.AssetCode), AssetCode: txn.AssetCode, Direction: ledger.PostingDirectionCredit, Amount: conversion.positionTxnAmount},
			ledger.Posting{AccountID: s.fx.positionFor(conversion.settlementAsset), AssetCode: conversion.settlementAsset, Direction: ledger.PostingDirectionDebit, Amount: conversion.positionSettlement},
			ledger.Posting{AccountID: merchant.SettlementAccountID, AssetCode: conversion.settlementAsset, Direction: ledger.PostingDirectionCredit, Amount: conversion.netSettlement},
		)
		if conversion.reserveSettlement.IsPositive() && merchant.ReserveAccountID != "" {
			postings = append(postings, ledger.Posting{AccountID: merchant.ReserveAccountID, AssetCode: conversion.settlementAsset, Direction: ledger.PostingDirectionCredit, Amount: conversion.reserveSettlement})
		} else if waterfall.ReserveAmount.IsPositive() && merchant.ReserveAccountID != "" {
			// reserve converts to zero at scale: keep it in the position leg
			// rather than silently dropping merchant funds — the position
			// debit already equals the converted credits, so the unconverted
			// remainder stays as house position until reserve release.
		}
	}
	sequencePostings(postings)
	journal, err := s.ledger.PostJournal(ctx, ledger.JournalEntry{
		IdempotencyKey: "acq-capture:" + request.IdempotencyKey,
		Type:           "ACQUIRING_CAPTURE",
		ReferenceType:  "acquiring_transaction",
		ReferenceID:    txn.ID,
		Status:         ledger.JournalStatusPosted,
		OccurredAt:     occurredAt,
		Metadata:       captureMetadata(request, waterfall, conversion),
	}, postings)
	if err != nil {
		return "", platformerrors.E("acquiring.capture.post_journal", err)
	}
	return journal.ID, nil
}

// recognizeFeeTaxes evaluates acquiring fee tax rules against the acquirer
// revenue (markup plus gateway) and posts the statutory split as a revenue
// reclassification: revenue is recognized inclusive of collected taxes, then
// the collected portion is moved to the tax liability account. Withheld lines
// are persisted in the immutable calculation for audit but are not
// journal-mapped in the acquiring flow because acquirer fees are deducted at
// source rather than invoiced.
func (s *Service) recognizeFeeTaxes(ctx context.Context, merchant Merchant, txn Transaction, waterfall FeeWaterfall, scale int32, request CaptureRequest) (string, error) {
	revenue := waterfall.AcquirerMarkup.Add(waterfall.GatewayFee)
	if !revenue.IsPositive() || s.taxEngine == nil || s.taxStore == nil {
		return "", nil
	}
	input := tax.Context{
		MerchantID:       merchant.ID,
		ProviderCountry:  merchant.Country,
		AcquirerCountry:  merchant.Country,
		AcquirerResident: true,
		MerchantCountry:  merchant.Country,
		MerchantResident: true,
		FeeNature:        tax.FeeNatureGatewayFee,
		Amount:           revenue,
		AmountScale:      scale,
		Currency:         txn.AssetCode,
		OccurredAt:       occurredOrNow(request.OccurredAt),
		Metadata:         map[string]string{"capture_key": request.IdempotencyKey},
	}
	calculation, err := s.taxEngine.Calculate(ctx, input)
	if err != nil {
		return "", platformerrors.E("acquiring.capture.evaluate_taxes", err)
	}
	stored, err := s.taxStore.SaveCalculation(ctx, "acq-capture-tax:"+request.IdempotencyKey, input, calculation)
	if err != nil {
		return "", platformerrors.E("acquiring.capture.store_tax", err)
	}
	collected := tax.CollectedTotal(calculation)
	if !collected.IsPositive() {
		return stored.ID, nil
	}
	postings := []ledger.Posting{
		{AccountID: s.accounts.RevenueAccountID, AssetCode: txn.AssetCode, Direction: ledger.PostingDirectionDebit, Amount: collected},
		{AccountID: s.accounts.TaxLiabilityAccountID, AssetCode: txn.AssetCode, Direction: ledger.PostingDirectionCredit, Amount: collected},
	}
	sequencePostings(postings)
	if _, err := s.ledger.PostJournal(ctx, ledger.JournalEntry{
		IdempotencyKey: "acq-capture-tax:" + request.IdempotencyKey,
		Type:           "ACQUIRING_CAPTURE_TAX",
		ReferenceType:  "acquiring_transaction",
		ReferenceID:    txn.ID,
		Status:         ledger.JournalStatusPosted,
		OccurredAt:     occurredOrNow(request.OccurredAt),
		Metadata:       map[string]any{"tax_calculation_id": stored.ID},
	}, postings); err != nil {
		return "", platformerrors.E("acquiring.capture.tax_accrual", err)
	}
	return stored.ID, nil
}

// Reverse voids an uncaptured authorization. Once any amount has been
// captured, reversal is rejected and the capture must be refunded instead —
// money has already moved.
func (s *Service) Reverse(ctx context.Context, idempotencyKey, transactionID string) (Transaction, error) {
	if idempotencyKey == "" {
		return Transaction{}, fmt.Errorf("%w: idempotency key required", ErrInvalidRequest)
	}
	txn, err := transactionByID(ctx, s.db, transactionID)
	if err != nil {
		return Transaction{}, err
	}
	if txn.Status == TransactionStatusReversed {
		return txn, nil
	}
	if txn.Status != TransactionStatusAuthorized {
		return Transaction{}, fmt.Errorf("%w: transaction %s is %s", ErrInvalidReversal, txn.ID, txn.Status)
	}
	if err := updateTransactionStatus(ctx, s.db, txn.ID, TransactionStatusReversed); err != nil {
		return Transaction{}, err
	}
	return transactionByID(ctx, s.db, txn.ID)
}

// Refund returns captured funds: the merchant payable is debited and the
// scheme receivable is credited, shrinking both sides of the balance sheet as
// the refund flows back through the network.
func (s *Service) Refund(ctx context.Context, request RefundRequest) (Transaction, error) {
	if request.IdempotencyKey == "" || request.TransactionID == "" || !request.Amount.IsPositive() {
		return Transaction{}, fmt.Errorf("%w: key, transaction and positive amount required", ErrInvalidRequest)
	}
	if existing, err := eventByIdempotencyKey(ctx, s.db, request.IdempotencyKey); err == nil && existing.Type == "REFUND" {
		return transactionByID(ctx, s.db, existing.TransactionID)
	}
	txn, err := transactionByID(ctx, s.db, request.TransactionID)
	if err != nil {
		return Transaction{}, err
	}
	switch txn.Status {
	case TransactionStatusCaptured, TransactionStatusPartiallyCaptured, TransactionStatusPartiallyRefunded:
	default:
		return Transaction{}, fmt.Errorf("%w: transaction %s is %s", ErrInvalidRefund, txn.ID, txn.Status)
	}
	if txn.RefundedAmount.Add(request.Amount).GreaterThan(txn.CapturedAmount) {
		return Transaction{}, fmt.Errorf("%w: refund exceeds captured amount", ErrInvalidRefund)
	}
	merchant, err := s.merchants.GetMerchant(ctx, txn.MerchantID)
	if err != nil {
		return Transaction{}, err
	}
	refundPostings := []ledger.Posting{
		{AccountID: merchant.SettlementAccountID, AssetCode: txn.AssetCode, Direction: ledger.PostingDirectionDebit, Amount: request.Amount},
		{AccountID: s.accounts.SchemeReceivableAccountID, AssetCode: txn.AssetCode, Direction: ledger.PostingDirectionCredit, Amount: request.Amount},
	}
	sequencePostings(refundPostings)
	journal, err := s.ledger.PostJournal(ctx, ledger.JournalEntry{
		IdempotencyKey: "acq-refund:" + request.IdempotencyKey,
		Type:           "ACQUIRING_REFUND",
		ReferenceType:  "acquiring_transaction",
		ReferenceID:    txn.ID,
		Status:         ledger.JournalStatusPosted,
		OccurredAt:     occurredOrNow(request.OccurredAt),
	}, refundPostings)
	if err != nil {
		return Transaction{}, platformerrors.E("acquiring.refund.post_journal", err)
	}
	err = s.runSerializableTx(ctx, func(ctx context.Context, conn bun.Tx) error {
		locked, err := lockTransaction(ctx, conn, txn.ID)
		if err != nil {
			return err
		}
		if _, err := eventByIdempotencyKey(ctx, conn, request.IdempotencyKey); err == nil {
			return errRefundEventReplayed
		}
		if _, err := saveEvent(ctx, conn, Event{
			IdempotencyKey: request.IdempotencyKey,
			TransactionID:  txn.ID,
			Type:           "REFUND",
			Amount:         request.Amount,
			JournalEntryID: journal.ID,
			Reason:         request.Reason,
			OccurredAt:     occurredOrNow(request.OccurredAt),
		}); err != nil {
			return err
		}
		newRefunded := locked.RefundedAmount.Add(request.Amount)
		status := TransactionStatusPartiallyRefunded
		if newRefunded.Equal(locked.CapturedAmount) {
			status = TransactionStatusRefunded
		}
		return updateTransactionAmounts(ctx, conn, txn.ID, status, locked.CapturedAmount, newRefunded)
	})
	if err != nil {
		if errors.Is(err, errRefundEventReplayed) || strings.Contains(err.Error(), "duplicate key") {
			return transactionByID(ctx, s.db, txn.ID)
		}
		return Transaction{}, err
	}
	return transactionByID(ctx, s.db, txn.ID)
}

func (s *Service) Transaction(ctx context.Context, id string) (Transaction, error) {
	return transactionByID(ctx, s.db, id)
}

func (s *Service) runSerializableTx(ctx context.Context, fn func(ctx context.Context, conn bun.Tx) error) error {
	var err error
	for range 5 {
		err = s.db.RunInTx(ctx, &sql.TxOptions{Isolation: sql.LevelSerializable}, fn)
		if err == nil || !isSerializationFailure(err) {
			return err
		}
	}
	return err
}

func isSerializationFailure(err error) bool {
	if err == nil {
		return false
	}
	return strings.Contains(err.Error(), "SQLSTATE 40001") || strings.Contains(err.Error(), "SQLSTATE 40P01") ||
		strings.Contains(err.Error(), "40001") || strings.Contains(err.Error(), "40P01")
}

func sequencePostings(postings []ledger.Posting) {
	for index := range postings {
		postings[index].Sequence = int32(index + 1)
	}
}

// StaticAuthorizer is a sandbox Authorizer adapter that approves every
// request with a fixed approval code. It exists so the acquiring API can run
// end-to-end in development without a network connection; production wiring
// is the ISO 8583 switch adapter.
type StaticAuthorizer struct {
	ApprovalCode string
}

func (a StaticAuthorizer) Authorize(_ context.Context, _ AuthorizeRequest) (AuthorizationOutcome, error) {
	code := a.ApprovalCode
	if code == "" {
		code = "000000"
	}
	return AuthorizationOutcome{Approved: true, ResponseCode: "00", ApprovalCode: code}, nil
}

func occurredOrNow(value time.Time) time.Time {
	if value.IsZero() {
		return time.Now().UTC()
	}
	return value.UTC()
}
