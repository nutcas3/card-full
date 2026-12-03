package server

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"full_card/internal/database"
	"full_card/internal/events"
	"full_card/internal/payouts"
	"full_card/internal/stablecoin"
	"full_card/internal/testutil"
)

type fakeTreasury struct {
	refreshCalls int
	lastTransfer string
}

func (f *fakeTreasury) Initiate(context.Context, stablecoin.InitiateRequest) (stablecoin.Transfer, error) {
	return stablecoin.Transfer{}, nil
}
func (f *fakeTreasury) Get(context.Context, string) (stablecoin.Transfer, error) {
	return stablecoin.Transfer{}, nil
}
func (f *fakeTreasury) Refresh(_ context.Context, id string) (stablecoin.Transfer, error) {
	f.refreshCalls++
	f.lastTransfer = id
	return stablecoin.Transfer{}, nil
}
func (f *fakeTreasury) ByProviderReference(_ context.Context, reference string) (stablecoin.Transfer, error) {
	if reference == "pref-known" {
		return stablecoin.Transfer{ID: "transfer-1"}, nil
	}
	return stablecoin.Transfer{}, stablecoin.ErrNotFound
}

type fakePayouts struct {
	refreshCalls int
}

func (f *fakePayouts) Create(context.Context, payouts.CreateRequest) (payouts.Payout, error) {
	return payouts.Payout{}, nil
}
func (f *fakePayouts) Get(context.Context, string) (payouts.Payout, error) {
	return payouts.Payout{}, nil
}
func (f *fakePayouts) Refresh(context.Context, string) (payouts.Payout, error) {
	f.refreshCalls++
	return payouts.Payout{}, nil
}
func (f *fakePayouts) ByProviderReference(context.Context, string) (payouts.Payout, error) {
	return payouts.Payout{}, payouts.ErrNotFound
}

func signedCallbackRequest(t *testing.T, url, secret, body string) *http.Request {
	t.Helper()
	timestamp := strconv.FormatInt(time.Now().UTC().Unix(), 10)
	signature := events.SignWebhook(secret, timestamp, body)
	req, err := http.NewRequest(http.MethodPost, url, strings.NewReader(body))
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	req.Header.Set("X-Webhook-Timestamp", timestamp)
	req.Header.Set("X-Webhook-Signature", signature)
	return req
}

func TestTreasuryCallbackVerifiesDedupesAndApplies(t *testing.T) {
	db := database.NewWithDSN(testutil.StartPostgres(t))
	t.Cleanup(func() { _ = db.Close() })
	if err := database.RunMigrations(context.Background(), db, "../../migrations"); err != nil {
		t.Fatalf("migrations: %v", err)
	}
	treasury := &fakeTreasury{}
	s := &Server{treasury: treasury, db: db}
	s.callbacks.TreasurySecret = "callback-secret"
	server := httptest.NewServer(s.Routes())
	defer server.Close()

	body := `{"provider_reference":"pref-known","status":"CONFIRMED"}`
	do := func() *http.Response {
		resp, err := http.DefaultClient.Do(signedCallbackRequest(t, server.URL+"/api/v1/callbacks/treasury", "callback-secret", body))
		if err != nil {
			t.Fatalf("callback: %v", err)
		}
		return resp
	}

	resp := do()
	if resp.StatusCode != 200 {
		raw, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		t.Fatalf("status = %d body %s", resp.StatusCode, raw)
	}
	resp.Body.Close()
	if treasury.refreshCalls != 1 {
		t.Fatalf("refresh calls = %d, want 1", treasury.refreshCalls)
	}

	// replay with the identical signature: acknowledged but not re-applied
	resp = do()
	if resp.StatusCode != 200 {
		t.Fatalf("replay status = %d, want 200", resp.StatusCode)
	}
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if !strings.Contains(string(raw), "duplicate") {
		t.Fatalf("replay body = %s, want duplicate acknowledgement", raw)
	}
	if treasury.refreshCalls != 1 {
		t.Fatalf("replay re-applied the callback — refresh calls = %d", treasury.refreshCalls)
	}
}

func TestCallbackRejectsBadSignatureAndUnknownReferencesIgnored(t *testing.T) {
	db := database.NewWithDSN(testutil.StartPostgres(t))
	t.Cleanup(func() { _ = db.Close() })
	if err := database.RunMigrations(context.Background(), db, "../../migrations"); err != nil {
		t.Fatalf("migrations: %v", err)
	}
	treasury := &fakeTreasury{}
	s := &Server{treasury: treasury, db: db}
	s.callbacks.TreasurySecret = "callback-secret"
	server := httptest.NewServer(s.Routes())
	defer server.Close()

	// unsigned garbage gets 401, never reaches the service
	resp, err := http.Post(server.URL+"/api/v1/callbacks/treasury", "application/json", strings.NewReader(`{"provider_reference":"pref-known"}`))
	if err != nil {
		t.Fatalf("post: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unsigned callback status = %d, want 401", resp.StatusCode)
	}
	if treasury.refreshCalls != 0 {
		t.Fatal("unsigned callback reached the service")
	}

	// correctly-signed but unknown reference: 200 ignored, no error loop
	body := `{"provider_reference":"pref-unknown"}`
	resp, err2 := http.DefaultClient.Do(signedCallbackRequest(t, server.URL+"/api/v1/callbacks/treasury", "callback-secret", body))
	if err2 != nil {
		t.Fatalf("post: %v", err2)
	}
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || !strings.Contains(string(raw), "ignored") {
		t.Fatalf("unknown reference: status %d body %s", resp.StatusCode, raw)
	}
}
