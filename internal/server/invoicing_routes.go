package server

import (
	"net/http"

	"full_card/internal/platformhttp"
)

func (s *Server) invoicingRoute(mux *http.ServeMux) {
	mux.Handle("POST /api/v1/invoices", platformhttp.NotImplemented("invoice creation"))
	mux.Handle("POST /api/v1/invoices/{id}/finalize", platformhttp.NotImplemented("invoice finalization"))
	mux.Handle("POST /api/v1/invoices/{id}/submit", platformhttp.NotImplemented("invoice authority submission"))
	mux.Handle("POST /api/v1/invoices/{id}/credit-notes", platformhttp.NotImplemented("invoice credit note creation"))
}
