package tax_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"full_card/internal/tax"
)

func saveLiabilityFixture(t *testing.T, store *tax.SQLStore, key, merchantID string, feeNature tax.FeeNature, amount string, occurredAt time.Time) {
	t.Helper()
	input := storeTestContext(feeNature, amount)
	input.MerchantID = merchantID
	input.OccurredAt = occurredAt
	calculation := calculateFixtureTax(t, input)
	if _, err := store.SaveCalculation(context.Background(), key, input, calculation); err != nil {
		t.Fatalf("save calculation %s: %v", key, err)
	}
}

func findLiability(summaries []tax.LiabilitySummary, classification string) (tax.LiabilitySummary, bool) {
	for _, summary := range summaries {
		if summary.Classification == classification {
			return summary, true
		}
	}
	return tax.LiabilitySummary{}, false
}

func TestSQLStoreLiabilitiesAggregatesByTaxCategory(t *testing.T) {
	store, _ := newTestTaxStore(t)
	registerFixturePackages(t, store)
	day := time.Date(2026, 7, 2, 0, 0, 0, 0, time.UTC)
	saveLiabilityFixture(t, store, "liability-1", "merchant-1", tax.FeeNatureGatewayFee, "100.00", day)
	saveLiabilityFixture(t, store, "liability-2", "merchant-1", tax.FeeNatureGatewayFee, "200.00", day.Add(time.Hour))
	saveLiabilityFixture(t, store, "liability-3", "merchant-2", tax.FeeNatureGatewayFee, "100.00", day)
	saveLiabilityFixture(t, store, "liability-4", "merchant-1", tax.FeeNatureAcquiringMDR, "100.00", day)

	summaries, err := store.Liabilities(context.Background(), tax.LiabilityFilter{})
	if err != nil {
		t.Fatalf("query liabilities: %v", err)
	}
	if len(summaries) != 2 {
		t.Fatalf("expected two liability groups, got %+v", summaries)
	}

	vat, ok := findLiability(summaries, "VAT_STANDARD")
	if !ok {
		t.Fatalf("expected VAT_STANDARD summary, got %+v", summaries)
	}
	if vat.Currency != "KES" || vat.TaxType != tax.TaxTypeVAT || vat.LiabilityDirection != tax.LiabilityDirectionCollected || vat.RemittanceTarget != "KRA" {
		t.Fatalf("unexpected VAT summary dimensions: %+v", vat)
	}
	if vat.LineCount != 3 || !vat.Amount.Equal(decimal.RequireFromString("64")) || !vat.TaxableBase.Equal(decimal.RequireFromString("400")) {
		t.Fatalf("unexpected VAT totals: %+v", vat)
	}

	wht, ok := findLiability(summaries, "WHT_PROFESSIONAL")
	if !ok || wht.LineCount != 1 || !wht.Amount.Equal(decimal.RequireFromString("5")) || wht.LiabilityDirection != tax.LiabilityDirectionWithheld {
		t.Fatalf("unexpected WHT summary: %+v", summaries)
	}
}

func TestSQLStoreLiabilitiesFiltersByMerchantAndPeriod(t *testing.T) {
	store, _ := newTestTaxStore(t)
	registerFixturePackages(t, store)
	day := time.Date(2026, 7, 2, 0, 0, 0, 0, time.UTC)
	saveLiabilityFixture(t, store, "filter-1", "merchant-1", tax.FeeNatureGatewayFee, "100.00", day)
	saveLiabilityFixture(t, store, "filter-2", "merchant-1", tax.FeeNatureGatewayFee, "200.00", day.Add(48*time.Hour))
	saveLiabilityFixture(t, store, "filter-3", "merchant-2", tax.FeeNatureGatewayFee, "100.00", day)

	summaries, err := store.Liabilities(context.Background(), tax.LiabilityFilter{MerchantID: "merchant-1", Currency: "kes"})
	if err != nil {
		t.Fatalf("query liabilities: %v", err)
	}
	if len(summaries) != 1 || summaries[0].LineCount != 2 || !summaries[0].Amount.Equal(decimal.RequireFromString("48")) {
		t.Fatalf("unexpected merchant-filtered liabilities: %+v", summaries)
	}

	from := day.Add(24 * time.Hour)
	to := day.Add(72 * time.Hour)
	summaries, err = store.Liabilities(context.Background(), tax.LiabilityFilter{From: &from, To: &to})
	if err != nil {
		t.Fatalf("query period liabilities: %v", err)
	}
	if len(summaries) != 1 || summaries[0].LineCount != 1 || !summaries[0].Amount.Equal(decimal.RequireFromString("32")) {
		t.Fatalf("unexpected period-filtered liabilities: %+v", summaries)
	}
}

func TestSQLStoreLiabilitiesRejectsInvertedPeriod(t *testing.T) {
	store, _ := newTestTaxStore(t)
	at := time.Date(2026, 7, 2, 0, 0, 0, 0, time.UTC)
	if _, err := store.Liabilities(context.Background(), tax.LiabilityFilter{From: &at, To: &at}); !errors.Is(err, tax.ErrInvalidCalculation) {
		t.Fatalf("expected ErrInvalidCalculation, got %v", err)
	}
}
