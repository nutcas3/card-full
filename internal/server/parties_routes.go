package server

import (
	"errors"
	"net/http"

	"full_card/internal/cardholder"
	"full_card/internal/platformhttp"
)

func (s *Server) partiesRoute(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/v1/parties", s.createParty)
}

func (s *Server) createParty(w http.ResponseWriter, r *http.Request) {
	if s.parties == nil {
		platformhttp.WriteError(w, http.StatusNotImplemented, "party onboarding is not configured", nil)
		return
	}
	var input cardholder.CreatePartyInput
	if err := platformhttp.DecodeJSON(w, r, &input); err != nil {
		platformhttp.WriteRequestError(w, err)
		return
	}
	party, err := s.parties.CreateParty(r.Context(), input)
	if err != nil {
		writePartyError(w, err)
		return
	}
	platformhttp.WriteJSON(w, http.StatusCreated, party)
}

func writePartyError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, cardholder.ErrInvalidParty):
		platformhttp.WriteError(w, http.StatusUnprocessableEntity, "invalid party", err.Error())
	case errors.Is(err, cardholder.ErrInvalidTransition):
		platformhttp.WriteError(w, http.StatusConflict, "invalid kyc transition", err.Error())
	case errors.Is(err, cardholder.ErrNotFound):
		platformhttp.WriteError(w, http.StatusNotFound, "party not found", nil)
	default:
		platformhttp.WriteError(w, http.StatusInternalServerError, "party operation failed", nil)
	}
}
