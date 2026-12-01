package platformhttp

import (
	"net/http"
	"strconv"
	"strings"
)

const (
	DefaultCursorLimit = 50
	MaxCursorLimit     = 200
)

type CursorParams struct {
	Cursor string `json:"cursor,omitempty"`
	Limit  int    `json:"limit"`
}

type CursorPage[T any] struct {
	Items      []T    `json:"items"`
	NextCursor string `json:"next_cursor,omitempty"`
	HasMore    bool   `json:"has_more"`
}

func ParseCursorParams(r *http.Request) (CursorParams, error) {
	params := CursorParams{
		Cursor: strings.TrimSpace(r.URL.Query().Get("cursor")),
		Limit:  DefaultCursorLimit,
	}

	rawLimit := strings.TrimSpace(r.URL.Query().Get("limit"))
	if rawLimit == "" {
		return params, nil
	}
	limit, err := strconv.Atoi(rawLimit)
	if err != nil || limit <= 0 {
		return CursorParams{}, &RequestError{Status: http.StatusBadRequest, Code: "invalid_pagination", Message: "limit must be a positive integer"}
	}
	if limit > MaxCursorLimit {
		return CursorParams{}, &RequestError{Status: http.StatusBadRequest, Code: "invalid_pagination", Message: "limit exceeds maximum", Details: MaxCursorLimit}
	}
	params.Limit = limit
	return params, nil
}
