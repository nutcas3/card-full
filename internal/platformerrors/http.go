package platformerrors

import (
	"log/slog"
	"net/http"

	"full_card/internal/platformhttp"
)

// StatusFor maps kinds to status codes — the single authoritative table. The
// presentation layer owns this decision; domain code never thinks in HTTP.
func StatusFor(kind Kind) int {
	switch kind {
	case KindNotFound:
		return http.StatusNotFound
	case KindInvalid:
		return http.StatusUnprocessableEntity
	case KindConflict:
		return http.StatusConflict
	case KindUnauthenticated:
		return http.StatusUnauthorized
	case KindForbidden:
		return http.StatusForbidden
	case KindRateLimited:
		return http.StatusTooManyRequests
	case KindUnavailable:
		return http.StatusServiceUnavailable
	}
	return http.StatusInternalServerError
}

// clientMessage is what the caller is allowed to know. Registered sentinels
// speak for themselves — they are part of the API contract. Anything
// unregistered that is classified internal gets the generic message: the
// root cause stays in server logs, never in the response.
func clientMessage(err error) string {
	if KindOf(err) == KindInternal {
		return "internal error"
	}
	return rootCause(err).Error()
}

// WriteHTTP is the single error boundary for the API. It decides status,
// machine code, and client-safe message; logs the full diagnostic form
// server-side; and guarantees internal detail never crosses the wire.
// Handlers stop writing per-module switch statements — they pass the error
// and the architecture does the rest.
func WriteHTTP(w http.ResponseWriter, r *http.Request, err error) {
	if err == nil {
		return
	}
	kind := KindOf(err)
	status := StatusFor(kind)
	if status >= 500 {
		slog.Error("request failed",
			"method", r.Method,
			"path", r.URL.Path,
			"status", status,
			"error", LogValue(err),
		)
	} else {
		slog.Info("request rejected",
			"method", r.Method,
			"path", r.URL.Path,
			"status", status,
			"error", LogValue(err),
		)
	}
	platformhttp.WriteErrorCode(w, status, ClientCode(err), clientMessage(err), nil)
}
