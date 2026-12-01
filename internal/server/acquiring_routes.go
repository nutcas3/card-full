package server

import (
	"net/http"

	"full_card/internal/platformhttp"
)

func (s *Server) acquiringRoute(mux *http.ServeMux) {
	mux.Handle("POST /api/v1/acquiring/authorizations", idempotentNotImplemented("acquiring authorization"))
	mux.Handle("POST /api/v1/acquiring/authorizations/{id}/capture", idempotentNotImplemented("acquiring capture"))
	mux.Handle("POST /api/v1/acquiring/authorizations/{id}/reverse", idempotentNotImplemented("acquiring reversal"))
	mux.Handle("POST /api/v1/acquiring/refunds", idempotentNotImplemented("acquiring refund"))
	mux.Handle("GET /api/v1/acquiring/transactions/{id}", platformhttp.NotImplemented("acquiring transaction lookup"))
}
