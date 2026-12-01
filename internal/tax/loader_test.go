package tax

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func fixtureRulePackagePayload(t *testing.T) string {
	t.Helper()
	payload, err := os.ReadFile("../../configs/tax_rules/ke-example.yaml")
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	return string(payload)
}

func writeRulePackage(t *testing.T, directory, name, payload string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(directory, name), []byte(payload), 0o600); err != nil {
		t.Fatalf("write rule package: %v", err)
	}
}

func TestLoadRulePackagesSortsDeterministically(t *testing.T) {
	directory := t.TempDir()
	writeRulePackage(t, directory, "ke.yaml", fixtureRulePackagePayload(t))

	packages, err := LoadRulePackages(directory)
	if err != nil {
		t.Fatalf("load packages: %v", err)
	}
	if len(packages) != 1 {
		t.Fatalf("expected one package, got %d", len(packages))
	}
	expectedOrder := []string{
		"ke.gateway-fee.vat.standard",
		"ke.processing-fee.wht.nonresident",
		"ke.scheme-royalty.nonresident.wht",
		"ke.processing-fee.wht.resident",
	}
	for index, expected := range expectedOrder {
		if packages[0].Rules[index].ID != expected {
			t.Fatalf("unexpected deterministic rule order: %+v", packages[0].Rules)
		}
	}
}

func TestFileEngineActivePackagesUsesEffectiveDates(t *testing.T) {
	engine, err := NewFileEngine("../../configs/tax_rules")
	if err != nil {
		t.Fatalf("create file engine: %v", err)
	}

	before, err := engine.ActivePackages(context.Background(), time.Date(2026, 6, 30, 23, 59, 59, 0, time.UTC))
	if err != nil {
		t.Fatalf("active packages before effective date: %v", err)
	}
	if len(before) != 0 {
		t.Fatalf("expected no active packages before effective date, got %+v", before)
	}

	after, err := engine.ActivePackages(context.Background(), time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("active packages after effective date: %v", err)
	}
	if len(after) != 1 || after[0].Package != "ke-example-public-rules" || len(after[0].Checksum) != 64 {
		t.Fatalf("unexpected active packages: %+v", after)
	}
}

func TestLoadRulePackagesRejectsDuplicatePackageVersion(t *testing.T) {
	directory := t.TempDir()
	payload := fixtureRulePackagePayload(t)
	writeRulePackage(t, directory, "a.yaml", payload)
	writeRulePackage(t, directory, "b.yaml", payload)

	if _, err := LoadRulePackages(directory); !errors.Is(err, ErrInvalidPackage) {
		t.Fatalf("expected ErrInvalidPackage, got %v", err)
	}
}

func TestLoadRulePackagesSupersedesOpenEndedVersion(t *testing.T) {
	directory := t.TempDir()
	first := fixtureRulePackagePayload(t)
	second := strings.Replace(fixtureRulePackagePayload(t), `version: "2026.1"`, `version: "2026.2"`, 1)
	second = strings.Replace(second, `effective_from: "2026-07-01T00:00:00Z"`, `effective_from: "2026-08-01T00:00:00Z"`, 1)
	second = strings.Replace(second, `ke.gateway-fee.vat.standard`, `ke.gateway-fee.vat.standard.v2`, 1)
	second = strings.Replace(second, `ke.processing-fee.wht.resident`, `ke.processing-fee.wht.resident.v2`, 1)
	second = strings.Replace(second, `ke.processing-fee.wht.nonresident`, `ke.processing-fee.wht.nonresident.v2`, 1)
	second = strings.Replace(second, `ke.scheme-royalty.nonresident.wht`, `ke.scheme-royalty.nonresident.wht.v2`, 1)
	writeRulePackage(t, directory, "a.yaml", first)
	writeRulePackage(t, directory, "b.yaml", second)

	engine, err := NewFileEngine(directory)
	if err != nil {
		t.Fatalf("load superseded packages: %v", err)
	}
	july, err := engine.ActivePackages(context.Background(), time.Date(2026, 7, 15, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("active packages in July: %v", err)
	}
	if len(july) != 1 || july[0].Version != "2026.1" {
		t.Fatalf("expected version 2026.1 in July, got %+v", july)
	}
	august, err := engine.ActivePackages(context.Background(), time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("active packages in August: %v", err)
	}
	if len(august) != 1 || august[0].Version != "2026.2" {
		t.Fatalf("expected version 2026.2 in August, got %+v", august)
	}
}

func TestLoadRulePackagesRejectsIdenticalEffectiveStarts(t *testing.T) {
	directory := t.TempDir()
	first := fixtureRulePackagePayload(t)
	second := strings.Replace(fixtureRulePackagePayload(t), `version: "2026.1"`, `version: "2026.2"`, 1)
	second = strings.Replace(second, `ke.gateway-fee.vat.standard`, `ke.gateway-fee.vat.standard.v2`, 1)
	second = strings.Replace(second, `ke.processing-fee.wht.resident`, `ke.processing-fee.wht.resident.v2`, 1)
	second = strings.Replace(second, `ke.processing-fee.wht.nonresident`, `ke.processing-fee.wht.nonresident.v2`, 1)
	second = strings.Replace(second, `ke.scheme-royalty.nonresident.wht`, `ke.scheme-royalty.nonresident.wht.v2`, 1)
	writeRulePackage(t, directory, "a.yaml", first)
	writeRulePackage(t, directory, "b.yaml", second)

	if _, err := LoadRulePackages(directory); !errors.Is(err, ErrInvalidPackage) {
		t.Fatalf("expected ErrInvalidPackage, got %v", err)
	}
}
