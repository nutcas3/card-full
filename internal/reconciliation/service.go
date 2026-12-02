package reconciliation

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/shopspring/decimal"
	"github.com/uptrace/bun"

	"full_card/internal/ledger"
)

type Service struct {
	db                *bun.DB
	ledger            ledger.Service
	suspenseAccountID string
}

func NewService(db *bun.DB, suspenseAccountID string) *Service {
	return &Service{db: db, suspenseAccountID: suspenseAccountID}
}

// IngestEvidence stores external settlement evidence. Duplicate source +
// reference combinations are rejected at the database level; replaying the
// same idempotency key returns the original record.
func (s *Service) IngestEvidence(ctx context.Context, evidence Evidence) (Evidence, error) {
	if evidence.IdempotencyKey == "" || evidence.Source == "" || evidence.Reference == "" || !evidence.Amount.IsPositive() || evidence.AssetCode == "" {
		return Evidence{}, fmt.Errorf("%w: key, source, reference, positive amount and asset are required", ErrInvalidRequest)
	}
	err := s.db.QueryRowContext(ctx, `
		INSERT INTO settlement_evidence (idempotency_key, source, reference, amount, asset_code, counterparty, occurred_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		RETURNING id::text, created_at`,
		evidence.IdempotencyKey, evidence.Source, evidence.Reference, evidence.Amount, evidence.AssetCode,
		nullableString(evidence.Counterparty), evidence.OccurredAt.UTC()).Scan(&evidence.ID, new(time.Time))
	if err != nil {
		if strings.Contains(err.Error(), "duplicate key") {
			if existing, lookupErr := s.evidenceByKey(ctx, evidence.IdempotencyKey); lookupErr == nil {
				return existing, nil
			}
			return Evidence{}, fmt.Errorf("%w: evidence key %s or reference %s/%s already recorded", ErrIdempotencyConflict, evidence.IdempotencyKey, evidence.Source, evidence.Reference)
		}
		return Evidence{}, fmt.Errorf("ingest evidence: %w", err)
	}
	return evidence, nil
}

func (s *Service) evidenceByKey(ctx context.Context, key string) (Evidence, error) {
	var evidence Evidence
	err := s.db.QueryRowContext(ctx, `
		SELECT id::text, idempotency_key, source, reference, amount, asset_code, COALESCE(counterparty, ''), occurred_at
		FROM settlement_evidence WHERE idempotency_key = ?`, key).Scan(
		&evidence.ID, &evidence.IdempotencyKey, &evidence.Source, &evidence.Reference, &evidence.Amount, &evidence.AssetCode, &evidence.Counterparty, &evidence.OccurredAt)
	if err == sql.ErrNoRows {
		return Evidence{}, fmt.Errorf("%w: evidence %s", ErrNotFound, key)
	}
	return evidence, err
}

// RunAcquiring executes a three-way reconciliation over a period:
//
//  1. internal ledger state — captured acquiring transactions,
//  2. network clearing — ingested clearing records,
//  3. settlement evidence — external evidence records.
//
// Breaks are classified rather than silently corrected: amount mismatches,
// missing ledger entries, missing clearing records, duplicate settlements,
// orphan payouts, and unconfirmed transfers. Source counts and hashes are
// stored on the run for audit.
func (s *Service) RunAcquiring(ctx context.Context, idempotencyKey string, periodStart, periodEnd time.Time) (Run, error) {
	if idempotencyKey == "" || periodEnd.Before(periodStart) {
		return Run{}, fmt.Errorf("%w: key and a valid period are required", ErrInvalidRequest)
	}
	if existing, err := s.runByKey(ctx, idempotencyKey); err == nil {
		return existing, nil
	}
	run, err := s.insertRun(ctx, idempotencyKey, "ACQUIRING", periodStart, periodEnd)
	if err != nil {
		if strings.Contains(err.Error(), "duplicate key") {
			return s.runByKey(ctx, idempotencyKey)
		}
		return Run{}, err
	}
	breaks, internalCount, externalCount, internalHash, externalHash, runErr := s.matchAcquiring(ctx, periodStart, periodEnd)
	completedAt := time.Now().UTC()
	status := RunCompleted
	errorDetail := ""
	if runErr == nil {
		for _, brk := range breaks {
			if _, err := s.db.ExecContext(ctx, `
				INSERT INTO reconciliation_breaks (run_id, classification, internal_reference, external_reference, amount, asset_code, detail)
				VALUES (?::uuid, ?, ?, ?, ?, ?, ?)`,
				run.ID, brk.Classification, nullableString(brk.InternalReference), nullableString(brk.ExternalReference),
				nullableDecimal(brk.Amount), nullableString(brk.AssetCode), nullableString(brk.Detail)); err != nil {
				runErr = fmt.Errorf("persist break: %w", err)
				break
			}
		}
	}
	if runErr != nil {
		status = RunFailed
		errorDetail = runErr.Error()
	}
	if _, err := s.db.ExecContext(ctx, `
		UPDATE reconciliation_runs SET status = ?, internal_count = ?, external_count = ?, internal_hash = ?, external_hash = ?, error = ?, completed_at = ?
		WHERE id = ?::uuid`, string(status), internalCount, externalCount, internalHash, externalHash, nullableString(errorDetail), completedAt, run.ID); err != nil {
		return Run{}, fmt.Errorf("finalize run: %w", err)
	}
	run.Status = status
	run.InternalCount = internalCount
	run.ExternalCount = externalCount
	run.Error = errorDetail
	run.CompletedAt = &completedAt
	return run, nil
}

