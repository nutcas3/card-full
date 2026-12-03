package server

import (
	"net/http"
	"time"

	"github.com/shopspring/decimal"

	"full_card/internal/acquiring"
	"full_card/internal/platformerrors"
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
	OccurredAt   time.Time       `json:"occurred_at"`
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
		platformerrors.WriteHTTP(w, r, err)
		return
	}
	platformhttp.WriteJSON(w, http.StatusCreated, txn)
}

type acquiringCaptureRequest struct {
	Amount     decimal.Decimal `json:"amount"`
	OccurredAt time.Time       `json:"occurred_at"`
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
		platformerrors.WriteHTTP(w, r, err)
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
		platformerrors.WriteHTTP(w, r, err)
		return
	}
	platformhttp.WriteJSON(w, http.StatusOK, txn)
}

type acquiringRefundRequest struct {
	TransactionID string          `json:"transaction_id"`
	Amount        decimal.Decimal `json:"amount"`
	Reason        string          `json:"reason,omitempty"`
	OccurredAt    time.Time       `json:"occurred_at"`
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
		platformerrors.WriteHTTP(w, r, err)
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
		platformerrors.WriteHTTP(w, r, err)
		return
	}
	platformhttp.WriteJSON(w, http.StatusOK, txn)
}
