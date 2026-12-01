package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"full_card/internal/tax"

	"github.com/shopspring/decimal"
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

type fakeLiabilityReader struct {
	filter    tax.LiabilityFilter
	summaries []tax.LiabilitySummary
	err       error
}

func (f *fakeLiabilityReader) Liabilities(_ context.Context, filter tax.LiabilityFilter) ([]tax.LiabilitySummary, error) {
	f.filter = filter
	return f.summaries, f.err
}

func newLiabilityTestServer(reader *fakeLiabilityReader) *httptest.Server {
	s := &Server{taxStore: reader}
	return httptest.NewServer(s.Routes())
}

func TestTaxLiabilitiesListing(t *testing.T) {
	reader := &fakeLiabilityReader{summaries: []tax.LiabilitySummary{{
		Currency:           "KES",
		TaxType:            tax.TaxTypeVAT,
		Classification:     "VAT_STANDARD",
		LiabilityDirection: tax.LiabilityDirectionCollected,
		RemittanceTarget:   "KRA",
		LineCount:          2,
		TaxableBase:        decimal.RequireFromString("300"),
		Amount:             decimal.RequireFromString("48"),
	}}}
	server := newLiabilityTestServer(reader)
	defer server.Close()

	resp, err := http.Get(server.URL + "/api/v1/tax/liabilities?merchant_id=merchant-1&currency=kes&from=2026-07-01T00%3A00%3A00Z&to=2026-08-01T00%3A00%3A00Z")
	if err != nil {
		t.Fatalf("perform request: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected status 200, got %d", resp.StatusCode)
	}

	var body taxLiabilitiesResponse
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if len(body.Items) != 1 || body.Items[0].Classification != "VAT_STANDARD" || body.Items[0].LineCount != 2 {
		t.Fatalf("unexpected liabilities response: %+v", body)
	}
	if reader.filter.MerchantID != "merchant-1" || reader.filter.Currency != "kes" || reader.filter.From == nil || reader.filter.To == nil {
		t.Fatalf("unexpected filter passed to store: %+v", reader.filter)
	}
}

func TestTaxLiabilitiesRejectsInvalidTimestamp(t *testing.T) {
	server := newLiabilityTestServer(&fakeLiabilityReader{})
	defer server.Close()

	resp, err := http.Get(server.URL + "/api/v1/tax/liabilities?from=not-a-time")
	if err != nil {
		t.Fatalf("perform request: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected status 400, got %d", resp.StatusCode)
	}
}

func TestTaxLiabilitiesRejectsInvertedPeriod(t *testing.T) {
	server := newLiabilityTestServer(&fakeLiabilityReader{err: tax.ErrInvalidCalculation})
	defer server.Close()

	resp, err := http.Get(server.URL + "/api/v1/tax/liabilities")
	if err != nil {
		t.Fatalf("perform request: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("expected status 422, got %d", resp.StatusCode)
	}
}

func TestTaxLiabilitiesWithoutStoreIsNotImplemented(t *testing.T) {
	s := &Server{}
	server := httptest.NewServer(s.Routes())
	defer server.Close()

	resp, err := http.Get(server.URL + "/api/v1/tax/liabilities")
	if err != nil {
		t.Fatalf("perform request: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNotImplemented {
		t.Fatalf("expected status 501, got %d", resp.StatusCode)
	}
}
