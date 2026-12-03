package server

import (
	"net/http"
	"strings"

	"full_card/internal/authz"
	"full_card/internal/platformhttp"
)

// routePermissions is the central authorization policy: every /api route
// maps to exactly one RBAC permission. The table is deliberately explicit
// and declarative so access review is a single-file audit. Anything under
// /api not listed here is forbidden by default — new endpoints must declare
// their permission consciously rather than inheriting access accidentally.
var routePermissions = map[string]authz.Permission{
	// cardholders and issuing
	"POST /api/v1/parties":                     authz.PermissionCardholderWrite,
	"POST /api/v1/cards":                       authz.PermissionIssuingWrite,
	"PATCH /api/v1/cards/{id}/controls":        authz.PermissionIssuingWrite,
	"POST /api/v1/issuing/cards/{id}/freeze":   authz.PermissionIssuingWrite,
	"POST /api/v1/issuing/cards/{id}/unfreeze": authz.PermissionIssuingWrite,
	"GET /api/v1/issuing/authorizations/{id}":  authz.PermissionIssuingRead,
	// acquiring
	"POST /api/v1/merchants":                             authz.PermissionAcquiringWrite,
	"POST /api/v1/merchants/{id}/activate":               authz.PermissionAcquiringWrite,
	"POST /api/v1/merchants/{id}/suspend":                authz.PermissionAcquiringWrite,
	"POST /api/v1/merchants/{id}/fee-schedules":          authz.PermissionAcquiringWrite,
	"POST /api/v1/acquiring/authorizations":              authz.PermissionAcquiringWrite,
	"POST /api/v1/acquiring/authorizations/{id}/capture": authz.PermissionAcquiringWrite,
	"POST /api/v1/acquiring/authorizations/{id}/reverse": authz.PermissionAcquiringWrite,
	"POST /api/v1/acquiring/refunds":                     authz.PermissionAcquiringWrite,
	"GET /api/v1/acquiring/transactions/{id}":            authz.PermissionAcquiringRead,
	// tax
	"GET /api/v1/tax/packages":              authz.PermissionTaxRead,
	"GET /api/v1/tax/liabilities":           authz.PermissionTaxRead,
	"POST /api/v1/tax/calculations/preview": authz.PermissionTaxRead,
	"POST /api/v1/tax/packages/reload":      authz.PermissionTaxAdmin,
	// invoicing
	"POST /api/v1/invoices":                   authz.PermissionInvoicingWrite,
	"POST /api/v1/invoices/{id}/finalize":     authz.PermissionInvoicingWrite,
	"POST /api/v1/invoices/{id}/submit":       authz.PermissionInvoicingWrite,
	"POST /api/v1/invoices/{id}/credit-notes": authz.PermissionInvoicingWrite,
	"GET /api/v1/invoices/{id}":               authz.PermissionInvoicingRead,
	// payouts and settlement
	"POST /api/v1/payouts":                  authz.PermissionPayoutWrite,
	"POST /api/v1/payouts/{id}/refresh":     authz.PermissionPayoutWrite,
	"GET /api/v1/payouts/{id}":              authz.PermissionLedgerRead,
	"POST /api/v1/settlements/generate":     authz.PermissionSettlementWrite,
	"POST /api/v1/settlements/{id}/refresh": authz.PermissionSettlementWrite,
	"GET /api/v1/settlements/{id}":          authz.PermissionLedgerRead,
	"GET /api/v1/merchants/{id}/position":   authz.PermissionLedgerRead,
	// reconciliation
	"POST /api/v1/reconciliation/runs":                authz.PermissionReconciliationWrite,
	"POST /api/v1/reconciliation/evidence":            authz.PermissionReconciliationWrite,
	"POST /api/v1/reconciliation/breaks/{id}/resolve": authz.PermissionReconciliationWrite,
	"GET /api/v1/reconciliation/runs/{id}":            authz.PermissionLedgerRead,
	"GET /api/v1/reconciliation/runs/{id}/breaks":     authz.PermissionLedgerRead,
	// ledger reads
	"GET /api/v1/ledger/accounts/{id}": authz.PermissionLedgerRead,
	"GET /api/v1/ledger/journals/{id}": authz.PermissionLedgerRead,
	// fx and treasury
	"POST /api/v1/fx/quotes":                       authz.PermissionFxWrite,
	"POST /api/v1/fx/conversions":                  authz.PermissionFxWrite,
	"POST /api/v1/treasury/transfers":              authz.PermissionTreasuryWrite,
	"POST /api/v1/treasury/transfers/{id}/refresh": authz.PermissionTreasuryWrite,
	"GET /api/v1/treasury/transfers/{id}":          authz.PermissionTreasuryRead,
	"GET /api/v1/treasury/platform-position":       authz.PermissionTreasuryRead,
}

// authorize enforces the central policy. When the server has no
// authenticator configured (explicit dev mode), requests pass through —
// production wiring always configures one.
func (s *Server) authorize(next http.Handler) http.Handler {
	if s.authenticator == nil {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/api/") {
			next.ServeHTTP(w, r) // health/readiness/root stay unauthenticated
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/v1/callbacks/") {
			// provider callbacks authenticate by HMAC signature at the
			// endpoint, not by API key — there is no principal to resolve.
			// Signature verification, freshness and replay dedupe are the
			// access control; see callbacks_routes.go.
			next.ServeHTTP(w, r)
			return
		}
		permission, matched := permissionFor(r.Method, r.URL.Path)
		if !matched {
			platformhttp.WriteError(w, http.StatusForbidden, "route has no declared permission", nil)
			return
		}
		platformhttp.RequireAuth(s.authenticator, platformhttp.RequirePermission(permission, next)).ServeHTTP(w, r)
	})
}

// permissionFor matches the request against declared patterns; `{...}`
// segments match exactly one path segment, mirroring ServeMux semantics.
func permissionFor(method, path string) (authz.Permission, bool) {
	for pattern, permission := range routePermissions {
		patternMethod, patternPath, _ := strings.Cut(pattern, " ")
		if patternMethod != method {
			continue
		}
		if pathMatches(patternPath, path) {
			return permission, true
		}
	}
	return "", false
}

func pathMatches(pattern, path string) bool {
	patternParts := strings.Split(strings.Trim(pattern, "/"), "/")
	pathParts := strings.Split(strings.Trim(path, "/"), "/")
	if len(patternParts) != len(pathParts) {
		return false
	}
	for index, part := range patternParts {
		if strings.HasPrefix(part, "{") && strings.HasSuffix(part, "}") {
			if pathParts[index] == "" {
				return false
			}
			continue
		}
		if part != pathParts[index] {
			return false
		}
	}
	return true
}
