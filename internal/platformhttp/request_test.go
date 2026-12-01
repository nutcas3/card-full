package platformhttp

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type decodeTestRequest struct {
	Name string `json:"name"`
}

func (r *decodeTestRequest) Validate() error {
	if r.Name == "" {
		return errors.New("name is required")
	}
	return nil
}

func newJSONRequest(body string) (*httptest.ResponseRecorder, *http.Request) {
	request := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	return httptest.NewRecorder(), request
}

func TestDecodeJSONValidatesRequest(t *testing.T) {
	recorder, request := newJSONRequest(`{"name":"full-card"}`)
	var body decodeTestRequest
	if err := DecodeJSON(recorder, request, &body); err != nil {
		t.Fatalf("expected valid request, got %v", err)
	}
}

func TestDecodeJSONRejectsUnknownFields(t *testing.T) {
	recorder, request := newJSONRequest(`{"name":"full-card","unexpected":true}`)
	var body decodeTestRequest
	err := DecodeJSON(recorder, request, &body)
	assertRequestError(t, err, http.StatusBadRequest, "invalid_json")
}

func TestDecodeJSONRejectsValidationFailure(t *testing.T) {
	recorder, request := newJSONRequest(`{"name":""}`)
	var body decodeTestRequest
	err := DecodeJSON(recorder, request, &body)
	assertRequestError(t, err, http.StatusUnprocessableEntity, "validation_failed")
}

func TestDecodeJSONRequiresJSONContentType(t *testing.T) {
	request := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"name":"full-card"}`))
	var body decodeTestRequest
	err := DecodeJSON(httptest.NewRecorder(), request, &body)
	assertRequestError(t, err, http.StatusUnsupportedMediaType, "unsupported_media_type")
}

func TestDecodeJSONRejectsMultipleDocuments(t *testing.T) {
	recorder, request := newJSONRequest(`{"name":"one"} {"name":"two"}`)
	var body decodeTestRequest
	err := DecodeJSON(recorder, request, &body)
	assertRequestError(t, err, http.StatusBadRequest, "invalid_json")
}

func assertRequestError(t *testing.T, err error, status int, code string) {
	t.Helper()
	var requestErr *RequestError
	if !errors.As(err, &requestErr) {
		t.Fatalf("expected RequestError, got %v", err)
	}
	if requestErr.Status != status || requestErr.Code != code {
		t.Fatalf("expected status/code %d/%s, got %d/%s", status, code, requestErr.Status, requestErr.Code)
	}
}
