package tax

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/shopspring/decimal"
)

type LiabilityReader interface {
	Liabilities(ctx context.Context, filter LiabilityFilter) ([]LiabilitySummary, error)
}

type LiabilityFilter struct {
	MerchantID string
	Currency   string
	From       *time.Time
	To         *time.Time
}

type LiabilitySummary struct {
	Currency           string             `json:"currency"`
	TaxType            TaxType            `json:"tax_type"`
	Classification     string             `json:"classification"`
	LiabilityDirection LiabilityDirection `json:"liability_direction"`
	RemittanceTarget   string             `json:"remittance_target,omitempty"`
	LineCount          int64              `json:"line_count"`
	TaxableBase        decimal.Decimal    `json:"taxable_base"`
	Amount             decimal.Decimal    `json:"amount"`
}

func (s *SQLStore) Liabilities(ctx context.Context, filter LiabilityFilter) ([]LiabilitySummary, error) {
	if filter.From != nil && filter.To != nil && !filter.From.Before(*filter.To) {
		return nil, fmt.Errorf("%w: from must be before to", ErrInvalidCalculation)
	}

	query := strings.Builder{}
	query.WriteString(`
		SELECT c.currency, l.tax_type, l.classification, l.liability_direction, COALESCE(l.remittance_target, ''),
		       COUNT(*)::bigint, COALESCE(SUM(l.taxable_base), 0), COALESCE(SUM(l.amount), 0)
		FROM tax_calculation_lines l
		JOIN tax_calculations c ON c.id = l.calculation_id
		WHERE 1 = 1`)
	args := make([]any, 0, 4)
	if filter.MerchantID != "" {
		query.WriteString(` AND c.merchant_id = ?`)
		args = append(args, filter.MerchantID)
	}
	if filter.Currency != "" {
		query.WriteString(` AND c.currency = ?`)
		args = append(args, strings.ToUpper(filter.Currency))
	}
	if filter.From != nil {
		query.WriteString(` AND c.occurred_at >= ?`)
		args = append(args, filter.From.UTC())
	}
	if filter.To != nil {
		query.WriteString(` AND c.occurred_at < ?`)
		args = append(args, filter.To.UTC())
	}
	query.WriteString(`
		GROUP BY c.currency, l.tax_type, l.classification, l.liability_direction, COALESCE(l.remittance_target, '')
		ORDER BY c.currency, l.tax_type, l.classification, l.liability_direction, COALESCE(l.remittance_target, '')`)

	rows, err := s.db.QueryContext(ctx, query.String(), args...)
	if err != nil {
		return nil, fmt.Errorf("query tax liabilities: %w", err)
	}
	defer rows.Close()
	return scanLiabilitySummaries(rows)
}

func scanLiabilitySummaries(rows *sql.Rows) ([]LiabilitySummary, error) {
	summaries := make([]LiabilitySummary, 0)
	for rows.Next() {
		var summary LiabilitySummary
		var taxType, direction string
		if err := rows.Scan(
			&summary.Currency,
			&taxType,
			&summary.Classification,
			&direction,
			&summary.RemittanceTarget,
			&summary.LineCount,
			&summary.TaxableBase,
			&summary.Amount,
		); err != nil {
			return nil, fmt.Errorf("scan tax liability: %w", err)
		}
		summary.TaxType = TaxType(taxType)
		summary.LiabilityDirection = LiabilityDirection(direction)
		summaries = append(summaries, summary)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("scan tax liabilities: %w", err)
	}
	return summaries, nil
}
