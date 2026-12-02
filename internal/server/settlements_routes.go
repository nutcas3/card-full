package server

import (
	"errors"
	"net/http"

	"full_card/internal/platformhttp"
	"full_card/internal/settlement"
)

func (s *Server) settlementsRoute(mux *http.ServeMux) {
	mux.Handle("POST /api/v1/settlements/generate", platformhttp.RequireIdempotencyKey(http.HandlerFunc(s.generateSettlement)))
	mux.HandleFunc("GET /api/v1/settlements/{id}", s.getSettlement)
	mux.Handle("POST /api/v1/settlements/{id}/refresh", platformhttp.RequireIdempotencyKey(http.HandlerFunc(s.refreshSettlement)))
	mux.HandleFunc("GET /api/v1/merchants/{id}/position", s.getMerchantPosition)
}

func (s *Server) generateSettlement(w http.ResponseWriter, r *http.Request) {
	if s.settlements == nil {
		platformhttp.WriteError(w, http.StatusNotImplemented, "settlement generation is not configured", nil)
		return
	}
	var input settlement.GenerateRequest
	if err := platformhttp.DecodeJSON(w, r, &input); err != nil {
		platformhttp.WriteRequestError(w, err)
		return
	}
	input.IdempotencyKey = platformhttp.IdempotencyKeyFromContext(r.Context())
	batch, err := s.settlements.Generate(r.Context(), input)
	if err != nil {
		writeSettlementError(w, err)
		return
	}
	platformhttp.WriteJSON(w, http.StatusCreated, batch)
}

func (s *Server) getSettlement(w http.ResponseWriter, r *http.Request) {
	if s.settlements == nil {
		platformhttp.WriteError(w, http.StatusNotImplemented, "settlement lookup is not configured", nil)
		return
	}
	batch, err := s.settlements.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		writeSettlementError(w, err)
		return
	}
	platformhttp.WriteJSON(w, http.StatusOK, batch)
}

func (s *Server) refreshSettlement(w http.ResponseWriter, r *http.Request) {
	if s.settlements == nil {
		platformhttp.WriteError(w, http.StatusNotImplemented, "settlement refresh is not configured", nil)
		return
	}
	batch, err := s.settlements.Refresh(r.Context(), r.PathValue("id"))
	if err != nil {
		writeSettlementError(w, err)
		return
	}
	platformhttp.WriteJSON(w, http.StatusOK, batch)
}

func (s *Server) getMerchantPosition(w http.ResponseWriter, r *http.Request) {
	if s.settlements == nil {
		platformhttp.WriteError(w, http.StatusNotImplemented, "treasury positions are not configured", nil)
		return
	}
	position, err := s.settlements.Position(r.Context(), r.PathValue("id"))
	if err != nil {
		writeSettlementError(w, err)
		return
	}
	platformhttp.WriteJSON(w, http.StatusOK, position)
}

func writeSettlementError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, settlement.ErrInvalidRequest):
		platformhttp.WriteError(w, http.StatusUnprocessableEntity, "invalid settlement request", err.Error())
	case errors.Is(err, settlement.ErrNotFound):
		platformhttp.WriteError(w, http.StatusNotFound, "settlement not found", nil)
	case errors.Is(err, settlement.ErrIdempotencyConflict):
		platformhttp.WriteError(w, http.StatusConflict, "idempotency key conflict", err.Error())
	default:
		platformhttp.WriteError(w, http.StatusInternalServerError, "internal error", nil)
	}
}
