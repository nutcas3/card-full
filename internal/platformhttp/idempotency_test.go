package platformhttp

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRequireIdempotencyKeyRejectsMissingKey(t *testing.T) {
	handler := RequireIdempotencyKey(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))

	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/", nil))

	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("expected status 400, got %d", recorder.Code)
	}
}

func TestRequireIdempotencyKeyRejectsInvalidKey(t *testing.T) {
	handler := RequireIdempotencyKey(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))

	request := httptest.NewRequest(http.MethodPost, "/", nil)
	request.Header.Set(IdempotencyKeyHeader, "not-a-uuid")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("expected status 400, got %d", recorder.Code)
	}
}

func TestRequireIdempotencyKeyPropagatesValidKey(t *testing.T) {
	key := "019b32a1-4767-7000-8000-000000000001"
	var contextKey string
	handler := RequireIdempotencyKey(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		contextKey = IdempotencyKeyFromContext(r.Context())
		w.WriteHeader(http.StatusNoContent)
	}))

	request := httptest.NewRequest(http.MethodPost, "/", nil)
	request.Header.Set(IdempotencyKeyHeader, key)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusNoContent {
		t.Fatalf("expected status 204, got %d", recorder.Code)
	}
	if contextKey != key {
		t.Fatalf("expected context key %q, got %q", key, contextKey)
	}
}
