package platformhttp

import (
	"context"
	"net/http"
	"strings"

	"full_card/internal/authn"
	"full_card/internal/authz"
)

type principalContextKey struct{}

// RequireAuth authenticates the Bearer credential and places the principal
// in the request context. Unauthenticated requests are rejected uniformly —
// 401 without revealing whether the credential was unknown, expired, or
// revoked.
func RequireAuth(authenticator authn.Authenticator, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		credential := bearerToken(r)
		principal, err := authenticator.Authenticate(r.Context(), credential)
		if err != nil {
			WriteError(w, http.StatusUnauthorized, "authentication required", nil)
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), principalContextKey{}, principal)))
	})
}

// RequirePermission enforces RBAC on an authenticated principal. It must sit
// inside RequireAuth; requests reaching it without a principal are denied
// rather than silently allowed.
func RequirePermission(permission authz.Permission, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		principal, ok := PrincipalFromContext(r.Context())
		if !ok {
			WriteError(w, http.StatusUnauthorized, "authentication required", nil)
			return
		}
		if !authz.HasAnyPermission(principal.Roles, permission) {
			WriteError(w, http.StatusForbidden, "insufficient permissions", nil)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func PrincipalFromContext(ctx context.Context) (authn.Principal, bool) {
	principal, ok := ctx.Value(principalContextKey{}).(authn.Principal)
	return principal, ok
}

func bearerToken(r *http.Request) string {
	header := r.Header.Get("Authorization")
	if !strings.HasPrefix(header, "Bearer ") {
		return ""
	}
	return strings.TrimSpace(strings.TrimPrefix(header, "Bearer "))
}