type pendingBreak struct {
	Classification    string
	InternalReference string
	ExternalReference string
	Amount            decimal.Decimal
	AssetCode         string
	Detail            string
}

func (s *Service) matchAcquiring(ctx context.Context, periodStart, periodEnd time.Time) ([]pendingBreak, int, int, string, string, error) {
	// internal: captured transactions in period
	internalRows, err := s.db.QueryContext(ctx, `
		SELECT id::text, amount, captured_amount, asset_code, COALESCE(stan, ''), COALESCE(rrn, '')
		FROM acquiring_transactions
		WHERE occurred_at >= ? AND occurred_at < ? AND captured_amount > 0 AND status != 'REVERSED'
		ORDER BY id`, periodStart.UTC(), periodEnd.UTC())
	if err != nil {
		return nil, 0, 0, "", "", fmt.Errorf("load internal transactions: %w", err)
	}
	type internalRecord struct {
		id       string
		amount   decimal.Decimal
		captured decimal.Decimal
		asset    string
		stan     string
		rrn      string
	}
	var internals []internalRecord
	var hashParts []string
	for internalRows.Next() {
		var record internalRecord
		if err := internalRows.Scan(&record.id, &record.amount, &record.captured, &record.asset, &record.stan, &record.rrn); err != nil {
			internalRows.Close()
			return nil, 0, 0, "", "", err
		}
		internals = append(internals, record)
		hashParts = append(hashParts, record.id+record.captured.String())
	}
	internalRows.Close()

	// external: clearing records in period with their match status
	externalRows, err := s.db.QueryContext(ctx, `
		SELECT id::text, COALESCE(transaction_id::text, ''), status, amount, variance_amount, asset_code, merchant_code
		FROM acquiring_clearing_records
		WHERE occurred_at >= ? AND occurred_at < ?
		ORDER BY id`, periodStart.UTC(), periodEnd.UTC())
	if err != nil {
		return nil, 0, 0, "", "", fmt.Errorf("load clearing records: %w", err)
	}
	type clearingRecord struct {
		id            string
		transactionID string
		status        string
		amount        decimal.Decimal
		variance      decimal.Decimal
		asset         string
		merchantCode  string
	}
	var externals []clearingRecord
	var externalHashParts []string
	matchedTransactions := map[string]bool{}
	for externalRows.Next() {
		var record clearingRecord
		if err := externalRows.Scan(&record.id, &record.transactionID, &record.status, &record.amount, &record.variance, &record.asset, &record.merchantCode); err != nil {
			externalRows.Close()
			return nil, 0, 0, "", "", err
		}
		externals = append(externals, record)
		externalHashParts = append(externalHashParts, record.id+record.amount.String())
		if record.transactionID != "" && (record.status == "MATCHED" || record.status == "VARIANCE") {
			matchedTransactions[record.transactionID] = true
		}
	}
	externalRows.Close()

	var breaks []pendingBreak
	for _, record := range externals {
		switch record.status {
		case "VARIANCE":
			breaks = append(breaks, pendingBreak{
				Classification:    BreakAmountMismatch,
				InternalReference: record.transactionID,
				ExternalReference: record.id,
				Amount:            record.variance,
				AssetCode:         record.asset,
				Detail:            "clearing presentment exceeded captured volume",
			})
		case "DUPLICATE":
			breaks = append(breaks, pendingBreak{
				Classification:    BreakDuplicateSettlement,
				InternalReference: record.transactionID,
				ExternalReference: record.id,
				Amount:            record.amount,
				AssetCode:         record.asset,
				Detail:            "presentment duplicates already-cleared volume",
			})
		case "UNMATCHED":
			breaks = append(breaks, pendingBreak{
				Classification:    BreakMissingLedgerEntry,
				ExternalReference: record.id,
				Amount:            record.amount,
				AssetCode:         record.asset,
				Detail:            "clearing record for unknown merchant " + record.merchantCode,
			})
		}
	}
	for _, record := range internals {
		if !matchedTransactions[record.id] {
			breaks = append(breaks, pendingBreak{
				Classification:    BreakMissingClearing,
				InternalReference: record.id,
				Amount:            record.captured,
				AssetCode:         record.asset,
				Detail:            "captured volume with no clearing presentment in period",
			})
		}
	}

	// evidence matching: payouts settled internally but lacking external
	// evidence, and evidence without any matching payout.
	evidenceRows, err := s.db.QueryContext(ctx, `
		SELECT reference, amount, asset_code FROM settlement_evidence
		WHERE occurred_at >= ? AND occurred_at < ? ORDER BY reference`, periodStart.UTC(), periodEnd.UTC())
	if err != nil {
		return nil, 0, 0, "", "", fmt.Errorf("load settlement evidence: %w", err)
	}
	type evidenceRecord struct {
		reference string
		amount    decimal.Decimal
		asset     string
	}
	var evidences []evidenceRecord
	for evidenceRows.Next() {
		var record evidenceRecord
		if err := evidenceRows.Scan(&record.reference, &record.amount, &record.asset); err != nil {
			evidenceRows.Close()
			return nil, 0, 0, "", "", err
		}
		evidences = append(evidences, record)
	}
	evidenceRows.Close()

	for _, evidence := range evidences {
		var payoutID string
		err := s.db.QueryRowContext(ctx, `SELECT id::text FROM payouts WHERE provider_reference = ?`, evidence.reference).Scan(&payoutID)
		if err == sql.ErrNoRows {
			breaks = append(breaks, pendingBreak{
				Classification:    BreakOrphanPayout,
				ExternalReference: evidence.reference,
				Amount:            evidence.amount,
				AssetCode:         evidence.asset,
				Detail:            "settlement evidence with no matching payout",
			})
		} else if err != nil {
			return nil, 0, 0, "", "", err
		}
	}

	payoutRows, err := s.db.QueryContext(ctx, `
		SELECT id::text, provider_reference, amount, asset_code FROM payouts
		WHERE status IN ('SETTLED', 'CLOSED') AND created_at >= ? AND created_at < ?`, periodStart.UTC(), periodEnd.UTC())
	if err != nil {
		return nil, 0, 0, "", "", fmt.Errorf("load settled payouts: %w", err)
	}
	for payoutRows.Next() {
		var id, reference, asset string
		var amount decimal.Decimal
		if err := payoutRows.Scan(&id, &reference, &amount, &asset); err != nil {
			payoutRows.Close()
			return nil, 0, 0, "", "", err
		}
		var evidenceRef string
		err := s.db.QueryRowContext(ctx, `SELECT reference FROM settlement_evidence WHERE reference = ?`, reference).Scan(&evidenceRef)
		if err == sql.ErrNoRows {
			breaks = append(breaks, pendingBreak{
				Classification:    BreakUnconfirmedTransfer,
				InternalReference: id,
				Amount:            amount,
				AssetCode:         asset,
				Detail:            "payout settled internally without external settlement evidence",
			})
		} else if err != nil {
			payoutRows.Close()
			return nil, 0, 0, "", "", err
		}
	}
	payoutRows.Close()

	sort.Strings(hashParts)
	sort.Strings(externalHashParts)
	return breaks, len(internals), len(externals), strings.Join(hashParts, ","), strings.Join(externalHashParts, ","), nil
}

