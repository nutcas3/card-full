package server

import (
	"errors"
	"net/http"

	"full_card/internal/platformhttp"
	"full_card/internal/stablecoin"
)

func (s *Server) stablecoinRoute(mux *http.ServeMux) {
	mux.Handle("POST /api/v1/treasury/transfers", platformhttp.RequireIdempotencyKey(http.HandlerFunc(s.createTreasuryTransfer)))
	mux.HandleFunc("GET /api/v1/treasury/transfers/{id}", s.getTreasuryTransfer)
	mux.Handle("POST /api/v1/treasury/transfers/{id}/refresh", platformhttp.RequireIdempotencyKey(http.HandlerFunc(s.refreshTreasuryTransfer)))
}

func (s *Server) createTreasuryTransfer(w http.ResponseWriter, r *http.Request) {
	if s.treasury == nil {
		platformhttp.WriteError(w, http.StatusNotImplemented, "stablecoin treasury is not configured", nil)
		return
	}
	var input stablecoin.InitiateRequest
	if err := platformhttp.DecodeJSON(w, r, &input); err != nil {
		platformhttp.WriteRequestError(w, err)
		return
	}
	input.IdempotencyKey = platformhttp.IdempotencyKeyFromContext(r.Context())
	transfer, err := s.treasury.Initiate(r.Context(), input)
	if err != nil {
		writeTreasuryError(w, err)
		return
	}
	platformhttp.WriteJSON(w, http.StatusCreated, transfer)
}

func (s *Server) getTreasuryTransfer(w http.ResponseWriter, r *http.Request) {
	if s.treasury == nil {
		platformhttp.WriteError(w, http.StatusNotImplemented, "stablecoin treasury is not configured", nil)
		return
	}
	transfer, err := s.treasury.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		writeTreasuryError(w, err)
		return
	}
	platformhttp.WriteJSON(w, http.StatusOK, transfer)
}

func (s *Server) refreshTreasuryTransfer(w http.ResponseWriter, r *http.Request) {
	if s.treasury == nil {
		platformhttp.WriteError(w, http.StatusNotImplemented, "stablecoin treasury is not configured", nil)
		return
	}
	transfer, err := s.treasury.Refresh(r.Context(), r.PathValue("id"))
	if err != nil {
		writeTreasuryError(w, err)
		return
	}
	platformhttp.WriteJSON(w, http.StatusOK, transfer)
}

func writeTreasuryError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, stablecoin.ErrInvalidTransfer):
		platformhttp.WriteError(w, http.StatusUnprocessableEntity, "invalid treasury transfer", err.Error())
	case errors.Is(err, stablecoin.ErrScreeningFailed):
		platformhttp.WriteError(w, http.StatusUnprocessableEntity, "address screening failed", err.Error())
	case errors.Is(err, stablecoin.ErrNotFound):
		platformhttp.WriteError(w, http.StatusNotFound, "treasury transfer not found", nil)
	case errors.Is(err, stablecoin.ErrIdempotencyConflict):
		platformhttp.WriteError(w, http.StatusConflict, "idempotency key conflict", err.Error())
	case errors.Is(err, stablecoin.ErrInvalidTransition):
		platformhttp.WriteError(w, http.StatusConflict, "invalid transfer state", err.Error())
	default:
		platformhttp.WriteError(w, http.StatusInternalServerError, "internal error", nil)
	}
}
