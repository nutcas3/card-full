package platformhttp

import (
	"context"
	"net/http"
	"strings"

	"github.com/google/uuid"
)

const IdempotencyKeyHeader = "Idempotency-Key"

type idempotencyKeyContextKey struct{}

func RequireIdempotencyKey(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := strings.TrimSpace(r.Header.Get(IdempotencyKeyHeader))
		if key == "" {
			WriteErrorCode(w, http.StatusBadRequest, "missing_idempotency_key", "Idempotency-Key header is required", nil)
			return
		}
		if _, err := uuid.Parse(key); err != nil {
			WriteErrorCode(w, http.StatusBadRequest, "invalid_idempotency_key", "Idempotency-Key must be a UUID", nil)
			return
		}
		ctx := context.WithValue(r.Context(), idempotencyKeyContextKey{}, key)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func IdempotencyKeyFromContext(ctx context.Context) string {
	if key, ok := ctx.Value(idempotencyKeyContextKey{}).(string); ok {
		return key
	}
	return ""
}
