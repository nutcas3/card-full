package server

import (
	"errors"
	"net/http"
	"time"

	"full_card/internal/platformhttp"
	"full_card/internal/reconciliation"
)

func (s *Server) reconciliationRoute(mux *http.ServeMux) {
	mux.Handle("POST /api/v1/reconciliation/runs", platformhttp.RequireIdempotencyKey(http.HandlerFunc(s.createReconciliationRun)))
	mux.HandleFunc("GET /api/v1/reconciliation/runs/{id}", s.getReconciliationRun)
	mux.HandleFunc("GET /api/v1/reconciliation/runs/{id}/breaks", s.listReconciliationBreaks)
	mux.Handle("POST /api/v1/reconciliation/breaks/{id}/resolve", platformhttp.RequireIdempotencyKey(http.HandlerFunc(s.resolveReconciliationBreak)))
	mux.Handle("POST /api/v1/reconciliation/evidence", platformhttp.RequireIdempotencyKey(http.HandlerFunc(s.ingestSettlementEvidence)))
}

type reconciliationRunRequest struct {
	Scope       string    `json:"scope"`
	PeriodStart time.Time `json:"period_start"`
	PeriodEnd   time.Time `json:"period_end"`
}

func (s *Server) createReconciliationRun(w http.ResponseWriter, r *http.Request) {
	if s.reconciliation == nil {
		platformhttp.WriteError(w, http.StatusNotImplemented, "reconciliation is not configured", nil)
		return
	}
	var input reconciliationRunRequest
	if err := platformhttp.DecodeJSON(w, r, &input); err != nil {
		platformhttp.WriteRequestError(w, err)
		return
	}
	if input.Scope != "" && input.Scope != "ACQUIRING" {
		platformhttp.WriteError(w, http.StatusUnprocessableEntity, "unsupported reconciliation scope", "only ACQUIRING is implemented")
		return
	}
	run, err := s.reconciliation.RunAcquiring(r.Context(), platformhttp.IdempotencyKeyFromContext(r.Context()), input.PeriodStart, input.PeriodEnd)
	if err != nil {
		writeReconciliationError(w, err)
		return
	}
	platformhttp.WriteJSON(w, http.StatusCreated, run)
}

func (s *Server) getReconciliationRun(w http.ResponseWriter, r *http.Request) {
	if s.reconciliation == nil {
		platformhttp.WriteError(w, http.StatusNotImplemented, "reconciliation is not configured", nil)
		return
	}
	run, err := s.reconciliation.RunByID(r.Context(), r.PathValue("id"))
	if err != nil {
		writeReconciliationError(w, err)
		return
	}
	platformhttp.WriteJSON(w, http.StatusOK, run)
}

func (s *Server) listReconciliationBreaks(w http.ResponseWriter, r *http.Request) {
	if s.reconciliation == nil {
		platformhttp.WriteError(w, http.StatusNotImplemented, "reconciliation is not configured", nil)
		return
	}
	breaks, err := s.reconciliation.BreaksForRun(r.Context(), r.PathValue("id"))
	if err != nil {
		writeReconciliationError(w, err)
		return
	}
	platformhttp.WriteJSON(w, http.StatusOK, map[string]any{"breaks": breaks})
}

type resolveBreakRequest struct {
	Resolution          string `json:"resolution"`
	CorrectionJournalID string `json:"correction_journal_id,omitempty"`
}

func (s *Server) resolveReconciliationBreak(w http.ResponseWriter, r *http.Request) {
	if s.reconciliation == nil {
		platformhttp.WriteError(w, http.StatusNotImplemented, "reconciliation is not configured", nil)
		return
	}
	var input resolveBreakRequest
	if err := platformhttp.DecodeJSON(w, r, &input); err != nil {
		platformhttp.WriteRequestError(w, err)
		return
	}
	brk, err := s.reconciliation.ResolveBreak(r.Context(), r.PathValue("id"), input.Resolution, input.CorrectionJournalID)
	if err != nil {
		writeReconciliationError(w, err)
		return
	}
	platformhttp.WriteJSON(w, http.StatusOK, brk)
}

func (s *Server) ingestSettlementEvidence(w http.ResponseWriter, r *http.Request) {
	if s.reconciliation == nil {
		platformhttp.WriteError(w, http.StatusNotImplemented, "reconciliation is not configured", nil)
		return
	}
	var input reconciliation.Evidence
	if err := platformhttp.DecodeJSON(w, r, &input); err != nil {
		platformhttp.WriteRequestError(w, err)
		return
	}
	input.IdempotencyKey = platformhttp.IdempotencyKeyFromContext(r.Context())
	evidence, err := s.reconciliation.IngestEvidence(r.Context(), input)
	if err != nil {
		writeReconciliationError(w, err)
		return
	}
	platformhttp.WriteJSON(w, http.StatusCreated, evidence)
}

func writeReconciliationError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, reconciliation.ErrInvalidRequest):
		platformhttp.WriteError(w, http.StatusUnprocessableEntity, "invalid reconciliation request", err.Error())
	case errors.Is(err, reconciliation.ErrNotFound):
		platformhttp.WriteError(w, http.StatusNotFound, "reconciliation resource not found", nil)
	case errors.Is(err, reconciliation.ErrIdempotencyConflict):
		platformhttp.WriteError(w, http.StatusConflict, "idempotency key conflict", err.Error())
	default:
		platformhttp.WriteError(w, http.StatusInternalServerError, "internal error", nil)
	}
}
