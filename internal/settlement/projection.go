package settlement

import (
	"context"
	"fmt"

	"github.com/shopspring/decimal"
)

// AssetPosition is the platform-wide treasury exposure for one asset: what
// the platform owes merchants, what is already committed, and what is in
// flight. Unlike the per-merchant Position this is the operator view used
// for prefunding decisions — it combines the ledger's authoritative payable
// balances with pipeline obligations not yet reflected in those balances.
type AssetPosition struct {
	AssetCode        string          `json:"asset_code"`
	MerchantPayable  decimal.Decimal `json:"merchant_payable"`
	HeldForPayouts   decimal.Decimal `json:"held_for_payouts"`
	ReserveHeld      decimal.Decimal `json:"reserve_held"`
	PayoutsInFlight  decimal.Decimal `json:"payouts_in_flight"`
	TreasuryInFlight decimal.Decimal `json:"treasury_in_flight"`
	NetObligation    decimal.Decimal `json:"net_obligation"`
}

// PlatformPosition projects treasury exposure across all merchants and
// rails, grouped by asset. Merchant payable and reserve balances come from
// the ledger — the authoritative source; payout and treasury in-flight
// amounts come from the pipeline state machines. NetObligation is the cash
// the platform must be able to produce per asset: payable plus in-flight
// commitments.
func (s *Service) PlatformPosition(ctx context.Context) ([]AssetPosition, error) {
	positions := map[string]*AssetPosition{}
	ensure := func(asset string) *AssetPosition {
		if positions[asset] == nil {
			positions[asset] = &AssetPosition{AssetCode: asset}
		}
		return positions[asset]
	}

	// merchant payables and reserves straight from ledger account balances
	rows, err := s.db.QueryContext(ctx, `
		SELECT a.asset_code, a.id::text, a.id = m.reserve_account_id AS is_reserve
		FROM merchants m JOIN ledger_accounts a ON a.id IN (m.settlement_account_id, m.reserve_account_id)`)
	if err != nil {
		return nil, fmt.Errorf("load merchant accounts: %w", err)
	}
	type accountRow struct {
		asset string
		id    string
	}
	var settlements, reserves []accountRow
	for rows.Next() {
		var row accountRow
		var isReserve bool
		if err := rows.Scan(&row.asset, &row.id, &isReserve); err != nil {
			rows.Close()
			return nil, err
		}
		if isReserve {
			reserves = append(reserves, row)
		} else {
			settlements = append(settlements, row)
		}
	}
	rows.Close()
	for _, row := range settlements {
		balance, err := s.ledger.Balance(ctx, row.id)
		if err != nil {
			return nil, err
		}
		available, err := s.ledger.AvailableBalance(ctx, row.id)
		if err != nil {
			return nil, err
		}
		position := ensure(row.asset)
		position.MerchantPayable = position.MerchantPayable.Add(balance)
		position.HeldForPayouts = position.HeldForPayouts.Add(balance.Sub(available))
	}
	for _, row := range reserves {
		balance, err := s.ledger.Balance(ctx, row.id)
		if err != nil {
			return nil, err
		}
		ensure(row.asset).ReserveHeld = ensure(row.asset).ReserveHeld.Add(balance)
	}

	// pipeline obligations: payouts committed but not yet settled or failed
	payoutRows, err := s.db.QueryContext(ctx, `
		SELECT asset_code, COALESCE(SUM(amount), 0) FROM payouts
		WHERE status IN ('COMPLIANCE_CHECKED', 'FUNDS_RESERVED', 'SUBMITTED', 'ACCEPTED', 'PENDING')
		GROUP BY asset_code`)
	if err != nil {
		return nil, fmt.Errorf("load in-flight payouts: %w", err)
	}
	for payoutRows.Next() {
		var asset string
		var total decimal.Decimal
		if err := payoutRows.Scan(&asset, &total); err != nil {
			payoutRows.Close()
			return nil, err
		}
		ensure(asset).PayoutsInFlight = total
	}
	payoutRows.Close()

	// treasury in flight: outbound transfers past submission but not final
	treasuryRows, err := s.db.QueryContext(ctx, `
		SELECT asset_code, COALESCE(SUM(amount), 0) FROM treasury_transfers
		WHERE direction = 'OUTBOUND' AND status IN ('PENDING_PROVIDER', 'SUBMITTED', 'CONFIRMING')
		GROUP BY asset_code`)
	if err != nil {
		return nil, fmt.Errorf("load in-flight treasury transfers: %w", err)
	}
	for treasuryRows.Next() {
		var asset string
		var total decimal.Decimal
		if err := treasuryRows.Scan(&asset, &total); err != nil {
			treasuryRows.Close()
			return nil, err
		}
		ensure(asset).TreasuryInFlight = total
	}
	treasuryRows.Close()

	result := make([]AssetPosition, 0, len(positions))
	for _, position := range positions {
		position.NetObligation = position.MerchantPayable.Add(position.TreasuryInFlight)
		result = append(result, *position)
	}
	return result, nil
}
