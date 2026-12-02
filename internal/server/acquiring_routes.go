package server

import (
	"errors"
	"net/http"
	"time"

	"github.com/shopspring/decimal"

	"full_card/internal/acquiring"
	"full_card/internal/platformhttp"
)

func (s *Server) acquiringRoute(mux *http.ServeMux) {
	mux.Handle("POST /api/v1/acquiring/authorizations", platformhttp.RequireIdempotencyKey(http.HandlerFunc(s.createAcquiringAuthorization)))
	mux.Handle("POST /api/v1/acquiring/authorizations/{id}/capture", platformhttp.RequireIdempotencyKey(http.HandlerFunc(s.captureAcquiringAuthorization)))
	mux.Handle("POST /api/v1/acquiring/authorizations/{id}/reverse", platformhttp.RequireIdempotencyKey(http.HandlerFunc(s.reverseAcquiringAuthorization)))
	mux.Handle("POST /api/v1/acquiring/refunds", platformhttp.RequireIdempotencyKey(http.HandlerFunc(s.createAcquiringRefund)))
	mux.HandleFunc("GET /api/v1/acquiring/transactions/{id}", s.getAcquiringTransaction)
}

type acquiringAuthorizationRequest struct {
	MerchantID   string          `json:"merchant_id"`
	Amount       decimal.Decimal `json:"amount"`
	Currency     string          `json:"currency"`
	CardTokenRef string          `json:"card_token_ref"`
	OccurredAt   time.Time       `json:"occurred_at,omitempty"`
}

func (s *Server) createAcquiringAuthorization(w http.ResponseWriter, r *http.Request) {
	if s.acquiring == nil {
		platformhttp.WriteError(w, http.StatusNotImplemented, "acquiring is not configured", nil)
		return
	}
	var input acquiringAuthorizationRequest
	if err := platformhttp.DecodeJSON(w, r, &input); err != nil {
		platformhttp.WriteRequestError(w, err)
		return
	}
	txn, err := s.acquiring.Authorize(r.Context(), acquiring.AuthorizeRequest{
		IdempotencyKey: platformhttp.IdempotencyKeyFromContext(r.Context()),
		MerchantID:     input.MerchantID,
		Amount:         input.Amount,
		Currency:       input.Currency,
		CardTokenRef:   input.CardTokenRef,
		OccurredAt:     input.OccurredAt,
	})
	if err != nil {
		writeAcquiringError(w, err)
		return
	}
	platformhttp.WriteJSON(w, http.StatusCreated, txn)
}

type acquiringCaptureRequest struct {
	Amount     decimal.Decimal `json:"amount"`
	OccurredAt time.Time       `json:"occurred_at,omitempty"`
}

func (s *Server) captureAcquiringAuthorization(w http.ResponseWriter, r *http.Request) {
	if s.acquiring == nil {
		platformhttp.WriteError(w, http.StatusNotImplemented, "acquiring capture is not configured", nil)
		return
	}
	var input acquiringCaptureRequest
	if err := platformhttp.DecodeJSON(w, r, &input); err != nil {
		platformhttp.WriteRequestError(w, err)
		return
	}
	txn, err := s.acquiring.Capture(r.Context(), acquiring.CaptureRequest{
		IdempotencyKey: platformhttp.IdempotencyKeyFromContext(r.Context()),
		TransactionID:  r.PathValue("id"),
		Amount:         input.Amount,
		OccurredAt:     input.OccurredAt,
	})
	if err != nil {
		writeAcquiringError(w, err)
		return
	}
	platformhttp.WriteJSON(w, http.StatusOK, txn)
}

func (s *Server) reverseAcquiringAuthorization(w http.ResponseWriter, r *http.Request) {
	if s.acquiring == nil {
		platformhttp.WriteError(w, http.StatusNotImplemented, "acquiring reversal is not configured", nil)
		return
	}
	txn, err := s.acquiring.Reverse(r.Context(), platformhttp.IdempotencyKeyFromContext(r.Context()), r.PathValue("id"))
	if err != nil {
		writeAcquiringError(w, err)
		return
	}
	platformhttp.WriteJSON(w, http.StatusOK, txn)
}

type acquiringRefundRequest struct {
	TransactionID string          `json:"transaction_id"`
	Amount        decimal.Decimal `json:"amount"`
	Reason        string          `json:"reason,omitempty"`
	OccurredAt    time.Time       `json:"occurred_at,omitempty"`
}

func (s *Server) createAcquiringRefund(w http.ResponseWriter, r *http.Request) {
	if s.acquiring == nil {
		platformhttp.WriteError(w, http.StatusNotImplemented, "acquiring refunds are not configured", nil)
		return
	}
	var input acquiringRefundRequest
	if err := platformhttp.DecodeJSON(w, r, &input); err != nil {
		platformhttp.WriteRequestError(w, err)
		return
	}
	txn, err := s.acquiring.Refund(r.Context(), acquiring.RefundRequest{
		IdempotencyKey: platformhttp.IdempotencyKeyFromContext(r.Context()),
		TransactionID:  input.TransactionID,
		Amount:         input.Amount,
		Reason:         input.Reason,
		OccurredAt:     input.OccurredAt,
	})
	if err != nil {
		writeAcquiringError(w, err)
		return
	}
	platformhttp.WriteJSON(w, http.StatusOK, txn)
}

func (s *Server) getAcquiringTransaction(w http.ResponseWriter, r *http.Request) {
	if s.acquiring == nil {
		platformhttp.WriteError(w, http.StatusNotImplemented, "acquiring transaction lookup is not configured", nil)
		return
	}
	txn, err := s.acquiring.Transaction(r.Context(), r.PathValue("id"))
	if err != nil {
		writeAcquiringError(w, err)
		return
	}
	platformhttp.WriteJSON(w, http.StatusOK, txn)
}

func writeAcquiringError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, acquiring.ErrInvalidRequest), errors.Is(err, acquiring.ErrMerchantInactive):
		platformhttp.WriteError(w, http.StatusUnprocessableEntity, "invalid acquiring request", err.Error())
	case errors.Is(err, acquiring.ErrIdempotencyConflict):
		platformhttp.WriteError(w, http.StatusConflict, "idempotency key conflict", err.Error())
	case errors.Is(err, acquiring.ErrTransactionNotFound):
		platformhttp.WriteError(w, http.StatusNotFound, "transaction not found", nil)
	case errors.Is(err, acquiring.ErrMerchantNotFound):
		platformhttp.WriteError(w, http.StatusNotFound, "merchant not found", nil)
	case errors.Is(err, acquiring.ErrInvalidCapture), errors.Is(err, acquiring.ErrInvalidReversal), errors.Is(err, acquiring.ErrInvalidRefund):
		platformhttp.WriteError(w, http.StatusConflict, "invalid transaction state", err.Error())
	default:
		platformhttp.WriteError(w, http.StatusInternalServerError, "internal error", nil)
	}
}
