package server

import (
	"net/http"

	"full_card/internal/platformerrors"
	"full_card/internal/platformhttp"
	"full_card/internal/settlement"
)

func (s *Server) settlementsRoute(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/treasury/platform-position", s.getPlatformPosition)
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
		platformerrors.WriteHTTP(w, r, err)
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
		platformerrors.WriteHTTP(w, r, err)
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
		platformerrors.WriteHTTP(w, r, err)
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
		platformerrors.WriteHTTP(w, r, err)
		return
	}
	platformhttp.WriteJSON(w, http.StatusOK, position)
}

// getPlatformPosition projects platform-wide treasury exposure per asset:
// merchant payables, reserve held, in-flight payout and treasury obligations.
func (s *Server) getPlatformPosition(w http.ResponseWriter, r *http.Request) {
	if s.settlements == nil {
		platformhttp.WriteError(w, http.StatusNotImplemented, "settlement is not configured", nil)
		return
	}
	positions, err := s.settlements.PlatformPosition(r.Context())
	if err != nil {
		platformerrors.WriteHTTP(w, r, err)
		return
	}
	platformhttp.WriteJSON(w, http.StatusOK, positions)
}
