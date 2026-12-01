package server

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestHandler(t *testing.T) {
	s := &Server{}
	server := httptest.NewServer(http.HandlerFunc(s.HelloWorldHandler))
	defer server.Close()
	resp, err := http.Get(server.URL)
	if err != nil {
		t.Fatalf("error making request to server. Err: %v", err)
	}
	defer resp.Body.Close()
	// Assertions
	if resp.StatusCode != http.StatusOK {
		t.Errorf("expected status OK; got %v", resp.Status)
	}
	expected := "{\"message\":\"Hello World\"}"
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("error reading response body. Err: %v", err)
	}
	if expected != string(body) {
		t.Errorf("expected response body to be %v; got %v", expected, string(body))
	}
}

func TestPlaceholderRouteReturnsNotImplemented(t *testing.T) {
	s := &Server{}
	server := httptest.NewServer(s.Routes())
	defer server.Close()

	req, err := http.NewRequest(http.MethodPost, server.URL+"/api/v1/tax/calculations/preview", nil)
	if err != nil {
		t.Fatalf("create request: %v", err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("perform request: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusNotImplemented {
		t.Fatalf("expected status 501, got %d", resp.StatusCode)
	}
}

func TestFinancialMutationRequiresIdempotencyKey(t *testing.T) {
	s := &Server{}
	server := httptest.NewServer(s.Routes())
	defer server.Close()

	resp, err := http.Post(server.URL+"/api/v1/acquiring/authorizations", "application/json", nil)
	if err != nil {
		t.Fatalf("perform request: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected status 400 without idempotency key, got %d", resp.StatusCode)
	}
}

func TestFinancialMutationAcceptsValidIdempotencyKey(t *testing.T) {
	s := &Server{}
	server := httptest.NewServer(s.Routes())
	defer server.Close()

	req, err := http.NewRequest(http.MethodPost, server.URL+"/api/v1/acquiring/authorizations", nil)
	if err != nil {
		t.Fatalf("create request: %v", err)
	}
	req.Header.Set("Idempotency-Key", "019b32a1-4767-7000-8000-000000000001")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("perform request: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNotImplemented {
		t.Fatalf("expected status 501 with valid idempotency key, got %d", resp.StatusCode)
	}
}

func TestFinancialLookupDoesNotRequireIdempotencyKey(t *testing.T) {
	s := &Server{}
	server := httptest.NewServer(s.Routes())
	defer server.Close()

	resp, err := http.Get(server.URL + "/api/v1/acquiring/transactions/019b32a1-4767-7000-8000-000000000001")
	if err != nil {
		t.Fatalf("perform request: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNotImplemented {
		t.Fatalf("expected status 501, got %d", resp.StatusCode)
	}
}

func TestHealthIsLivenessAndDoesNotRequireDatabase(t *testing.T) {
	s := &Server{}
	server := httptest.NewServer(s.Routes())
	defer server.Close()

	resp, err := http.Get(server.URL + "/health")
	if err != nil {
		t.Fatalf("perform request: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected status 200, got %d", resp.StatusCode)
	}
}

func TestReadinessRequiresDatabaseDependency(t *testing.T) {
	s := &Server{}
	server := httptest.NewServer(s.Routes())
	defer server.Close()

	resp, err := http.Get(server.URL + "/ready")
	if err != nil {
		t.Fatalf("perform request: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("expected status 503, got %d", resp.StatusCode)
	}
}
