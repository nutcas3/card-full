package platformhttp

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestParseCursorParamsDefaults(t *testing.T) {
	params, err := ParseCursorParams(httptest.NewRequest(http.MethodGet, "/items", nil))
	if err != nil {
		t.Fatalf("expected defaults, got %v", err)
	}
	if params.Limit != DefaultCursorLimit {
		t.Fatalf("expected default limit %d, got %d", DefaultCursorLimit, params.Limit)
	}
}

func TestParseCursorParamsAcceptsCursorAndLimit(t *testing.T) {
	params, err := ParseCursorParams(httptest.NewRequest(http.MethodGet, "/items?cursor=abc&limit=25", nil))
	if err != nil {
		t.Fatalf("expected valid params, got %v", err)
	}
	if params.Cursor != "abc" || params.Limit != 25 {
		t.Fatalf("unexpected params: %+v", params)
	}
}

func TestParseCursorParamsRejectsInvalidLimit(t *testing.T) {
	_, err := ParseCursorParams(httptest.NewRequest(http.MethodGet, "/items?limit=0", nil))
	assertRequestError(t, err, http.StatusBadRequest, "invalid_pagination")
}

func TestParseCursorParamsRejectsExcessiveLimit(t *testing.T) {
	_, err := ParseCursorParams(httptest.NewRequest(http.MethodGet, "/items?limit=201", nil))
	assertRequestError(t, err, http.StatusBadRequest, "invalid_pagination")
}
