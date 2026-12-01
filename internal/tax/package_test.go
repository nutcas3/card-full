package tax

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/shopspring/decimal"
)

func TestParseRulePackageFixture(t *testing.T) {
	payload, err := os.ReadFile("../../configs/tax_rules/ke-example.yaml")
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	pkg, err := ParseRulePackage(payload, "ke-example.yaml")
	if err != nil {
		t.Fatalf("parse package: %v", err)
	}

	if pkg.Package != "ke-example-public-rules" || pkg.Version != "2026.1" || pkg.Jurisdiction != "KE" {
		t.Fatalf("unexpected package identity: %+v", pkg)
	}
	if len(pkg.Checksum) != 64 || pkg.Checksum != RulePackageChecksum(payload) {
		t.Fatalf("unexpected checksum %q", pkg.Checksum)
	}
	expectedFrom := time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC)
	if !pkg.EffectiveFrom.Equal(expectedFrom) {
		t.Fatalf("unexpected effective_from %s", pkg.EffectiveFrom)
	}
	if len(pkg.Rules) != 3 {
		t.Fatalf("expected three rules, got %d", len(pkg.Rules))
	}
	if !pkg.Rules[0].Rate.Equal(decimal.NewFromFloat(0.16)) {
		t.Fatalf("unexpected VAT rate %s", pkg.Rules[0].Rate)
	}
	if pkg.Rules[0].Rounding != RoundingHalfUp {
		t.Fatalf("unexpected rounding mode %q", pkg.Rules[0].Rounding)
	}
	if pkg.Rules[0].Conditions["merchant_resident"] != true {
		t.Fatalf("unexpected merchant_resident condition %+v", pkg.Rules[0].Conditions)
	}
}

func TestParseRulePackageRejectsUnknownField(t *testing.T) {
	payload := []byte(`package: test
version: "1"
jurisdiction: KE
effective_from: "2026-01-01T00:00:00Z"
unknown_field: true
rules: []
`)
	if _, err := ParseRulePackage(payload, "invalid.yaml"); !errors.Is(err, ErrInvalidPackage) {
		t.Fatalf("expected ErrInvalidPackage, got %v", err)
	}
}

func TestValidateRulePackageRejectsDuplicateRuleIDs(t *testing.T) {
	payload, err := os.ReadFile("../../configs/tax_rules/ke-example.yaml")
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	pkg, err := ParseRulePackage(payload, "ke-example.yaml")
	if err != nil {
		t.Fatalf("parse package: %v", err)
	}
	pkg.Rules[1].ID = pkg.Rules[0].ID

	if err := ValidateRulePackage(pkg); !errors.Is(err, ErrInvalidPackage) || !strings.Contains(err.Error(), "duplicate rule id") {
		t.Fatalf("expected duplicate rule error, got %v", err)
	}
}

func TestValidateRulePackageRejectsUnsupportedCondition(t *testing.T) {
	payload, err := os.ReadFile("../../configs/tax_rules/ke-example.yaml")
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	pkg, err := ParseRulePackage(payload, "ke-example.yaml")
	if err != nil {
		t.Fatalf("parse package: %v", err)
	}
	pkg.Rules[0].Conditions["unsupported"] = true

	if err := ValidateRulePackage(pkg); !errors.Is(err, ErrInvalidPackage) {
		t.Fatalf("expected ErrInvalidPackage, got %v", err)
	}
}
