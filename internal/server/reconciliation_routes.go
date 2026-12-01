package server

import (
	"net/http"

	"full_card/internal/platformhttp"
)

func (s *Server) reconciliationRoute(mux *http.ServeMux) {
	mux.Handle("POST /api/v1/reconciliation/runs", idempotentNotImplemented("reconciliation run creation"))
	mux.Handle("GET /api/v1/reconciliation/breaks", platformhttp.NotImplemented("reconciliation break listing"))
	mux.Handle("POST /api/v1/reconciliation/breaks/{id}/resolve", idempotentNotImplemented("reconciliation break resolution"))
}
