package server

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/uptrace/bun"

	"full_card/internal/platformhttp"
)

// AuditStore persists audit events for financial mutations. Implemented by
// the sqlAuditStore in production; tests use fakes.
type AuditStore interface {
	Record(ctx context.Context, event auditRecord) error
}

type auditRecord struct {
	ActorID    string
	Action     string
	Resource   string
	ResourceID string
	Outcome    string
	OccurredAt time.Time
}

// NewSQLAuditStore persists audit events to the audit_events table.
func NewSQLAuditStore(db *bun.DB) AuditStore {
	return sqlAuditStore{db: db}
}

type sqlAuditStore struct {
	db *bun.DB
}

func (s sqlAuditStore) Record(ctx context.Context, event auditRecord) error {
	metadata, _ := json.Marshal(map[string]any{})
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO audit_events (actor_id, action, resource, resource_id, outcome, metadata, occurred_at)
		VALUES (?, ?, ?, ?, ?, ?::jsonb, ?)`,
		event.ActorID, event.Action, event.Resource, event.ResourceID, event.Outcome, string(metadata), event.OccurredAt)
	return err
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(status int) {
	r.status = status
	r.ResponseWriter.WriteHeader(status)
}

// auditMutations records an audit event for every authenticated mutating
// /api call after it completes, capturing actor, action, resource and
// outcome. Reads are excluded — they dominate volume without informing
// financial forensics. Bodies and secrets are never recorded; the audit
// record carries actor, method, path and outcome only.
func (s *Server) auditMutations(next http.Handler) http.Handler {
	if s.audit == nil {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/api/") || r.Method == http.MethodGet {
			next.ServeHTTP(w, r)
			return
		}
		recorder := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(recorder, r)
		principal, ok := platformhttp.PrincipalFromContext(r.Context())
		actor := "anonymous"
		if ok {
			actor = principal.Name
		}
		outcome := "SUCCESS"
		if recorder.status == http.StatusUnauthorized || recorder.status == http.StatusForbidden {
			outcome = "DENIED"
		} else if recorder.status >= 400 {
			outcome = "FAILURE"
		}
		resource, resourceID := splitResource(r.URL.Path)
		// record asynchronously: audit failure must never block money
		// movement, and the event carries everything needed for forensics
		go s.audit.Record(context.Background(), auditRecord{
			ActorID:    actor,
			Action:     r.Method,
			Resource:   resource,
			ResourceID: resourceID,
			Outcome:    outcome,
			OccurredAt: time.Now().UTC(),
		})
	})
}

func splitResource(path string) (string, string) {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) < 3 {
		return path, ""
	}
	resource := parts[2] // api/v1/<resource>
	resourceID := ""
	if len(parts) > 3 {
		resourceID = parts[3]
	}
	return resource, resourceID
}
