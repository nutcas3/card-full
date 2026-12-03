package server

import (
	"net/http"

	"full_card/internal/cardholder"
	"full_card/internal/platformerrors"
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
		platformerrors.WriteHTTP(w, r, err)
		return
	}
	platformhttp.WriteJSON(w, http.StatusCreated, party)
}
