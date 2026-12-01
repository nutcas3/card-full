package server

import (
	"net/http"

	"full_card/internal/platformhttp"
)

func (s *Server) ledgerRoute(mux *http.ServeMux) {
	mux.Handle("GET /api/v1/ledger/accounts/{id}", platformhttp.NotImplemented("ledger account lookup"))
	mux.Handle("GET /api/v1/ledger/journals/{id}", platformhttp.NotImplemented("ledger journal lookup"))
}
