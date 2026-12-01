package server

import (
	"errors"
	"net/http"
	"time"

	"full_card/internal/platformhttp"
	"full_card/internal/tax"
)

type taxPackagesResponse struct {
	Items []tax.PackageInfo `json:"items"`
}

type taxReloadResponse struct {
	Items      []tax.PackageInfo `json:"items"`
	ReloadedAt time.Time         `json:"reloaded_at"`
}

func (s *Server) taxRoute(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/v1/tax/calculations/preview", s.previewTaxCalculation)
	mux.HandleFunc("GET /api/v1/tax/packages", s.listTaxPackages)
	mux.HandleFunc("POST /api/v1/tax/packages/reload", s.reloadTaxPackages)
	mux.Handle("GET /api/v1/tax/liabilities", platformhttp.NotImplemented("tax liability reporting"))
}

func (s *Server) previewTaxCalculation(w http.ResponseWriter, r *http.Request) {
	var input tax.Context
	if err := platformhttp.DecodeJSON(w, r, &input); err != nil {
		platformhttp.WriteRequestError(w, err)
		return
	}
	calculation, err := s.taxEngine.Calculate(r.Context(), input)
	if err != nil {
		writeTaxError(w, err)
		return
	}
	platformhttp.WriteJSON(w, http.StatusOK, calculation)
}

func (s *Server) listTaxPackages(w http.ResponseWriter, r *http.Request) {
	at := time.Now().UTC()
	if raw := r.URL.Query().Get("at"); raw != "" {
		parsed, err := time.Parse(time.RFC3339Nano, raw)
		if err != nil {
			platformhttp.WriteErrorCode(w, http.StatusBadRequest, "invalid_timestamp", "at must be an RFC3339 timestamp", nil)
			return
		}
		at = parsed.UTC()
	}
	packages, err := s.taxEngine.ActivePackages(r.Context(), at)
	if err != nil {
		writeTaxError(w, err)
		return
	}
	platformhttp.WriteJSON(w, http.StatusOK, taxPackagesResponse{Items: packages})
}

func (s *Server) reloadTaxPackages(w http.ResponseWriter, r *http.Request) {
	if err := s.taxEngine.Reload(r.Context()); err != nil {
		writeTaxError(w, err)
		return
	}
	packages, err := s.taxEngine.ActivePackages(r.Context(), time.Now().UTC())
	if err != nil {
		writeTaxError(w, err)
		return
	}
	platformhttp.WriteJSON(w, http.StatusOK, taxReloadResponse{Items: packages, ReloadedAt: time.Now().UTC()})
}

func writeTaxError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, tax.ErrInvalidContext), errors.Is(err, tax.ErrInvalidAmount):
		platformhttp.WriteError(w, http.StatusUnprocessableEntity, "invalid tax calculation input", err.Error())
	case errors.Is(err, tax.ErrNotImplemented):
		platformhttp.WriteError(w, http.StatusNotImplemented, "tax engine is not configured", nil)
	case errors.Is(err, tax.ErrInvalidPackage):
		platformhttp.WriteError(w, http.StatusUnprocessableEntity, "invalid tax rule package", err.Error())
	default:
		platformhttp.WriteError(w, http.StatusInternalServerError, "tax operation failed", nil)
	}
}
