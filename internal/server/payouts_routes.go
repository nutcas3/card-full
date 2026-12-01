package server

import (
	"net/http"

	"full_card/internal/platformhttp"
)

func (s *Server) payoutsRoute(mux *http.ServeMux) {
	mux.Handle("POST /api/v1/payouts", idempotentNotImplemented("payout creation"))
	mux.Handle("GET /api/v1/payouts/{id}", platformhttp.NotImplemented("payout lookup"))
	mux.Handle("POST /api/v1/payouts/{id}/cancel", idempotentNotImplemented("payout cancellation"))
}
