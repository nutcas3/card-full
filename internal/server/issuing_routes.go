package server

import (
	"net/http"

	"full_card/internal/platformhttp"
)

func (s *Server) issuingRoute(mux *http.ServeMux) {
	mux.Handle("GET /api/v1/issuing/authorizations/{id}", platformhttp.NotImplemented("issuing authorization lookup"))
}
