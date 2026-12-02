package acquiring

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	"github.com/shopspring/decimal"
	"github.com/uptrace/bun"
)

type ClearingBatchStatus string

const (
	ClearingBatchIngested  ClearingBatchStatus = "INGESTED"
	ClearingBatchProcessed ClearingBatchStatus = "PROCESSED"
	ClearingBatchFailed    ClearingBatchStatus = "FAILED"
)

type ClearingRecordStatus string

const (
	ClearingMatched     ClearingRecordStatus = "MATCHED"
	ClearingVariance    ClearingRecordStatus = "VARIANCE"
	ClearingForcePosted ClearingRecordStatus = "FORCE_POSTED"
	ClearingDuplicate   ClearingRecordStatus = "DUPLICATE"
	ClearingUnmatched   ClearingRecordStatus = "UNMATCHED"
)

type ClearingBatch struct {
	ID             string              `json:"id"`
	IdempotencyKey string              `json:"idempotency_key"`
	Source         string              `json:"source"`
	Format         string              `json:"format"`
	RecordCount    int                 `json:"record_count"`
	FileHash       string              `json:"file_hash"`
	Status         ClearingBatchStatus `json:"status"`
	Error          string              `json:"error,omitempty"`
	IngestedAt     time.Time           `json:"ingested_at"`
	ProcessedAt    *time.Time          `json:"processed_at,omitempty"`
}

type ClearingRecord struct {
	ID             string               `json:"id"`
	BatchID        string               `json:"batch_id"`
	Sequence       int                  `json:"sequence"`
	TransactionID  string               `json:"transaction_id,omitempty"`
	MerchantCode   string               `json:"merchant_code"`
	STAN           string               `json:"stan,omitempty"`
	RRN            string               `json:"rrn,omitempty"`
	ApprovalCode   string               `json:"approval_code,omitempty"`
	Amount         decimal.Decimal      `json:"amount"`
	AssetCode      string               `json:"asset_code"`
	Status         ClearingRecordStatus `json:"status"`
	VarianceAmount decimal.Decimal      `json:"variance_amount"`
	Detail         string               `json:"detail,omitempty"`
	OccurredAt     time.Time            `json:"occurred_at"`
}

type IngestClearingRequest struct {
	IdempotencyKey string `json:"idempotency_key"`
	Source         string `json:"source"`
	Format         string `json:"format"`
	Data           []byte `json:"-"`
}

