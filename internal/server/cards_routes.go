package server

import "net/http"

func (s *Server) cardsRoute(mux *http.ServeMux) {
	mux.Handle("POST /api/v1/cards", idempotentNotImplemented("card issuing"))
	mux.Handle("PATCH /api/v1/cards/{id}/controls", idempotentNotImplemented("card controls"))
	mux.Handle("POST /api/v1/issuing/cards/{id}/freeze", idempotentNotImplemented("card freeze"))
	mux.Handle("POST /api/v1/issuing/cards/{id}/unfreeze", idempotentNotImplemented("card unfreeze"))
}