// ResolveBreak closes a break with a resolution note. Corrective ledger
// movements are case-specific — a missing clearing record, a duplicate
// settlement, and an amount mismatch each need different postings — so the
// operator posts the correction through the ledger API and references the
// journal here, keeping the break as the audit link between the discrepancy
// and its correction.
func (s *Service) ResolveBreak(ctx context.Context, breakID, resolution, correctionJournalID string) (Break, error) {
	brk, err := s.GetBreak(ctx, breakID)
	if err != nil {
		return Break{}, err
	}
	if brk.Status == "RESOLVED" {
		return brk, nil
	}
	if resolution == "" {
		return Break{}, fmt.Errorf("%w: resolution note is required", ErrInvalidRequest)
	}
	if _, err := s.db.ExecContext(ctx, `
		UPDATE reconciliation_breaks SET status = 'RESOLVED', resolution = ?, suspense_journal_entry_id = ?::uuid, resolved_at = NOW()
		WHERE id = ?::uuid`, resolution, nullableUUID(correctionJournalID), breakID); err != nil {
		return Break{}, err
	}
	return s.GetBreak(ctx, breakID)
}

func (s *Service) GetBreak(ctx context.Context, breakID string) (Break, error) {
	brk, err := scanBreak(s.db.QueryRowContext(ctx, `SELECT `+breakColumns+` FROM reconciliation_breaks WHERE id = ?::uuid`, breakID))
	if err == sql.ErrNoRows {
		return Break{}, fmt.Errorf("%w: break %s", ErrNotFound, breakID)
	}
	return brk, err
}

