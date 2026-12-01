package tax

import (
	"context"
	"os"
	"path/filepath"
	"strings"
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
	if len(calculation.Trace) != 4 {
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

func TestFileEngineCalculateNonResidentWHT(t *testing.T) {
	engine, err := NewFileEngine("../../configs/tax_rules")
	if err != nil {
		t.Fatalf("create engine: %v", err)
	}
	input := testTaxContext(FeeNatureAcquiringMDR, "200.00")
	input.MerchantResident = false
	calculation, err := engine.Calculate(context.Background(), input)
	if err != nil {
		t.Fatalf("calculate tax: %v", err)
	}
	if len(calculation.Items) != 1 {
		t.Fatalf("expected one tax item, got %+v", calculation.Items)
	}
	item := calculation.Items[0]
	if item.RuleID != "ke.processing-fee.wht.nonresident" || !item.Amount.Equal(decimal.NewFromInt(40)) {
		t.Fatalf("unexpected non-resident WHT item: %+v", item)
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

func TestFileEngineCalculateZeroAmount(t *testing.T) {
	engine, err := NewFileEngine("../../configs/tax_rules")
	if err != nil {
		t.Fatalf("create engine: %v", err)
	}
	calculation, err := engine.Calculate(context.Background(), testTaxContext(FeeNatureGatewayFee, "0.00"))
	if err != nil {
		t.Fatalf("calculate zero amount tax: %v", err)
	}
	if len(calculation.Items) != 1 || !calculation.Items[0].Amount.IsZero() {
		t.Fatalf("unexpected zero amount calculation: %+v", calculation.Items)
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

func writeEvaluatorTestPackage(t *testing.T, payload string) *FileEngine {
	t.Helper()
	directory := t.TempDir()
	if err := os.WriteFile(filepath.Join(directory, "rules.yaml"), []byte(payload), 0o600); err != nil {
		t.Fatalf("write package: %v", err)
	}
	engine, err := NewFileEngine(directory)
	if err != nil {
		t.Fatalf("create engine: %v", err)
	}
	return engine
}

func TestFileEngineStacksMatchingRulesInPriorityOrder(t *testing.T) {
	engine := writeEvaluatorTestPackage(t, `package: stacking-test
version: "1"
jurisdiction: KE
effective_from: "2026-01-01T00:00:00Z"
rules:
  - id: stacking.wht
    applies_to: GATEWAY_FEE
    tax_type: WHT
    classification: WHT_PROFESSIONAL
    rate: "0.05"
    base: FEE_GROSS
    rounding: HALF_UP
    liability_direction: WITHHELD
    remittance_target: KRA
    priority: 90
    conditions:
      provider_country: KE
  - id: stacking.vat
    applies_to: GATEWAY_FEE
    tax_type: VAT
    classification: VAT_STANDARD
    rate: "0.16"
    base: FEE_GROSS
    rounding: HALF_UP
    liability_direction: COLLECTED
    remittance_target: KRA
    priority: 100
    conditions:
      provider_country: KE
`)

	calculation, err := engine.Calculate(context.Background(), testTaxContext(FeeNatureGatewayFee, "100.00"))
	if err != nil {
		t.Fatalf("calculate tax: %v", err)
	}
	if len(calculation.Items) != 2 {
		t.Fatalf("expected two stacked items, got %+v", calculation.Items)
	}
	if calculation.Items[0].RuleID != "stacking.vat" || calculation.Items[1].RuleID != "stacking.wht" {
		t.Fatalf("expected priority ordering, got %+v", calculation.Items)
	}
	if !calculation.Items[0].Amount.Equal(decimal.NewFromInt(16)) || !calculation.Items[1].Amount.Equal(decimal.NewFromInt(5)) {
		t.Fatalf("unexpected stacked amounts: %+v", calculation.Items)
	}
}

func TestFileEngineAppliesPriorityAcrossPackages(t *testing.T) {
	directory := t.TempDir()
	writeRulePackage(t, directory, "a.yaml", `package: priority-a
version: "1"
jurisdiction: KE
effective_from: "2026-01-01T00:00:00Z"
rules:
  - id: priority.low
    applies_to: GATEWAY_FEE
    tax_type: WHT
    classification: WHT_PROFESSIONAL
    rate: "0.05"
    base: FEE_GROSS
    rounding: HALF_UP
    liability_direction: WITHHELD
    remittance_target: KRA
    priority: 90
    conditions:
      provider_country: KE
`)
	writeRulePackage(t, directory, "b.yaml", `package: priority-b
version: "1"
jurisdiction: KE
effective_from: "2026-01-01T00:00:00Z"
rules:
  - id: priority.high
    applies_to: GATEWAY_FEE
    tax_type: VAT
    classification: VAT_STANDARD
    rate: "0.16"
    base: FEE_GROSS
    rounding: HALF_UP
    liability_direction: COLLECTED
    remittance_target: KRA
    priority: 100
    conditions:
      provider_country: KE
`)
	engine, err := NewFileEngine(directory)
	if err != nil {
		t.Fatalf("create engine: %v", err)
	}
	calculation, err := engine.Calculate(context.Background(), testTaxContext(FeeNatureGatewayFee, "100.00"))
	if err != nil {
		t.Fatalf("calculate tax: %v", err)
	}
	if len(calculation.Items) != 2 || calculation.Items[0].RuleID != "priority.high" || calculation.Items[1].RuleID != "priority.low" {
		t.Fatalf("expected global priority ordering, got %+v", calculation.Items)
	}
}

func TestFileEngineEvaluatesExplicitExemption(t *testing.T) {
	engine := writeEvaluatorTestPackage(t, `package: exemption-test
version: "1"
jurisdiction: KE
effective_from: "2026-01-01T00:00:00Z"
rules:
  - id: exemption.financial-service
    applies_to: EXEMPT_FINANCIAL_SERVICE
    tax_type: VAT
    classification: EXEMPT
    rate: "0"
    base: FEE_GROSS
    rounding: HALF_UP
    liability_direction: EXEMPT
    remittance_target: NONE
    priority: 100
    conditions:
      provider_country: KE
`)

	calculation, err := engine.Calculate(context.Background(), testTaxContext(FeeNatureExemptFinancialService, "100.00"))
	if err != nil {
		t.Fatalf("calculate tax: %v", err)
	}
	if len(calculation.Items) != 1 {
		t.Fatalf("expected explicit exemption item, got %+v", calculation.Items)
	}
	item := calculation.Items[0]
	if item.LiabilityDirection != LiabilityDirectionExempt || !item.Amount.IsZero() || !item.TaxableBase.Equal(decimal.NewFromInt(100)) {
		t.Fatalf("unexpected exemption item: %+v", item)
	}
}

func TestFileEngineSelectsRetroactiveAndFuturePackageVersions(t *testing.T) {
	directory := t.TempDir()
	first := `package: versioned-rules
version: "1"
jurisdiction: KE
effective_from: "2026-01-01T00:00:00Z"
rules:
  - id: versioned.vat.v1
    applies_to: GATEWAY_FEE
    tax_type: VAT
    classification: VAT_STANDARD
    rate: "0.16"
    base: FEE_GROSS
    rounding: HALF_UP
    liability_direction: COLLECTED
    remittance_target: KRA
    priority: 100
    conditions:
      provider_country: KE
`
	second := strings.Replace(first, `version: "1"`, `version: "2"`, 1)
	second = strings.Replace(second, `effective_from: "2026-01-01T00:00:00Z"`, `effective_from: "2026-07-01T00:00:00Z"`, 1)
	second = strings.Replace(second, `rate: "0.16"`, `rate: "0.17"`, 1)
	second = strings.Replace(second, `versioned.vat.v1`, `versioned.vat.v2`, 1)
	if err := os.WriteFile(filepath.Join(directory, "v1.yaml"), []byte(first), 0o600); err != nil {
		t.Fatalf("write v1: %v", err)
	}
	if err := os.WriteFile(filepath.Join(directory, "v2.yaml"), []byte(second), 0o600); err != nil {
		t.Fatalf("write v2: %v", err)
	}
	engine, err := NewFileEngine(directory)
	if err != nil {
		t.Fatalf("create engine: %v", err)
	}

	juneInput := testTaxContext(FeeNatureGatewayFee, "100.00")
	juneInput.OccurredAt = time.Date(2026, 6, 30, 23, 59, 59, 0, time.UTC)
	june, err := engine.Calculate(context.Background(), juneInput)
	if err != nil {
		t.Fatalf("calculate June tax: %v", err)
	}
	julyInput := testTaxContext(FeeNatureGatewayFee, "100.00")
	julyInput.OccurredAt = time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC)
	july, err := engine.Calculate(context.Background(), julyInput)
	if err != nil {
		t.Fatalf("calculate July tax: %v", err)
	}

	if len(june.Items) != 1 || june.Items[0].RuleID != "versioned.vat.v1" || !june.Items[0].Amount.Equal(decimal.NewFromInt(16)) {
		t.Fatalf("unexpected retroactive calculation: %+v", june.Items)
	}
	if len(july.Items) != 1 || july.Items[0].RuleID != "versioned.vat.v2" || !july.Items[0].Amount.Equal(decimal.NewFromInt(17)) {
		t.Fatalf("unexpected future calculation: %+v", july.Items)
	}
}
