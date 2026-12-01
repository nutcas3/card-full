package server

import "net/http"

func (s *Server) invoicingRoute(mux *http.ServeMux) {
	mux.Handle("POST /api/v1/invoices", idempotentNotImplemented("invoice creation"))
	mux.Handle("POST /api/v1/invoices/{id}/finalize", idempotentNotImplemented("invoice finalization"))
	mux.Handle("POST /api/v1/invoices/{id}/submit", idempotentNotImplemented("invoice authority submission"))
	mux.Handle("POST /api/v1/invoices/{id}/credit-notes", idempotentNotImplemented("invoice credit note creation"))
}
