package platformhttp

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strings"
)

const DefaultMaxJSONBodyBytes int64 = 1 << 20

type RequestError struct {
	Status  int
	Code    string
	Message string
	Details any
}

func (e *RequestError) Error() string {
	return e.Message
}

func WriteRequestError(w http.ResponseWriter, err error) {
	var requestErr *RequestError
	if errors.As(err, &requestErr) {
		WriteErrorCode(w, requestErr.Status, requestErr.Code, requestErr.Message, requestErr.Details)
		return
	}
	WriteError(w, http.StatusInternalServerError, "internal server error", nil)
}

type Validator interface {
	Validate() error
}

func DecodeJSON(w http.ResponseWriter, r *http.Request, destination any) error {
	return DecodeJSONLimit(w, r, destination, DefaultMaxJSONBodyBytes)
}

func DecodeJSONLimit(w http.ResponseWriter, r *http.Request, destination any, maxBytes int64) error {
	if destination == nil {
		return fmt.Errorf("json decode destination is nil")
	}
	if r.Body == nil {
		return &RequestError{Status: http.StatusBadRequest, Code: "missing_body", Message: "request body is required"}
	}

	contentType := strings.TrimSpace(r.Header.Get("Content-Type"))
	if contentType == "" {
		return &RequestError{Status: http.StatusUnsupportedMediaType, Code: "unsupported_media_type", Message: "Content-Type must be application/json"}
	}
	mediaType, _, err := mime.ParseMediaType(contentType)
	if err != nil || mediaType != "application/json" {
		return &RequestError{Status: http.StatusUnsupportedMediaType, Code: "unsupported_media_type", Message: "Content-Type must be application/json"}
	}

	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBytes))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(destination); err != nil {
		if errors.Is(err, io.EOF) {
			return &RequestError{Status: http.StatusBadRequest, Code: "missing_body", Message: "request body is required"}
		}
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			return &RequestError{Status: http.StatusRequestEntityTooLarge, Code: "payload_too_large", Message: "request body exceeds size limit"}
		}
		return &RequestError{Status: http.StatusBadRequest, Code: "invalid_json", Message: "request body is not valid JSON", Details: err.Error()}
	}

	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		return &RequestError{Status: http.StatusBadRequest, Code: "invalid_json", Message: "request body must contain a single JSON document"}
	}

	if validator, ok := destination.(Validator); ok {
		if err := validator.Validate(); err != nil {
			return &RequestError{Status: http.StatusUnprocessableEntity, Code: "validation_failed", Message: "request validation failed", Details: err.Error()}
		}
	}
	return nil
}
