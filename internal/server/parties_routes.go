package server

import (
	"net/http"

	"full_card/internal/platformhttp"
)

func (s *Server) partiesRoute(mux *http.ServeMux) {
	mux.Handle("POST /api/v1/parties", platformhttp.NotImplemented("party onboarding"))
}
