package server

import (
	"errors"
	"net/http"

	"full_card/internal/payouts"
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
		writePayoutError(w, err)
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
		writePayoutError(w, err)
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
		writePayoutError(w, err)
		return
	}
	platformhttp.WriteJSON(w, http.StatusOK, payout)
}

func writePayoutError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, payouts.ErrInvalidPayout):
		platformhttp.WriteError(w, http.StatusUnprocessableEntity, "invalid payout", err.Error())
	case errors.Is(err, payouts.ErrNotFound):
		platformhttp.WriteError(w, http.StatusNotFound, "payout not found", nil)
	case errors.Is(err, payouts.ErrIdempotencyConflict):
		platformhttp.WriteError(w, http.StatusConflict, "idempotency key conflict", err.Error())
	case errors.Is(err, payouts.ErrInvalidTransition):
		platformhttp.WriteError(w, http.StatusConflict, "invalid payout state", err.Error())
	default:
		platformhttp.WriteError(w, http.StatusInternalServerError, "internal error", nil)
	}
}
