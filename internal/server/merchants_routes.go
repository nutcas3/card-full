package server

import (
	"errors"
	"net/http"

	"full_card/internal/acquiring"
	"full_card/internal/platformhttp"
)

func (s *Server) merchantsRoute(mux *http.ServeMux) {
	mux.Handle("POST /api/v1/merchants", platformhttp.RequireIdempotencyKey(http.HandlerFunc(s.createMerchant)))
	mux.Handle("POST /api/v1/merchants/{id}/activate", platformhttp.RequireIdempotencyKey(http.HandlerFunc(s.activateMerchant)))
	mux.Handle("POST /api/v1/merchants/{id}/suspend", platformhttp.RequireIdempotencyKey(http.HandlerFunc(s.suspendMerchant)))
	mux.Handle("POST /api/v1/merchants/{id}/fee-schedules", platformhttp.RequireIdempotencyKey(http.HandlerFunc(s.createFeeSchedule)))
}

func (s *Server) createMerchant(w http.ResponseWriter, r *http.Request) {
	if s.merchants == nil {
		platformhttp.WriteError(w, http.StatusNotImplemented, "merchant onboarding is not configured", nil)
		return
	}
	var input acquiring.CreateMerchantInput
	if err := platformhttp.DecodeJSON(w, r, &input); err != nil {
		platformhttp.WriteRequestError(w, err)
		return
	}
	merchant, err := s.merchants.CreateMerchant(r.Context(), input)
	if err != nil {
		writeMerchantError(w, err)
		return
	}
	platformhttp.WriteJSON(w, http.StatusCreated, merchant)
}

func (s *Server) activateMerchant(w http.ResponseWriter, r *http.Request) {
	s.transitionMerchant(w, r, acquiring.MerchantStatusActive)
}

func (s *Server) suspendMerchant(w http.ResponseWriter, r *http.Request) {
	s.transitionMerchant(w, r, acquiring.MerchantStatusSuspended)
}

func (s *Server) transitionMerchant(w http.ResponseWriter, r *http.Request, status acquiring.MerchantStatus) {
	if s.merchants == nil {
		platformhttp.WriteError(w, http.StatusNotImplemented, "merchant lifecycle is not configured", nil)
		return
	}
	merchant, err := s.merchants.UpdateMerchantStatus(r.Context(), r.PathValue("id"), status)
	if err != nil {
		writeMerchantError(w, err)
		return
	}
	platformhttp.WriteJSON(w, http.StatusOK, merchant)
}

func (s *Server) createFeeSchedule(w http.ResponseWriter, r *http.Request) {
	if s.merchants == nil {
		platformhttp.WriteError(w, http.StatusNotImplemented, "merchant fee schedules are not configured", nil)
		return
	}
	var input acquiring.CreateFeeScheduleInput
	if err := platformhttp.DecodeJSON(w, r, &input); err != nil {
		platformhttp.WriteRequestError(w, err)
		return
	}
	schedule, err := s.merchants.CreateFeeSchedule(r.Context(), r.PathValue("id"), input)
	if err != nil {
		writeMerchantError(w, err)
		return
	}
	platformhttp.WriteJSON(w, http.StatusCreated, schedule)
}

func writeMerchantError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, acquiring.ErrInvalidMerchant), errors.Is(err, acquiring.ErrInvalidFeeSchedule):
		platformhttp.WriteError(w, http.StatusUnprocessableEntity, "invalid merchant request", err.Error())
	case errors.Is(err, acquiring.ErrMerchantNotFound):
		platformhttp.WriteError(w, http.StatusNotFound, "merchant not found", nil)
	case errors.Is(err, acquiring.ErrMerchantConflict):
		platformhttp.WriteError(w, http.StatusConflict, "merchant conflict", err.Error())
	default:
		platformhttp.WriteError(w, http.StatusInternalServerError, "internal error", nil)
	}
}
