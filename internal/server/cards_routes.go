package server

import (
	"net/http"

	"full_card/internal/platformhttp"
)

func (s *Server) cardsRoute(mux *http.ServeMux) {
	mux.Handle("POST /api/v1/cards", platformhttp.NotImplemented("card issuing"))
	mux.Handle("PATCH /api/v1/cards/{id}/controls", platformhttp.NotImplemented("card controls"))
	mux.Handle("POST /api/v1/issuing/cards/{id}/freeze", platformhttp.NotImplemented("card freeze"))
	mux.Handle("POST /api/v1/issuing/cards/{id}/unfreeze", platformhttp.NotImplemented("card unfreeze"))
}
