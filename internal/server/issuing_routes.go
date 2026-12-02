package server

import (
	"errors"
	"net/http"

	"full_card/internal/issuing"
	"full_card/internal/platformhttp"
)

func (s *Server) issuingRoute(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/issuing/authorizations/{id}", s.getAuthorization)
}

func (s *Server) getAuthorization(w http.ResponseWriter, r *http.Request) {
	if s.authorizations == nil {
		platformhttp.WriteError(w, http.StatusNotImplemented, "issuing authorization lookup is not configured", nil)
		return
	}
	authorization, err := s.authorizations.GetAuthorization(r.Context(), r.PathValue("id"))
	if err != nil {
		if errors.Is(err, issuing.ErrNotFound) {
			platformhttp.WriteError(w, http.StatusNotFound, "authorization not found", nil)
			return
		}
		platformhttp.WriteError(w, http.StatusInternalServerError, "authorization lookup failed", nil)
		return
	}
	platformhttp.WriteJSON(w, http.StatusOK, authorization)
}
