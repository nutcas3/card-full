package server

import (
	"errors"
	"net/http"

	"full_card/internal/issuing"
	"full_card/internal/platformhttp"
)

func (s *Server) cardsRoute(mux *http.ServeMux) {
	mux.Handle("POST /api/v1/cards", platformhttp.RequireIdempotencyKey(http.HandlerFunc(s.createCard)))
	mux.Handle("PATCH /api/v1/cards/{id}/controls", platformhttp.RequireIdempotencyKey(http.HandlerFunc(s.updateCardControls)))
	mux.Handle("POST /api/v1/issuing/cards/{id}/freeze", platformhttp.RequireIdempotencyKey(http.HandlerFunc(s.freezeCard)))
	mux.Handle("POST /api/v1/issuing/cards/{id}/unfreeze", platformhttp.RequireIdempotencyKey(http.HandlerFunc(s.unfreezeCard)))
}

func (s *Server) createCard(w http.ResponseWriter, r *http.Request) {
	if s.cards == nil {
		platformhttp.WriteError(w, http.StatusNotImplemented, "card issuing is not configured", nil)
		return
	}
	var input issuing.CreateCardInput
	if err := platformhttp.DecodeJSON(w, r, &input); err != nil {
		platformhttp.WriteRequestError(w, err)
		return
	}
	card, err := s.cards.CreateCard(r.Context(), input)
	if err != nil {
		writeCardError(w, err)
		return
	}
	platformhttp.WriteJSON(w, http.StatusCreated, card)
}

func (s *Server) updateCardControls(w http.ResponseWriter, r *http.Request) {
	if s.cards == nil {
		platformhttp.WriteError(w, http.StatusNotImplemented, "card controls are not configured", nil)
		return
	}
	var controls issuing.Controls
	if err := platformhttp.DecodeJSON(w, r, &controls); err != nil {
		platformhttp.WriteRequestError(w, err)
		return
	}
	card, err := s.cards.UpdateControls(r.Context(), r.PathValue("id"), controls)
	if err != nil {
		writeCardError(w, err)
		return
	}
	platformhttp.WriteJSON(w, http.StatusOK, card)
}

func (s *Server) freezeCard(w http.ResponseWriter, r *http.Request) {
	s.transitionCard(w, r, issuing.CardStatusFrozen)
}

func (s *Server) unfreezeCard(w http.ResponseWriter, r *http.Request) {
	s.transitionCard(w, r, issuing.CardStatusActive)
}

func (s *Server) transitionCard(w http.ResponseWriter, r *http.Request, status issuing.CardStatus) {
	if s.cards == nil {
		platformhttp.WriteError(w, http.StatusNotImplemented, "card lifecycle is not configured", nil)
		return
	}
	card, err := s.cards.UpdateCardStatus(r.Context(), r.PathValue("id"), status)
	if err != nil {
		writeCardError(w, err)
		return
	}
	platformhttp.WriteJSON(w, http.StatusOK, card)
}

func writeCardError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, issuing.ErrInvalidCard), errors.Is(err, issuing.ErrInvalidControls), errors.Is(err, issuing.ErrInvalidProgram):
		platformhttp.WriteError(w, http.StatusUnprocessableEntity, "invalid card request", err.Error())
	case errors.Is(err, issuing.ErrInvalidTransition):
		platformhttp.WriteError(w, http.StatusConflict, "invalid card status transition", err.Error())
	case errors.Is(err, issuing.ErrConflict):
		platformhttp.WriteError(w, http.StatusConflict, "card conflict", err.Error())
	case errors.Is(err, issuing.ErrNotFound):
		platformhttp.WriteError(w, http.StatusNotFound, "card resource not found", nil)
	default:
		platformhttp.WriteError(w, http.StatusInternalServerError, "card operation failed", nil)
	}
}