func (s *Service) BreaksForRun(ctx context.Context, runID string) ([]Break, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+breakColumns+` FROM reconciliation_breaks WHERE run_id = ?::uuid ORDER BY created_at`, runID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var breaks []Break
	for rows.Next() {
		brk, err := scanBreakRows(rows)
		if err != nil {
			return nil, err
		}
		breaks = append(breaks, brk)
	}
	return breaks, rows.Err()
}

func (s *Service) RunByID(ctx context.Context, runID string) (Run, error) {
	var run Run
	var status string
	err := s.db.QueryRowContext(ctx, `
		SELECT id::text, idempotency_key, scope, period_start, period_end, status, internal_count, external_count, internal_hash, external_hash, COALESCE(error, ''), created_at, completed_at
		FROM reconciliation_runs WHERE id = ?::uuid`, runID).Scan(
		&run.ID, &run.IdempotencyKey, &run.Scope, &run.PeriodStart, &run.PeriodEnd, &status,
		&run.InternalCount, &run.ExternalCount, &run.InternalHash, &run.ExternalHash, &run.Error, &run.CreatedAt, &run.CompletedAt)
	if err == sql.ErrNoRows {
		return Run{}, fmt.Errorf("%w: run %s", ErrNotFound, runID)
	}
	if err != nil {
		return Run{}, err
	}
	run.Status = RunStatus(status)
	return run, nil
}

func (s *Service) runByKey(ctx context.Context, key string) (Run, error) {
	var run Run
	var status string
	err := s.db.QueryRowContext(ctx, `
		SELECT id::text, idempotency_key, scope, period_start, period_end, status, internal_count, external_count, internal_hash, external_hash, COALESCE(error, ''), created_at, completed_at
		FROM reconciliation_runs WHERE idempotency_key = ?`, key).Scan(
		&run.ID, &run.IdempotencyKey, &run.Scope, &run.PeriodStart, &run.PeriodEnd, &status,
		&run.InternalCount, &run.ExternalCount, &run.InternalHash, &run.ExternalHash, &run.Error, &run.CreatedAt, &run.CompletedAt)
	if err == sql.ErrNoRows {
		return Run{}, fmt.Errorf("%w: run key %s", ErrNotFound, key)
	}
	if err != nil {
		return Run{}, err
	}
	run.Status = RunStatus(status)
	return run, nil
}

func (s *Service) insertRun(ctx context.Context, key, scope string, start, end time.Time) (Run, error) {
	var run Run
	err := s.db.QueryRowContext(ctx, `
		INSERT INTO reconciliation_runs (idempotency_key, scope, period_start, period_end, status)
		VALUES (?, ?, ?, ?, 'RUNNING')
		RETURNING id::text, created_at`, key, scope, start.UTC(), end.UTC()).Scan(&run.ID, &run.CreatedAt)
	if err != nil {
		return Run{}, err
	}
	run.IdempotencyKey = key
	run.Scope = scope
	run.PeriodStart = start.UTC()
	run.PeriodEnd = end.UTC()
	run.Status = RunRunning
	return run, nil
}

const breakColumns = `id::text, run_id::text, classification, COALESCE(internal_reference, ''), COALESCE(external_reference, ''), COALESCE(amount, 0), COALESCE(asset_code, ''), COALESCE(detail, ''), status, COALESCE(resolution, ''), COALESCE(suspense_journal_entry_id::text, ''), created_at, resolved_at`

func scanBreak(row interface{ Scan(...any) error }) (Break, error) {
	var brk Break
	if err := row.Scan(
		&brk.ID, &brk.RunID, &brk.Classification, &brk.InternalReference, &brk.ExternalReference,
		&brk.Amount, &brk.AssetCode, &brk.Detail, &brk.Status, &brk.Resolution, &brk.SuspenseJournalEntryID,
		&brk.CreatedAt, &brk.ResolvedAt,
	); err != nil {
		return Break{}, err
	}
	return brk, nil
}

type rowScanner interface{ Scan(...any) error }

func scanBreakRows(rows *sql.Rows) (Break, error) {
	return scanBreak(rows)
}

func nullableString(value string) any {
	if value == "" {
		return nil
	}
	return value
}

func nullableUUID(value string) any {
	if value == "" {
		return nil
	}
	return value
}

func nullableDecimal(value decimal.Decimal) any {
	if value.IsZero() {
		return nil
	}
	return value
}
