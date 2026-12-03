package reconciliation

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/shopspring/decimal"
)

// RunTreasury executes the treasury scope of reconciliation: stablecoin
// transfers are matched against external settlement evidence so that
// on-chain movement never silently diverges from the ledger. Break
// classification mirrors the acquiring scope:
//
//   - UNCONFIRMED_TRANSFER: outbound transfers awaiting finality past the
//     period end, or confirmed transfers with no external evidence.
//   - ORPHAN_PAYOUT: evidence referencing a chain hash or provider reference
//     no treasury transfer knows about.
func (s *Service) RunTreasury(ctx context.Context, idempotencyKey string, periodStart, periodEnd time.Time) (Run, error) {
	if idempotencyKey == "" || periodEnd.Before(periodStart) {
		return Run{}, fmt.Errorf("%w: key and a valid period are required", ErrInvalidRequest)
	}
	if existing, err := s.runByKey(ctx, idempotencyKey); err == nil {
		return existing, nil
	}
	run, err := s.insertRun(ctx, idempotencyKey, "TREASURY", periodStart, periodEnd)
	if err != nil {
		if strings.Contains(err.Error(), "duplicate key") {
			return s.runByKey(ctx, idempotencyKey)
		}
		return Run{}, err
	}
	breaks, internalCount, externalCount, internalHash, externalHash, runErr := s.matchTreasury(ctx, periodStart, periodEnd)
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

func (s *Service) matchTreasury(ctx context.Context, periodStart, periodEnd time.Time) ([]pendingBreak, int, int, string, string, error) {
	transferRows, err := s.db.QueryContext(ctx, `
		SELECT id::text, status, amount, asset_code, COALESCE(provider_reference, ''), COALESCE(chain_transaction_hash, '')
		FROM treasury_transfers
		WHERE direction = 'OUTBOUND' AND created_at >= ? AND created_at < ? AND status NOT IN ('FAILED', 'CANCELLED', 'RETURNED')
		ORDER BY id`, periodStart.UTC(), periodEnd.UTC())
	if err != nil {
		return nil, 0, 0, "", "", fmt.Errorf("load treasury transfers: %w", err)
	}
	type transfer struct {
		id          string
		status      string
		amount      decimal.Decimal
		asset       string
		providerRef string
		chainTxHash string
	}
	var transfers []transfer
	var hashParts []string
	for transferRows.Next() {
		var record transfer
		if err := transferRows.Scan(&record.id, &record.status, &record.amount, &record.asset, &record.providerRef, &record.chainTxHash); err != nil {
			transferRows.Close()
			return nil, 0, 0, "", "", err
		}
		transfers = append(transfers, record)
		hashParts = append(hashParts, record.id+record.amount.String())
	}
	transferRows.Close()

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
	evidenceByRef := map[string]evidenceRecord{}
	var externalHashParts []string
	for evidenceRows.Next() {
		var record evidenceRecord
		if err := evidenceRows.Scan(&record.reference, &record.amount, &record.asset); err != nil {
			evidenceRows.Close()
			return nil, 0, 0, "", "", err
		}
		evidenceByRef[record.reference] = record
		externalHashParts = append(externalHashParts, record.reference+record.amount.String())
	}
	evidenceRows.Close()

	var breaks []pendingBreak
	matchedEvidence := map[string]bool{}
	for _, record := range transfers {
		// evidence may key on either the provider reference or the chain hash
		evidenceRef := ""
		for _, candidate := range []string{record.chainTxHash, record.providerRef} {
			if candidate == "" {
				continue
			}
			if _, ok := evidenceByRef[candidate]; ok {
				evidenceRef = candidate
				break
			}
		}
		if evidenceRef != "" {
			matchedEvidence[evidenceRef] = true
			continue
		}
		detail := "treasury transfer confirmed internally without external settlement evidence"
		if record.status == "SUBMITTED" || record.status == "CONFIRMING" || record.status == "PENDING_PROVIDER" || record.status == "QUOTED" {
			detail = "treasury transfer awaiting finality at period close"
		}
		breaks = append(breaks, pendingBreak{
			Classification:    BreakUnconfirmedTransfer,
			InternalReference: record.id,
			Amount:            record.amount,
			AssetCode:         record.asset,
			Detail:            detail,
		})
	}
	for reference, evidence := range evidenceByRef {
		if matchedEvidence[reference] {
			continue
		}
		// evidence matching a payout is the acquiring scope's concern, not a
		// treasury orphan — skip references payouts know about
		var payoutID string
		err := s.db.QueryRowContext(ctx, `SELECT id::text FROM payouts WHERE provider_reference = ?`, reference).Scan(&payoutID)
		if err == nil {
			continue
		}
		if err != sql.ErrNoRows {
			return nil, 0, 0, "", "", err
		}
		breaks = append(breaks, pendingBreak{
			Classification:    BreakOrphanPayout,
			ExternalReference: reference,
			Amount:            evidence.amount,
			AssetCode:         evidence.asset,
			Detail:            "settlement evidence with no matching treasury transfer or payout",
		})
	}

	sort.Strings(hashParts)
	sort.Strings(externalHashParts)
	return breaks, len(transfers), len(evidenceByRef), strings.Join(hashParts, ","), strings.Join(externalHashParts, ","), nil
}
