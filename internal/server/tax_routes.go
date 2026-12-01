package server

import (
	"net/http"

	"full_card/internal/platformhttp"
)

func (s *Server) taxRoute(mux *http.ServeMux) {
	mux.Handle("POST /api/v1/tax/calculations/preview", platformhttp.NotImplemented("tax calculation preview"))
	mux.Handle("GET /api/v1/tax/packages", platformhttp.NotImplemented("tax package listing"))
	mux.Handle("POST /api/v1/tax/packages/reload", platformhttp.NotImplemented("tax package reload"))
	mux.Handle("GET /api/v1/tax/liabilities", platformhttp.NotImplemented("tax liability reporting"))
}
