package platformhttp

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestNotImplemented(t *testing.T) {
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/api/v1/test", nil)

	NotImplemented("test feature").ServeHTTP(recorder, request)

	if recorder.Code != http.StatusNotImplemented {
		t.Fatalf("expected status 501, got %d", recorder.Code)
	}
	expected := `{"error":"test feature is not implemented yet"}`
	if recorder.Body.String() != expected {
		t.Fatalf("expected body %s, got %s", expected, recorder.Body.String())
	}
}
