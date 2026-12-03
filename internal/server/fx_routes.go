package server

import (
	"errors"
	"net/http"

	"full_card/internal/fx"
	"full_card/internal/platformhttp"
)

func (s *Server) fxRoute(mux *http.ServeMux) {
	mux.Handle("POST /api/v1/fx/quotes", platformhttp.RequireIdempotencyKey(http.HandlerFunc(s.createFxQuote)))
	mux.Handle("POST /api/v1/fx/conversions", platformhttp.RequireIdempotencyKey(http.HandlerFunc(s.createFxConversion)))
}

func (s *Server) createFxQuote(w http.ResponseWriter, r *http.Request) {
	if s.fx == nil {
		platformhttp.WriteError(w, http.StatusNotImplemented, "fx is not configured", nil)
		return
	}
	var input fx.CreateQuoteRequest
	if err := platformhttp.DecodeJSON(w, r, &input); err != nil {
		platformhttp.WriteRequestError(w, err)
		return
	}
	input.IdempotencyKey = platformhttp.IdempotencyKeyFromContext(r.Context())
	quote, err := s.fx.CreateQuote(r.Context(), input)
	if err != nil {
		writeFxError(w, err)
		return
	}
	platformhttp.WriteJSON(w, http.StatusCreated, quote)
}

func (s *Server) createFxConversion(w http.ResponseWriter, r *http.Request) {
	if s.fx == nil {
		platformhttp.WriteError(w, http.StatusNotImplemented, "fx is not configured", nil)
		return
	}
	var input fx.ConvertRequest
	if err := platformhttp.DecodeJSON(w, r, &input); err != nil {
		platformhttp.WriteRequestError(w, err)
		return
	}
	input.IdempotencyKey = platformhttp.IdempotencyKeyFromContext(r.Context())
	conversion, err := s.fx.Convert(r.Context(), input)
	if err != nil {
		writeFxError(w, err)
		return
	}
	platformhttp.WriteJSON(w, http.StatusCreated, conversion)
}

func writeFxError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, fx.ErrInvalidQuote), errors.Is(err, fx.ErrInvalidConversion):
		platformhttp.WriteError(w, http.StatusUnprocessableEntity, "invalid fx request", err.Error())
	case errors.Is(err, fx.ErrQuoteExpired):
		platformhttp.WriteError(w, http.StatusUnprocessableEntity, "fx quote expired", err.Error())
	case errors.Is(err, fx.ErrNotFound):
		platformhttp.WriteError(w, http.StatusNotFound, "fx resource not found", nil)
	case errors.Is(err, fx.ErrIdempotencyConflict):
		platformhttp.WriteError(w, http.StatusConflict, "idempotency key conflict", err.Error())
	default:
		platformhttp.WriteError(w, http.StatusInternalServerError, "internal error", nil)
	}
}