// IngestClearingFile parses a scheme/processor clearing file, persists the
// batch and records, then matches each presentment against acquiring
// transactions:
//
//   - MATCHED: the record consumes remaining captured volume on a transaction
//     sharing merchant, STAN and RRN. Money already moved at capture time, so
//     matching is confirmation only.
//   - VARIANCE: the presentment exceeds the remaining captured volume; the
//     excess is recorded for reconciliation rather than silently absorbed.
//   - FORCE_POSTED: no authorization exists, but the scheme will settle the
//     presentment, so the full capture waterfall is posted offline and a
//     CAPTURED transaction is created to represent it.
//   - DUPLICATE: the transaction's captured volume is already fully matched.
//   - UNMATCHED: the merchant code is unknown.
//
// Ingestion is idempotent: replaying the same key with identical file content
// returns the original batch; reusing the key with different content is
// rejected.
func (s *Service) IngestClearingFile(ctx context.Context, request IngestClearingRequest) (ClearingBatch, error) {
	if request.IdempotencyKey == "" || request.Source == "" || len(request.Data) == 0 {
		return ClearingBatch{}, fmt.Errorf("%w: key, source and file data are required", ErrInvalidRequest)
	}
	fileHash := sha256.Sum256(request.Data)
	fileHashHex := hex.EncodeToString(fileHash[:])
	if existing, err := clearingBatchByKey(ctx, s.db, request.IdempotencyKey); err == nil {
		if existing.FileHash != fileHashHex {
			return ClearingBatch{}, fmt.Errorf("%w: clearing batch key %s reused with different file content", ErrIdempotencyConflict, request.IdempotencyKey)
		}
		return existing, nil
	}
	parser, err := ParserFor(request.Format)
	if err != nil {
		return ClearingBatch{}, err
	}
	entries, err := parser.Parse(request.Data)
	if err != nil {
		return ClearingBatch{}, fmt.Errorf("%w: %v", ErrInvalidRequest, err)
	}
	batch, err := s.persistClearingBatch(ctx, request, fileHashHex, entries)
	if err != nil {
		if strings.Contains(err.Error(), "duplicate key") {
			if existing, lookupErr := clearingBatchByKey(ctx, s.db, request.IdempotencyKey); lookupErr == nil {
				if existing.FileHash == fileHashHex {
					return existing, nil
				}
				return ClearingBatch{}, fmt.Errorf("%w: clearing batch key %s reused with different file content", ErrIdempotencyConflict, request.IdempotencyKey)
			}
		}
		return ClearingBatch{}, err
	}
	processingErr := s.processClearingBatch(ctx, batch)
	processedAt := time.Now().UTC()
	status := ClearingBatchProcessed
	errorDetail := ""
	if processingErr != nil {
		status = ClearingBatchFailed
		errorDetail = processingErr.Error()
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE clearing_batches SET status = ?, error = ?, processed_at = ? WHERE id = ?::uuid`,
		string(status), nullableString(errorDetail), processedAt, batch.ID); err != nil {
		return ClearingBatch{}, fmt.Errorf("finalize clearing batch: %w", err)
	}
	batch.Status = status
	batch.Error = errorDetail
	batch.ProcessedAt = &processedAt
	return batch, nil
}

func (s *Service) persistClearingBatch(ctx context.Context, request IngestClearingRequest, fileHash string, entries []ClearingEntry) (ClearingBatch, error) {
	var batch ClearingBatch
	err := s.runSerializableTx(ctx, func(ctx context.Context, conn bun.Tx) error {
		row := conn.QueryRowContext(ctx, `
			INSERT INTO clearing_batches (idempotency_key, source, format, record_count, file_hash, status)
			VALUES (?, ?, ?, ?, ?, 'INGESTED')
			RETURNING id::text, ingested_at`,
			request.IdempotencyKey, request.Source, strings.ToLower(request.Format), len(entries), fileHash)
		var ingestedAt time.Time
		if err := row.Scan(&batch.ID, &ingestedAt); err != nil {
			return err
		}
		for index, entry := range entries {
			if _, err := conn.ExecContext(ctx, `
				INSERT INTO acquiring_clearing_records (batch_id, sequence, merchant_code, stan, rrn, approval_code, amount, asset_code, status, occurred_at)
				VALUES (?::uuid, ?, ?, ?, ?, ?, ?, ?, 'UNMATCHED', ?)`,
				batch.ID, index+1, entry.MerchantCode, nullableString(entry.STAN), nullableString(entry.RRN), nullableString(entry.ApprovalCode),
				entry.Amount, entry.Currency, entry.OccurredAt.UTC()); err != nil {
				return fmt.Errorf("persist clearing record %d: %w", index+1, err)
			}
		}
		return nil
	})
	if err != nil {
		return ClearingBatch{}, fmt.Errorf("persist clearing batch: %w", err)
	}
	batch.IdempotencyKey = request.IdempotencyKey
	batch.Source = request.Source
	batch.Format = strings.ToLower(request.Format)
	batch.RecordCount = len(entries)
	batch.FileHash = fileHash
	batch.Status = ClearingBatchIngested
	return batch, nil
}

func (s *Service) processClearingBatch(ctx context.Context, batch ClearingBatch) error {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id::text, sequence, merchant_code, COALESCE(stan, ''), COALESCE(rrn, ''), COALESCE(approval_code, ''), amount, asset_code, occurred_at
		FROM acquiring_clearing_records WHERE batch_id = ?::uuid ORDER BY sequence`, batch.ID)
	if err != nil {
		return fmt.Errorf("load clearing records: %w", err)
	}
	defer rows.Close()
	type pendingRecord struct {
		id           string
		sequence     int
		merchantCode string
		stan         string
		rrn          string
		approvalCode string
		amount       decimal.Decimal
		assetCode    string
		occurredAt   time.Time
	}
	var records []pendingRecord
	for rows.Next() {
		var record pendingRecord
		if err := rows.Scan(&record.id, &record.sequence, &record.merchantCode, &record.stan, &record.rrn, &record.approvalCode, &record.amount, &record.assetCode, &record.occurredAt); err != nil {
			return fmt.Errorf("scan clearing record: %w", err)
		}
		records = append(records, record)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, record := range records {
		if err := s.processClearingRecord(ctx, batch, record.id, record.sequence, record.merchantCode, record.stan, record.rrn, record.approvalCode, record.amount, record.assetCode, record.occurredAt); err != nil {
			return fmt.Errorf("record %d: %w", record.sequence, err)
		}
	}
	return nil
}

func (s *Service) processClearingRecord(ctx context.Context, batch ClearingBatch, recordID string, sequence int, merchantCode, stan, rrn, approvalCode string, amount decimal.Decimal, assetCode string, occurredAt time.Time) error {
	merchant, err := s.merchantByCode(ctx, merchantCode)
	if err != nil {
		return s.finalizeClearingRecord(ctx, recordID, ClearingUnmatched, "", decimal.Zero, "unknown merchant code")
	}
	txn, err := s.transactionByNetworkReference(ctx, merchant.ID, stan, rrn)
	if err != nil {
		// No authorization exists: force-post the offline presentment.
		transactionID, detail, forceErr := s.forcePostClearing(ctx, batch, sequence, merchant, stan, rrn, approvalCode, amount, assetCode, occurredAt)
		if forceErr != nil {
			return forceErr
		}
		return s.finalizeClearingRecord(ctx, recordID, ClearingForcePosted, transactionID, decimal.Zero, detail)
	}
	matched, err := s.matchedClearingTotal(ctx, txn.ID)
	if err != nil {
		return err
	}
	remaining := txn.CapturedAmount.Sub(matched)
	if !remaining.IsPositive() {
		return s.finalizeClearingRecord(ctx, recordID, ClearingDuplicate, txn.ID, decimal.Zero, "captured volume already fully cleared")
	}
	if amount.GreaterThan(remaining) {
		variance := amount.Sub(remaining)
		return s.finalizeClearingRecord(ctx, recordID, ClearingVariance, txn.ID, variance, "presentment exceeds remaining captured volume")
	}
	return s.finalizeClearingRecord(ctx, recordID, ClearingMatched, txn.ID, decimal.Zero, "")
}

// forcePostClearing creates a CAPTURED transaction representing an offline
// presentment and posts the full capture waterfall. The scheme will settle
// the funds regardless of whether an authorization exists, so the money
// movement is real even though acceptance validation never ran.
func (s *Service) forcePostClearing(ctx context.Context, batch ClearingBatch, sequence int, merchant Merchant, stan, rrn, approvalCode string, amount decimal.Decimal, assetCode string, occurredAt time.Time) (string, string, error) {
	key := fmt.Sprintf("clearing-force:%s:%d", batch.ID, sequence)
	requestHash := hashAuthorizationRequest(AuthorizeRequest{
		IdempotencyKey: key, MerchantID: merchant.ID, Amount: amount, Currency: assetCode,
		CardTokenRef: "offline-presentment", OccurredAt: occurredAt,
	})
	txn, err := saveTransaction(ctx, s.db, Transaction{
		IdempotencyKey: key,
		MerchantID:     merchant.ID,
		Amount:         amount,
		AssetCode:      assetCode,
		Status:         TransactionStatusCaptured,
		ApprovalCode:   approvalCode,
		ResponseCode:   "00",
		STAN:           stan,
		RRN:            rrn,
		CardTokenRef:   "offline-presentment",
		RequestHash:    requestHash,
		OccurredAt:     occurredAt,
	})
	if err != nil {
		if strings.Contains(err.Error(), "duplicate key") {
			existing, lookupErr := transactionByIdempotencyKey(ctx, s.db, key)
			if lookupErr != nil {
				return "", "", fmt.Errorf("force-post replay lookup: %w", lookupErr)
			}
			return existing.ID, "replayed force post", nil
		}
		return "", "", fmt.Errorf("persist force-posted transaction: %w", err)
	}
	schedule, err := s.merchants.ActiveFeeSchedule(ctx, merchant.ID, occurredAt)
	if err != nil {
		return "", "", err
	}
	asset, err := s.ledger.GetAsset(ctx, assetCode)
	if err != nil {
		return "", "", err
	}
	waterfall, err := CalculateWaterfall(amount, schedule, merchant.ReserveRate, asset.Scale)
	if err != nil {
		return "", "", err
	}
	txn.CapturedAmount = amount
	if _, err := s.db.ExecContext(ctx, `UPDATE acquiring_transactions SET captured_amount = amount WHERE id = ?::uuid`, txn.ID); err != nil {
		return "", "", fmt.Errorf("mark force-posted transaction captured: %w", err)
	}
	captureRequest := CaptureRequest{IdempotencyKey: key, TransactionID: txn.ID, Amount: amount, OccurredAt: occurredAt}
	if _, err := s.postCaptureJournal(ctx, merchant, txn, waterfall, captureRequest); err != nil {
		return "", "", err
	}
	if _, err := s.recognizeFeeTaxes(ctx, merchant, txn, waterfall, asset.Scale, captureRequest); err != nil {
		return "", "", err
	}
	return txn.ID, "offline presentment without authorization", nil
}

func (s *Service) finalizeClearingRecord(ctx context.Context, recordID string, status ClearingRecordStatus, transactionID string, variance decimal.Decimal, detail string) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE acquiring_clearing_records SET status = ?, transaction_id = ?::uuid, variance_amount = ?, detail = ?
		WHERE id = ?::uuid`, string(status), nullableUUID(transactionID), variance, nullableString(detail), recordID)
	if err != nil {
		return fmt.Errorf("finalize clearing record %s: %w", recordID, err)
	}
	return nil
}

func (s *Service) merchantByCode(ctx context.Context, code string) (Merchant, error) {
	var merchant Merchant
	var status string
	err := s.db.QueryRowContext(ctx, `
		SELECT id::text, party_id::text, code, mcc, country, settlement_account_id::text, COALESCE(reserve_account_id::text, ''), reserve_rate, status, created_at, updated_at
		FROM merchants WHERE code = ?`, code).Scan(
		&merchant.ID, &merchant.PartyID, &merchant.Code, &merchant.MCC, &merchant.Country,
		&merchant.SettlementAccountID, &merchant.ReserveAccountID, &merchant.ReserveRate, &status, &merchant.CreatedAt, &merchant.UpdatedAt)
	if err == sql.ErrNoRows {
		return Merchant{}, fmt.Errorf("%w: code %s", ErrMerchantNotFound, code)
	}
	if err != nil {
		return Merchant{}, err
	}
	merchant.Status = MerchantStatus(status)
	return merchant, nil
}

func (s *Service) transactionByNetworkReference(ctx context.Context, merchantID, stan, rrn string) (Transaction, error) {
	txn, err := scanTransaction(s.db.QueryRowContext(ctx, `
		SELECT `+transactionColumns+` FROM acquiring_transactions
		WHERE merchant_id = ?::uuid AND COALESCE(stan, '') = ? AND COALESCE(rrn, '') = ?
		ORDER BY occurred_at DESC LIMIT 1`, merchantID, stan, rrn))
	if err == sql.ErrNoRows {
		return Transaction{}, fmt.Errorf("%w: network reference", ErrTransactionNotFound)
	}
	return txn, err
}

// matchedClearingTotal sums prior MATCHED/VARIANCE record consumption for the
// transaction across all batches, so retransmitted or duplicated presentments
// do not consume volume twice.
func (s *Service) matchedClearingTotal(ctx context.Context, transactionID string) (decimal.Decimal, error) {
	var total decimal.Decimal
	err := s.db.QueryRowContext(ctx, `
		SELECT COALESCE(SUM(amount - variance_amount), 0) FROM acquiring_clearing_records
		WHERE transaction_id = ?::uuid AND status IN ('MATCHED', 'VARIANCE')`, transactionID).Scan(&total)
	if err != nil {
		return decimal.Zero, fmt.Errorf("sum matched clearing volume: %w", err)
	}
	return total, nil
}

func clearingBatchByKey(ctx context.Context, conn bun.IConn, key string) (ClearingBatch, error) {
	var batch ClearingBatch
	var status string
	var errorDetail, processedAt sql.NullString
	err := conn.QueryRowContext(ctx, `
		SELECT id::text, idempotency_key, source, format, record_count, file_hash, status, COALESCE(error, ''), ingested_at
		FROM clearing_batches WHERE idempotency_key = ?`, key).Scan(
		&batch.ID, &batch.IdempotencyKey, &batch.Source, &batch.Format, &batch.RecordCount, &batch.FileHash, &status, &errorDetail.String, &batch.IngestedAt)
	if err == sql.ErrNoRows {
		return ClearingBatch{}, fmt.Errorf("%w: batch %s", ErrTransactionNotFound, key)
	}
	if err != nil {
		return ClearingBatch{}, err
	}
	batch.Status = ClearingBatchStatus(status)
	_ = processedAt
	return batch, nil
}

// ClearingRecords returns the processed records of a batch for inspection.
func (s *Service) ClearingRecords(ctx context.Context, batchID string) ([]ClearingRecord, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id::text, batch_id::text, sequence, COALESCE(transaction_id::text, ''), merchant_code, COALESCE(stan, ''), COALESCE(rrn, ''), amount, asset_code, status, variance_amount, COALESCE(detail, ''), occurred_at
		FROM acquiring_clearing_records WHERE batch_id = ?::uuid ORDER BY sequence`, batchID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var records []ClearingRecord
	for rows.Next() {
		var record ClearingRecord
		var status string
		if err := rows.Scan(&record.ID, &record.BatchID, &record.Sequence, &record.TransactionID, &record.MerchantCode, &record.STAN, &record.RRN, &record.Amount, &record.AssetCode, &status, &record.VarianceAmount, &record.Detail, &record.OccurredAt); err != nil {
			return nil, err
		}
		record.Status = ClearingRecordStatus(status)
		records = append(records, record)
	}
	return records, rows.Err()
}
