package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"full_card/internal/tax"
)

func newTaxTestServer(t *testing.T) *httptest.Server {
	t.Helper()
	engine, err := tax.NewFileEngine("../../configs/tax_rules")
	if err != nil {
		t.Fatalf("create tax engine: %v", err)
	}
	s := &Server{taxEngine: engine}
	server := httptest.NewServer(s.Routes())
	t.Cleanup(server.Close)
	return server
}

func TestTaxCalculationPreview(t *testing.T) {
	server := newTaxTestServer(t)
	payload := []byte(`{
		"merchant_id":"merchant-1",
		"provider_country":"KE",
		"merchant_country":"KE",
		"issuer_country":"KE",
		"acquirer_country":"KE",
		"cardholder_country":"KE",
		"merchant_resident":true,
		"acquirer_resident":true,
		"fee_nature":"GATEWAY_FEE",
		"amount":"100.00",
		"amount_scale":2,
		"currency":"KES",
		"occurred_at":"2026-07-02T00:00:00Z"
	}`)

	resp, err := http.Post(server.URL+"/api/v1/tax/calculations/preview", "application/json", bytes.NewReader(payload))
	if err != nil {
		t.Fatalf("perform request: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected status 200, got %d", resp.StatusCode)
	}

	var calculation tax.Calculation
	if err := json.NewDecoder(resp.Body).Decode(&calculation); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if len(calculation.Items) != 1 || calculation.Items[0].RuleID != "ke.gateway-fee.vat.standard" || calculation.Items[0].Amount.String() != "16" {
		t.Fatalf("unexpected calculation response: %+v", calculation)
	}
}

func TestTaxCalculationPreviewRejectsInvalidInput(t *testing.T) {
	server := newTaxTestServer(t)
	resp, err := http.Post(server.URL+"/api/v1/tax/calculations/preview", "application/json", bytes.NewReader([]byte(`{"fee_nature":"GATEWAY_FEE"}`)))
	if err != nil {
		t.Fatalf("perform request: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("expected status 422, got %d", resp.StatusCode)
	}
}

func TestTaxPackagesListingUsesTimestamp(t *testing.T) {
	server := newTaxTestServer(t)
	resp, err := http.Get(server.URL + "/api/v1/tax/packages?at=2026-07-02T00%3A00%3A00Z")
	if err != nil {
		t.Fatalf("perform request: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected status 200, got %d", resp.StatusCode)
	}

	var body taxPackagesResponse
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if len(body.Items) != 1 || body.Items[0].Package != "ke-example-public-rules" {
		t.Fatalf("unexpected packages response: %+v", body)
	}
}

func TestTaxPackagesReload(t *testing.T) {
	server := newTaxTestServer(t)
	resp, err := http.Post(server.URL+"/api/v1/tax/packages/reload", "application/json", nil)
	if err != nil {
		t.Fatalf("perform request: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected status 200, got %d", resp.StatusCode)
	}
}
