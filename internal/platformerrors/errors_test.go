package platformerrors_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"full_card/internal/platformerrors"
)

var (
	errPersistenceNotFound = errors.New("record not found")
	errPaymentDeclined     = errors.New("payment declined")
)

func init() {
	platformerrors.Register(errPersistenceNotFound, platformerrors.KindNotFound, "record_not_found")
	platformerrors.Register(errPaymentDeclined, platformerrors.KindInvalid, "payment_declined")
}

// persistence layer: returns bare sentinels, minimal shaping
func queryUser(id string) error {
	return errPersistenceNotFound
}

// business layer: shapes once at the boundary
func createUserOrder(userID string) error {
	if err := queryUser(userID); err != nil {
		return platformerrors.E("persistence.CreateUserOrder", err)
	}
	return nil
}

// presentation-facing service: shapes once more
func placeOrder(userID string) error {
	if err := createUserOrder(userID); err != nil {
		return platformerrors.E("orders.Create", err)
	}
	return nil
}

func TestErrorPathIsBoundedNotStacked(t *testing.T) {
	err := placeOrder("user-1")
	rendered := err.Error()
	// the talk's nightmare: "internal server error: failed to create user:
	// user creation process encountered: failed to query user: record not found"
	// — every layer repeating prose. Instead: one op path, one root cause.
	if strings.Contains(rendered, "failed to") || strings.Count(rendered, "record not found") != 1 {
		t.Fatalf("stacked verbosity: %q", rendered)
	}
	want := "orders.Create > persistence.CreateUserOrder: record not found"
	if rendered != want {
		t.Fatalf("rendered = %q, want %q", rendered, want)
	}
}

func TestKindFlowsUpFromSentinel(t *testing.T) {
	err := placeOrder("user-1")
	if platformerrors.KindOf(err) != platformerrors.KindNotFound {
		t.Fatalf("kind = %s, want not_found inherited through layers", platformerrors.KindOf(err))
	}
}

func TestSentinelIdentitySurvivesShaping(t *testing.T) {
	err := placeOrder("user-1")
	if !errors.Is(err, errPersistenceNotFound) {
		t.Fatal("errors.Is must still match the sentinel through the op path")
	}
}

func TestLayerTranslationOverridesKind(t *testing.T) {
	// the outermost shape is authoritative: when a business layer decides a
	// payment decline means conflict to ITS callers, that interpretation wins.
	// layers interpret errors — they don't merely pass them along.
	inner := platformerrors.E("payments.Initiate", errPaymentDeclined)
	translated := platformerrors.EKind("orders.Checkout", platformerrors.KindConflict, inner)
	if platformerrors.KindOf(translated) != platformerrors.KindConflict {
		t.Fatalf("kind = %s, want translated conflict", platformerrors.KindOf(translated))
	}
	// plain E inherits rather than overriding
	inherited := platformerrors.E("orders.Checkout", inner)
	if platformerrors.KindOf(inherited) != platformerrors.KindInvalid {
		t.Fatalf("kind = %s, want inherited invalid", platformerrors.KindOf(inherited))
	}
	// and errors.Is still reaches the root sentinel either way
	if !errors.Is(translated, errPaymentDeclined) {
		t.Fatal("sentinel identity lost through translation")
	}
}

func TestUnregisteredErrorIsInternal(t *testing.T) {
	err := platformerrors.E("op", fmt.Errorf("sqlstate connection reset"))
	if platformerrors.KindOf(err) != platformerrors.KindInternal {
		t.Fatalf("kind = %s", platformerrors.KindOf(err))
	}
}

func TestHTTPBoundaryMapsKindToStatus(t *testing.T) {
	cases := []struct {
		name       string
		err        error
		wantStatus int
		wantCode   string
	}{
		{"not found", placeOrder("x"), http.StatusNotFound, "record_not_found"},
		{"unregistered internal", platformerrors.E("op", fmt.Errorf("db exploded")), http.StatusInternalServerError, "internal"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			request := httptest.NewRequest("POST", "/api/v1/orders", nil)
			platformerrors.WriteHTTP(recorder, request, tc.err)
			if recorder.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d", recorder.Code, tc.wantStatus)
			}
			var body map[string]map[string]any
			if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
				t.Fatalf("body not json: %v", err)
			}
			if body["error"]["code"] != tc.wantCode {
				t.Fatalf("code = %v, want %s", body["error"]["code"], tc.wantCode)
			}
		})
	}
}

func TestInternalErrorNeverLeaksDetail(t *testing.T) {
	err := platformerrors.E("orders.Create", fmt.Errorf("sqlstate 40P01 deadlock in pg_internal_node_42"))
	recorder := httptest.NewRecorder()
	platformerrors.WriteHTTP(recorder, httptest.NewRequest("POST", "/x", nil), err)
	body := recorder.Body.String()
	if strings.Contains(body, "sqlstate") || strings.Contains(body, "deadlock") || strings.Contains(body, "pg_internal") {
		t.Fatalf("internal detail leaked to client: %s", body)
	}
	if !strings.Contains(body, "internal error") {
		t.Fatalf("expected generic message, got %s", body)
	}
}

func TestRegisteredSentinelMessageReachesClient(t *testing.T) {
	recorder := httptest.NewRecorder()
	platformerrors.WriteHTTP(recorder, httptest.NewRequest("GET", "/x", nil), placeOrder("u"))
	if !strings.Contains(recorder.Body.String(), "record not found") {
		t.Fatalf("registered sentinel message should reach client: %s", recorder.Body.String())
	}
}

func TestNilErrorWritesNothing(t *testing.T) {
	recorder := httptest.NewRecorder()
	platformerrors.WriteHTTP(recorder, httptest.NewRequest("GET", "/x", nil), nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("nil error wrote status %d", recorder.Code)
	}
}
