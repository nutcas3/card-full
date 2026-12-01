package server

import (
	"net/http"

	"full_card/internal/platformhttp"
)

func (s *Server) settlementsRoute(mux *http.ServeMux) {
	mux.Handle("POST /api/v1/settlements/generate", platformhttp.NotImplemented("settlement generation"))
	mux.Handle("GET /api/v1/settlements/{id}", platformhttp.NotImplemented("settlement lookup"))
}
