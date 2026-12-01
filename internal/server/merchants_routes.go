package server

import (
	"net/http"

	"full_card/internal/platformhttp"
)

func (s *Server) merchantsRoute(mux *http.ServeMux) {
	mux.Handle("POST /api/v1/merchants", platformhttp.NotImplemented("merchant onboarding"))
}
