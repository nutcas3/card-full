package server

import (
	"net/http"

	"full_card/internal/fx"
	"full_card/internal/platformerrors"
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
		platformerrors.WriteHTTP(w, r, err)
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
		platformerrors.WriteHTTP(w, r, err)
		return
	}
	platformhttp.WriteJSON(w, http.StatusCreated, conversion)
}
