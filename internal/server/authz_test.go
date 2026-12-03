package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"full_card/internal/authn"
)

func TestPermissionMatching(t *testing.T) {
	cases := []struct {
		method, path string
		wantFound    bool
	}{
		{"POST", "/api/v1/payouts", true},
		{"GET", "/api/v1/payouts/some-uuid", true},
		{"POST", "/api/v1/acquiring/authorizations/abc/capture", true},
		{"GET", "/api/v1/tax/liabilities", true},
		{"DELETE", "/api/v1/payouts", false}, // undeclared method
		{"GET", "/api/v1/unknown", false},
		{"GET", "/api/v1/payouts/", false}, // trailing empty segment
	}
	for _, tc := range cases {
		_, found := permissionFor(tc.method, tc.path)
		if found != tc.wantFound {
			t.Errorf("%s %s: found = %v, want %v", tc.method, tc.path, found, tc.wantFound)
		}
	}
}

func authzTestServer() http.Handler {
	authenticator := authn.StaticAuthenticator{Credentials: map[string]authn.Principal{
		"ops-key":     {KeyID: "1", Name: "ops", Roles: []string{"operations"}},
		"finance-key": {KeyID: "2", Name: "finance", Roles: []string{"finance"}},
		"admin-key":   {KeyID: "3", Name: "admin", Roles: []string{"admin"}},
	}}
	server := &Server{authenticator: authenticator}
	return server.Routes()
}

func exercise(t *testing.T, handler http.Handler, method, path, key string, body string) int {
	t.Helper()
	var reader *strings.Reader
	if body == "" {
		reader = strings.NewReader("")
	} else {
		reader = strings.NewReader(body)
	}
	request := httptest.NewRequest(method, path, reader)
	if key != "" {
		request.Header.Set("Authorization", "Bearer "+key)
	}
	request.Header.Set("Idempotency-Key", "018f3c2e-7d4b-7c8a-9f1e-2b3c4d5e6f7a")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response.Code
}

func TestUnauthenticatedRequestsAreRejected(t *testing.T) {
	handler := authzTestServer()
	if code := exercise(t, handler, "POST", "/api/v1/payouts", "", "{}"); code != http.StatusUnauthorized {
		t.Fatalf("code = %d, want 401 without credentials", code)
	}
	if code := exercise(t, handler, "POST", "/api/v1/payouts", "wrong-key", "{}"); code != http.StatusUnauthorized {
		t.Fatalf("code = %d, want 401 for unknown key", code)
	}
}

func TestHealthEndpointsStayOpen(t *testing.T) {
	handler := authzTestServer()
	if code := exercise(t, handler, "GET", "/health", "", ""); code == http.StatusUnauthorized {
		t.Fatal("health endpoint must not require authentication")
	}
}

func TestForbiddenWithoutPermission(t *testing.T) {
	handler := authzTestServer()
	// operations role has no payout:write permission
	if code := exercise(t, handler, "POST", "/api/v1/payouts", "ops-key", "{}"); code != http.StatusForbidden {
		t.Fatalf("code = %d, want 403 for operations creating payout", code)
	}
}

func TestPermissionGrantsReachHandler(t *testing.T) {
	handler := authzTestServer()
	// finance has payout:write; payout service is unconfigured so the handler
	// itself must answer 501 — reaching it proves authz passed.
	if code := exercise(t, handler, "POST", "/api/v1/payouts", "finance-key", "{}"); code != http.StatusNotImplemented {
		t.Fatalf("code = %d, want 501 (handler reached) for finance payout", code)
	}
	// admin wildcard reaches everything
	if code := exercise(t, handler, "POST", "/api/v1/payouts", "admin-key", "{}"); code != http.StatusNotImplemented {
		t.Fatalf("code = %d, want 501 for admin payout", code)
	}
}

func TestUndeclaredApiRouteIsForbidden(t *testing.T) {
	handler := authzTestServer()
	if code := exercise(t, handler, "DELETE", "/api/v1/payouts", "admin-key", ""); code != http.StatusForbidden {
		t.Fatalf("code = %d, want 403 for undeclared route even for admin", code)
	}
}

func TestErrorShapeIsJSON(t *testing.T) {
	handler := authzTestServer()
	request := httptest.NewRequest("POST", "/api/v1/payouts", strings.NewReader("{}"))
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	var body map[string]any
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatalf("error response is not JSON: %v", err)
	}
	if _, ok := body["error"]; !ok {
		t.Fatalf("error body missing error field: %v", body)
	}
	fmt.Sscan("") // keep fmt import stable if assertions change
}
