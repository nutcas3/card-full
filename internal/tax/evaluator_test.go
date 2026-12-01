package tax

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/shopspring/decimal"
)

func testTaxContext(feeNature FeeNature, amount string) Context {
	value, err := decimal.NewFromString(amount)
	if err != nil {
		panic(err)
	}
	return Context{
		MerchantID:        "merchant-1",
		ProviderCountry:   "KE",
		MerchantCountry:   "KE",
		IssuerCountry:     "KE",
		AcquirerCountry:   "KE",
		CardholderCountry: "KE",
		MerchantResident:  true,
		AcquirerResident:  true,
		FeeNature:         feeNature,
		Amount:            value,
		AmountScale:       2,
		Currency:          "KES",
		OccurredAt:        time.Date(2026, 7, 2, 0, 0, 0, 0, time.UTC),
	}
}

func TestFileEngineCalculateGatewayVAT(t *testing.T) {
	engine, err := NewFileEngine("../../configs/tax_rules")
	if err != nil {
		t.Fatalf("create engine: %v", err)
	}
	calculation, err := engine.Calculate(context.Background(), testTaxContext(FeeNatureGatewayFee, "100.00"))
	if err != nil {
		t.Fatalf("calculate tax: %v", err)
	}

	if calculation.Evaluator != DeclarativeEvaluatorVersion || len(calculation.InputChecksum) != 64 {
		t.Fatalf("unexpected calculation metadata: %+v", calculation)
	}
	if len(calculation.Items) != 1 {
		t.Fatalf("expected one tax item, got %+v", calculation.Items)
	}
	item := calculation.Items[0]
	if item.RuleID != "ke.gateway-fee.vat.standard" || item.TaxType != TaxTypeVAT {
		t.Fatalf("unexpected tax item: %+v", item)
	}
	if !item.TaxableBase.Equal(decimal.NewFromInt(100)) || !item.Amount.Equal(decimal.NewFromInt(16)) {
		t.Fatalf("unexpected base/tax amounts: %+v", item)
	}
	if item.LiabilityDirection != LiabilityDirectionCollected || item.RemittanceTarget != "KRA" {
		t.Fatalf("unexpected liability fields: %+v", item)
	}
	if len(calculation.Trace) != 3 {
		t.Fatalf("expected all active rules to have evaluation trace, got %+v", calculation.Trace)
	}
}

func TestFileEngineCalculateResidentWHT(t *testing.T) {
	engine, err := NewFileEngine("../../configs/tax_rules")
	if err != nil {
		t.Fatalf("create engine: %v", err)
	}
	calculation, err := engine.Calculate(context.Background(), testTaxContext(FeeNatureAcquiringMDR, "200.00"))
	if err != nil {
		t.Fatalf("calculate tax: %v", err)
	}
	if len(calculation.Items) != 1 {
		t.Fatalf("expected one tax item, got %+v", calculation.Items)
	}
	item := calculation.Items[0]
	if item.RuleID != "ke.processing-fee.wht.resident" || !item.Amount.Equal(decimal.NewFromInt(10)) {
		t.Fatalf("unexpected WHT item: %+v", item)
	}
	if item.LiabilityDirection != LiabilityDirectionWithheld {
		t.Fatalf("unexpected liability direction: %+v", item)
	}
}

func TestFileEngineCalculateNonResidentRoyalty(t *testing.T) {
	engine, err := NewFileEngine("../../configs/tax_rules")
	if err != nil {
		t.Fatalf("create engine: %v", err)
	}
	input := testTaxContext(FeeNatureSchemeRoyalty, "50.00")
	input.MerchantResident = false
	calculation, err := engine.Calculate(context.Background(), input)
	if err != nil {
		t.Fatalf("calculate tax: %v", err)
	}
	if len(calculation.Items) != 1 || !calculation.Items[0].Amount.Equal(decimal.NewFromInt(10)) {
		t.Fatalf("unexpected royalty calculation: %+v", calculation.Items)
	}
}

func TestFileEngineCalculateInclusiveVAT(t *testing.T) {
	directory := t.TempDir()
	payload := []byte(`package: inclusive-test
version: "1"
jurisdiction: KE
effective_from: "2026-01-01T00:00:00Z"
rules:
  - id: inclusive.vat
    applies_to: GATEWAY_FEE
    tax_type: VAT
    classification: VAT_STANDARD
    rate: "0.16"
    base: INCLUSIVE
    rounding: HALF_UP
    liability_direction: COLLECTED
    remittance_target: KRA
    priority: 100
    conditions:
      provider_country: KE
`)
	if err := os.WriteFile(filepath.Join(directory, "inclusive.yaml"), payload, 0o600); err != nil {
		t.Fatalf("write package: %v", err)
	}
	engine, err := NewFileEngine(directory)
	if err != nil {
		t.Fatalf("create engine: %v", err)
	}

	calculation, err := engine.Calculate(context.Background(), testTaxContext(FeeNatureGatewayFee, "116.00"))
	if err != nil {
		t.Fatalf("calculate tax: %v", err)
	}
	if len(calculation.Items) != 1 {
		t.Fatalf("expected one item, got %+v", calculation.Items)
	}
	item := calculation.Items[0]
	if !item.TaxableBase.Equal(decimal.NewFromInt(100)) || !item.Amount.Equal(decimal.NewFromInt(16)) {
		t.Fatalf("unexpected inclusive base/tax: %+v", item)
	}
}

func TestFileEngineRoundingModes(t *testing.T) {
	tests := []struct {
		mode     RoundingMode
		expected string
	}{
		{RoundingHalfUp, "0.03"},
		{RoundingHalfEven, "0.02"},
		{RoundingDown, "0.02"},
		{RoundingUp, "0.03"},
	}
	for _, test := range tests {
		t.Run(string(test.mode), func(t *testing.T) {
			got := roundAmount(decimal.RequireFromString("0.025"), 2, test.mode)
			expected, _ := decimal.NewFromString(test.expected)
			if !got.Equal(expected) {
				t.Fatalf("expected %s, got %s", expected, got)
			}
		})
	}
}

func TestContextChecksumIsDeterministicAndSensitive(t *testing.T) {
	input := testTaxContext(FeeNatureGatewayFee, "100.00")
	first, err := ContextChecksum(input)
	if err != nil {
		t.Fatalf("checksum: %v", err)
	}
	second, err := ContextChecksum(input)
	if err != nil {
		t.Fatalf("checksum: %v", err)
	}
	if first != second {
		t.Fatalf("expected deterministic checksum, got %s and %s", first, second)
	}
	input.Amount = decimal.NewFromInt(101)
	changed, err := ContextChecksum(input)
	if err != nil {
		t.Fatalf("changed checksum: %v", err)
	}
	if changed == first {
		t.Fatal("expected checksum to change with amount")
	}
}

func TestFileEngineBeforeEffectiveDateReturnsNoItems(t *testing.T) {
	engine, err := NewFileEngine("../../configs/tax_rules")
	if err != nil {
		t.Fatalf("create engine: %v", err)
	}
	input := testTaxContext(FeeNatureGatewayFee, "100.00")
	input.OccurredAt = time.Date(2026, 6, 30, 23, 59, 59, 0, time.UTC)
	calculation, err := engine.Calculate(context.Background(), input)
	if err != nil {
		t.Fatalf("calculate tax: %v", err)
	}
	if len(calculation.Items) != 0 || len(calculation.Trace) != 0 {
		t.Fatalf("expected no items before effective date, got %+v", calculation)
	}
}
