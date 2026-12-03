package server

import (
	"net/http"

	"full_card/internal/platformhttp"
)

func (s *Server) Routes() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /{$}", s.HelloWorldHandler)
	mux.HandleFunc("GET /health", s.healthHandler)
	mux.HandleFunc("GET /ready", s.readinessHandler)

	s.partiesRoute(mux)
	s.merchantsRoute(mux)
	s.cardsRoute(mux)
	s.acquiringRoute(mux)
	s.issuingRoute(mux)
	s.taxRoute(mux)
	s.invoicingRoute(mux)
	s.payoutsRoute(mux)
	s.settlementsRoute(mux)
	s.reconciliationRoute(mux)
	s.ledgerRoute(mux)
	s.fxRoute(mux)
	s.stablecoinRoute(mux)
	s.callbacksRoute(mux)

	return platformhttp.Chain(
		s.rateLimitMiddleware(s.corsMiddleware(s.auditMutations(s.authorize(mux)))),
		platformhttp.RequestID,
		platformhttp.SecurityHeaders,
	)
}

func idempotentNotImplemented(feature string) http.Handler {
	return platformhttp.RequireIdempotencyKey(platformhttp.NotImplemented(feature))
}

func (s *Server) corsMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		allowedOrigins := s.cfg.AllowedOrigins
		if len(allowedOrigins) == 0 {
			allowedOrigins = []string{"http://localhost:3000"}
		}
		origin := r.Header.Get("Origin")
		for _, allowed := range allowedOrigins {
			if origin == allowed {
				w.Header().Set("Access-Control-Allow-Origin", allowed)
				break
			}
		}
		w.Header().Set("Vary", "Origin")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS, PATCH")
		w.Header().Set("Access-Control-Allow-Headers", "Accept, Authorization, Content-Type, X-CSRF-Token, Idempotency-Key")
		w.Header().Set("Access-Control-Allow-Credentials", "false")

		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}

		next.ServeHTTP(w, r)
	})
}

func (s *Server) HelloWorldHandler(w http.ResponseWriter, r *http.Request) {
	platformhttp.WriteJSON(w, http.StatusOK, map[string]string{"message": "Hello World"})
}

func (s *Server) healthHandler(w http.ResponseWriter, r *http.Request) {
	platformhttp.WriteJSON(w, http.StatusOK, map[string]string{"status": "up"})
}

func (s *Server) readinessHandler(w http.ResponseWriter, r *http.Request) {
	if s.db == nil {
		platformhttp.WriteError(w, http.StatusServiceUnavailable, "database dependency is not configured", nil)
		return
	}
	health := s.db.Health()
	if health["status"] != "up" {
		platformhttp.WriteJSON(w, http.StatusServiceUnavailable, health)
		return
	}
	platformhttp.WriteJSON(w, http.StatusOK, health)
}

func (s *Server) rateLimitMiddleware(next http.Handler) http.Handler {
	if s.rateLimiter == nil {
		return next
	}
	return s.rateLimiter.Middleware(next)
}
