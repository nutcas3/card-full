package server

import (
	"net/http"

	"full_card/internal/payouts"
	"full_card/internal/platformerrors"
	"full_card/internal/platformhttp"
)

func (s *Server) payoutsRoute(mux *http.ServeMux) {
	mux.Handle("POST /api/v1/payouts", platformhttp.RequireIdempotencyKey(http.HandlerFunc(s.createPayout)))
	mux.HandleFunc("GET /api/v1/payouts/{id}", s.getPayout)
	mux.Handle("POST /api/v1/payouts/{id}/refresh", platformhttp.RequireIdempotencyKey(http.HandlerFunc(s.refreshPayout)))
}

func (s *Server) createPayout(w http.ResponseWriter, r *http.Request) {
	if s.payouts == nil {
		platformhttp.WriteError(w, http.StatusNotImplemented, "payouts are not configured", nil)
		return
	}
	var input payouts.CreateRequest
	if err := platformhttp.DecodeJSON(w, r, &input); err != nil {
		platformhttp.WriteRequestError(w, err)
		return
	}
	input.IdempotencyKey = platformhttp.IdempotencyKeyFromContext(r.Context())
	payout, err := s.payouts.Create(r.Context(), input)
	if err != nil {
		platformerrors.WriteHTTP(w, r, err)
		return
	}
	platformhttp.WriteJSON(w, http.StatusCreated, payout)
}

func (s *Server) getPayout(w http.ResponseWriter, r *http.Request) {
	if s.payouts == nil {
		platformhttp.WriteError(w, http.StatusNotImplemented, "payouts are not configured", nil)
		return
	}
	payout, err := s.payouts.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		platformerrors.WriteHTTP(w, r, err)
		return
	}
	platformhttp.WriteJSON(w, http.StatusOK, payout)
}

func (s *Server) refreshPayout(w http.ResponseWriter, r *http.Request) {
	if s.payouts == nil {
		platformhttp.WriteError(w, http.StatusNotImplemented, "payouts are not configured", nil)
		return
	}
	payout, err := s.payouts.Refresh(r.Context(), r.PathValue("id"))
	if err != nil {
		platformerrors.WriteHTTP(w, r, err)
		return
	}
	platformhttp.WriteJSON(w, http.StatusOK, payout)
}
