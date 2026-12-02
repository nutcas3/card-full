package server

import (
	"errors"
	"net/http"

	"github.com/shopspring/decimal"

	"full_card/internal/invoicing"
	"full_card/internal/platformhttp"
)

func (s *Server) invoicingRoute(mux *http.ServeMux) {
	mux.Handle("POST /api/v1/invoices", platformhttp.RequireIdempotencyKey(http.HandlerFunc(s.createInvoice)))
	mux.Handle("POST /api/v1/invoices/{id}/finalize", platformhttp.RequireIdempotencyKey(http.HandlerFunc(s.finalizeInvoice)))
	mux.Handle("POST /api/v1/invoices/{id}/submit", platformhttp.RequireIdempotencyKey(http.HandlerFunc(s.submitInvoice)))
	mux.Handle("POST /api/v1/invoices/{id}/credit-notes", platformhttp.RequireIdempotencyKey(http.HandlerFunc(s.createCreditNote)))
	mux.HandleFunc("GET /api/v1/invoices/{id}", s.getInvoice)
}

func (s *Server) createInvoice(w http.ResponseWriter, r *http.Request) {
	if s.invoicing == nil {
		platformhttp.WriteError(w, http.StatusNotImplemented, "invoicing is not configured", nil)
		return
	}
	var input invoicing.CreateInvoiceRequest
	if err := platformhttp.DecodeJSON(w, r, &input); err != nil {
		platformhttp.WriteRequestError(w, err)
		return
	}
	input.IdempotencyKey = platformhttp.IdempotencyKeyFromContext(r.Context())
	invoice, err := s.invoicing.Create(r.Context(), input)
	if err != nil {
		writeInvoiceError(w, err)
		return
	}
	platformhttp.WriteJSON(w, http.StatusCreated, invoice)
}

func (s *Server) finalizeInvoice(w http.ResponseWriter, r *http.Request) {
	if s.invoicing == nil {
		platformhttp.WriteError(w, http.StatusNotImplemented, "invoicing is not configured", nil)
		return
	}
	invoice, err := s.invoicing.Finalize(r.Context(), r.PathValue("id"))
	if err != nil {
		writeInvoiceError(w, err)
		return
	}
	platformhttp.WriteJSON(w, http.StatusOK, invoice)
}

func (s *Server) submitInvoice(w http.ResponseWriter, r *http.Request) {
	if s.invoicing == nil {
		platformhttp.WriteError(w, http.StatusNotImplemented, "invoicing is not configured", nil)
		return
	}
	invoice, err := s.invoicing.Submit(r.Context(), r.PathValue("id"))
	if err != nil {
		writeInvoiceError(w, err)
		return
	}
	platformhttp.WriteJSON(w, http.StatusOK, invoice)
}

type creditNoteRequest struct {
	Amount decimal.Decimal `json:"amount"`
	Reason string          `json:"reason"`
}

func (s *Server) createCreditNote(w http.ResponseWriter, r *http.Request) {
	if s.invoicing == nil {
		platformhttp.WriteError(w, http.StatusNotImplemented, "invoicing is not configured", nil)
		return
	}
	var input creditNoteRequest
	if err := platformhttp.DecodeJSON(w, r, &input); err != nil {
		platformhttp.WriteRequestError(w, err)
		return
	}
	note, err := s.invoicing.IssueCreditNote(r.Context(), platformhttp.IdempotencyKeyFromContext(r.Context()), r.PathValue("id"), input.Amount, input.Reason)
	if err != nil {
		writeInvoiceError(w, err)
		return
	}
	platformhttp.WriteJSON(w, http.StatusCreated, note)
}

func (s *Server) getInvoice(w http.ResponseWriter, r *http.Request) {
	if s.invoicing == nil {
		platformhttp.WriteError(w, http.StatusNotImplemented, "invoicing is not configured", nil)
		return
	}
	invoice, err := s.invoicing.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		writeInvoiceError(w, err)
		return
	}
	platformhttp.WriteJSON(w, http.StatusOK, invoice)
}

func writeInvoiceError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, invoicing.ErrInvalidInvoice):
		platformhttp.WriteError(w, http.StatusUnprocessableEntity, "invalid invoice", err.Error())
	case errors.Is(err, invoicing.ErrNotFound):
		platformhttp.WriteError(w, http.StatusNotFound, "invoice not found", nil)
	case errors.Is(err, invoicing.ErrIdempotencyConflict):
		platformhttp.WriteError(w, http.StatusConflict, "idempotency key conflict", err.Error())
	case errors.Is(err, invoicing.ErrInvalidTransition):
		platformhttp.WriteError(w, http.StatusConflict, "invalid invoice state", err.Error())
	default:
		platformhttp.WriteError(w, http.StatusInternalServerError, "internal error", nil)
	}
}
