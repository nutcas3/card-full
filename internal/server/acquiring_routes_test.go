package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"

	"full_card/internal/acquiring"
	"full_card/internal/config"
)

type fakeMerchantStore struct {
	merchant acquiring.Merchant
	err      error
}

func (f fakeMerchantStore) CreateMerchant(context.Context, acquiring.CreateMerchantInput) (acquiring.Merchant, error) {
	return f.merchant, f.err
}
func (f fakeMerchantStore) UpdateMerchantStatus(_ context.Context, _ string, status acquiring.MerchantStatus) (acquiring.Merchant, error) {
	m := f.merchant
	m.Status = status
	return m, f.err
}
func (f fakeMerchantStore) CreateFeeSchedule(context.Context, string, acquiring.CreateFeeScheduleInput) (acquiring.FeeSchedule, error) {
	return acquiring.FeeSchedule{ID: "sched-1"}, f.err
}

type fakeAcquiringService struct {
	txn acquiring.Transaction
	err error
}

func (f fakeAcquiringService) Authorize(context.Context, acquiring.AuthorizeRequest) (acquiring.Transaction, error) {
	return f.txn, f.err
}
func (f fakeAcquiringService) Capture(context.Context, acquiring.CaptureRequest) (acquiring.Transaction, error) {
	txn := f.txn
	txn.Status = acquiring.TransactionStatusCaptured
	return txn, f.err
}
func (f fakeAcquiringService) Reverse(context.Context, string, string) (acquiring.Transaction, error) {
	txn := f.txn
	txn.Status = acquiring.TransactionStatusReversed
	return txn, f.err
}
func (f fakeAcquiringService) Refund(context.Context, acquiring.RefundRequest) (acquiring.Transaction, error) {
	return f.txn, f.err
}
func (f fakeAcquiringService) Transaction(_ context.Context, id string) (acquiring.Transaction, error) {
	if f.err != nil {
		return acquiring.Transaction{}, f.err
	}
	txn := f.txn
	txn.ID = id
	return txn, nil
}

func acquiringTestServer(deps Dependencies) *httptest.Server {
	return httptest.NewServer(NewServer(config.Config{Port: 0}, deps).Handler)
}

func TestMerchantOnboardingEndpoint(t *testing.T) {
	server := acquiringTestServer(Dependencies{Merchants: fakeMerchantStore{merchant: acquiring.Merchant{ID: "m-1", Code: "mart", Status: acquiring.MerchantStatusPending}}})
	t.Cleanup(server.Close)
	response, err := http.Post(server.URL+"/api/v1/merchants", "application/json", strings.NewReader(`{"party_id":"p","code":"mart","mcc":"5411","country":"KE","settlement_account_id":"a"}`))
	if err != nil {
		t.Fatalf("post merchant: %v", err)
	}
	defer response.Body.Close()
	// missing idempotency key must be rejected before touching the store
	if response.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 without idempotency key", response.StatusCode)
	}
	request, _ := http.NewRequest(http.MethodPost, server.URL+"/api/v1/merchants", strings.NewReader(`{"party_id":"p","code":"mart","mcc":"5411","country":"KE","settlement_account_id":"a"}`))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Idempotency-Key", uuid.NewString())
	response, err = http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("post merchant with key: %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusCreated {
		t.Fatalf("status = %d, want 201", response.StatusCode)
	}
	var merchant acquiring.Merchant
	if err := json.NewDecoder(response.Body).Decode(&merchant); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if merchant.ID != "m-1" {
		t.Fatalf("merchant id = %q", merchant.ID)
	}
}

func TestMerchantEndpointSurfacesNotFound(t *testing.T) {
	server := acquiringTestServer(Dependencies{Merchants: fakeMerchantStore{err: acquiring.ErrMerchantNotFound}})
	t.Cleanup(server.Close)
	request, _ := http.NewRequest(http.MethodPost, server.URL+"/api/v1/merchants", strings.NewReader(`{"party_id":"p","code":"mart","mcc":"5411","country":"KE","settlement_account_id":"a"}`))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Idempotency-Key", uuid.NewString())
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("post: %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", response.StatusCode)
	}
}

func TestAcquiringAuthorizationLifecycleEndpoints(t *testing.T) {
	txn := acquiring.Transaction{ID: "txn-1", Status: acquiring.TransactionStatusAuthorized}
	server := acquiringTestServer(Dependencies{Acquiring: fakeAcquiringService{txn: txn}})
	t.Cleanup(server.Close)

	post := func(path, body string) *http.Response {
		request, _ := http.NewRequest(http.MethodPost, server.URL+path, strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("Idempotency-Key", uuid.NewString())
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatalf("post %s: %v", path, err)
		}
		return response
	}

	response := post("/api/v1/acquiring/authorizations", `{"merchant_id":"m-1","amount":"100.00","currency":"KES","card_token_ref":"tok"}`)
	if response.StatusCode != http.StatusCreated {
		t.Fatalf("authorize status = %d, want 201", response.StatusCode)
	}
	response.Body.Close()

	response = post("/api/v1/acquiring/authorizations/txn-1/capture", `{"amount":"100.00"}`)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("capture status = %d, want 200", response.StatusCode)
	}
	var captured acquiring.Transaction
	json.NewDecoder(response.Body).Decode(&captured)
	response.Body.Close()
	if captured.Status != acquiring.TransactionStatusCaptured {
		t.Fatalf("captured status = %s", captured.Status)
	}

	response = post("/api/v1/acquiring/authorizations/txn-1/reverse", `{}`)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("reverse status = %d, want 200", response.StatusCode)
	}
	response.Body.Close()

	response = post("/api/v1/acquiring/refunds", `{"transaction_id":"txn-1","amount":"50.00"}`)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("refund status = %d, want 200", response.StatusCode)
	}
	response.Body.Close()
}

func TestAcquiringTransactionLookupNotFound(t *testing.T) {
	server := acquiringTestServer(Dependencies{Acquiring: fakeAcquiringService{err: acquiring.ErrTransactionNotFound}})
	t.Cleanup(server.Close)
	response, err := http.Get(server.URL + "/api/v1/acquiring/transactions/missing")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", response.StatusCode)
	}
}

func TestAcquiringIdempotencyConflictSurfaces409(t *testing.T) {
	server := acquiringTestServer(Dependencies{Acquiring: fakeAcquiringService{err: acquiring.ErrIdempotencyConflict}})
	t.Cleanup(server.Close)
	request, _ := http.NewRequest(http.MethodPost, server.URL+"/api/v1/acquiring/authorizations", strings.NewReader(`{"merchant_id":"m","amount":"1","currency":"KES","card_token_ref":"t"}`))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Idempotency-Key", uuid.NewString())
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("post: %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusConflict {
		t.Fatalf("status = %d, want 409", response.StatusCode)
	}
	if errors.Is(nil, acquiring.ErrInvalidCapture) {
		t.Fatal("unreachable")
	}
}
