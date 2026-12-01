package server

import (
	"net/http"

	"full_card/internal/platformhttp"
)

func (s *Server) acquiringRoute(mux *http.ServeMux) {
	mux.Handle("POST /api/v1/acquiring/authorizations", platformhttp.NotImplemented("acquiring authorization"))
	mux.Handle("POST /api/v1/acquiring/authorizations/{id}/capture", platformhttp.NotImplemented("acquiring capture"))
	mux.Handle("POST /api/v1/acquiring/authorizations/{id}/reverse", platformhttp.NotImplemented("acquiring reversal"))
	mux.Handle("POST /api/v1/acquiring/refunds", platformhttp.NotImplemented("acquiring refund"))
	mux.Handle("GET /api/v1/acquiring/transactions/{id}", platformhttp.NotImplemented("acquiring transaction lookup"))
}
