package iso8583_test

import (
	"os"
	"path/filepath"
	"testing"

	"full_card/internal/iso8583"
)

func TestLoadEndpointsValidatesRequiredFields(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "endpoints.yaml")
	content := `endpoints:
  - name: sandbox-processor
    address: 127.0.0.1:9000
    profile: default-ascii
    acquirer_id: "123456"
    key_exchange:
      hsm_provider: pkcs11
      zmk_reference: "ZMK-PROD-SLOT-3"
`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	endpoints, err := iso8583.LoadEndpoints(path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if len(endpoints) != 1 || endpoints[0].Name != "sandbox-processor" {
		t.Fatalf("endpoints = %+v", endpoints)
	}
	if endpoints[0].KeyExchange.ZMKReference != "ZMK-PROD-SLOT-3" {
		t.Fatalf("key exchange = %+v", endpoints[0].KeyExchange)
	}
}

func TestLoadEndpointsRejectsIncompleteBindings(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "endpoints.yaml")
	if err := os.WriteFile(path, []byte("endpoints:\n  - name: incomplete\n"), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	if _, err := iso8583.LoadEndpoints(path); err == nil {
		t.Fatal("incomplete binding accepted")
	}
}

func TestFieldOverridesLayerWithoutMutatingBase(t *testing.T) {
	base := iso8583.DefaultProfile()
	original := base.Fields[43]
	binding := iso8583.EndpointBinding{
		Name: "test",
		FieldOverrides: map[int]iso8583.FieldSpecConfig{
			43: {Encoding: "ascii", Length: "llvar", MaxBytes: 99},
		},
	}
	merged := binding.ApplyOverrides(base)
	if merged.Fields[43].MaxBytes != 99 {
		t.Fatalf("override not applied: %+v", merged.Fields[43])
	}
	if base.Fields[43].MaxBytes != original.MaxBytes {
		t.Fatal("base profile mutated by override")
	}
	// untouched fields carry through
	if merged.Fields[4].MaxBytes != base.Fields[4].MaxBytes {
		t.Fatal("untouched field lost in merge")
	}
}
