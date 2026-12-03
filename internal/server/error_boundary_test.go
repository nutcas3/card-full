package server

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"full_card/internal/acquiring"
	"full_card/internal/fx"
	"full_card/internal/invoicing"
	"full_card/internal/issuing"
	"full_card/internal/ledger"
	"full_card/internal/payouts"
	"full_card/internal/platformerrors"
	"full_card/internal/reconciliation"
	"full_card/internal/settlement"
	"full_card/internal/stablecoin"
	"full_card/internal/tax"
)

// the architectural contract: every module's sentinel errors produce the
// status codes the old per-module writers produced — now from one table.
func TestDomainSentinelsMapToCorrectStatuses(t *testing.T) {
	cases := []struct {
		name       string
		err        error
		wantStatus int
	}{
		{"ledger not found", ledger.ErrNotFound, 404},
		{"ledger insufficient funds", ledger.ErrInsufficientFunds, 422},
		{"ledger idempotency conflict", ledger.ErrIdempotencyConflict, 409},
		{"ledger unbalanced", ledger.ErrUnbalancedJournal, 422},
		{"acquiring invalid capture", acquiring.ErrInvalidCapture, 422},
		{"acquiring idempotency", acquiring.ErrIdempotencyConflict, 409},
		{"issuing invalid transition", issuing.ErrInvalidTransition, 409},
		{"payouts invalid", payouts.ErrInvalidPayout, 422},
		{"payouts transition", payouts.ErrInvalidTransition, 409},
		{"stablecoin screening", stablecoin.ErrScreeningFailed, 422},
		{"stablecoin not found", stablecoin.ErrNotFound, 404},
		{"fx quote expired", fx.ErrQuoteExpired, 422},
		{"invoicing invalid", invoicing.ErrInvalidInvoice, 422},
		{"reconciliation invalid", reconciliation.ErrInvalidRequest, 422},
		{"settlement invalid", settlement.ErrInvalidRequest, 422},
		{"tax invalid rule", tax.ErrInvalidRule, 422},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			platformerrors.WriteHTTP(recorder, httptest.NewRequest("POST", "/api/v1/x", nil), tc.err)
			if recorder.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d", recorder.Code, tc.wantStatus)
			}
			var body map[string]map[string]any
			if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
				t.Fatalf("non-json error body: %v", err)
			}
			if body["error"]["code"] == "internal" {
				t.Fatalf("sentinel produced generic internal code — registration missing")
			}
		})
	}
}

// errors crossing layer boundaries keep classification: a ledger error
// wrapped deep inside acquiring shaping still produces 422/409, never 500.
func TestCrossLayerErrorsKeepClassification(t *testing.T) {
	shaped := platformerrors.E("acquiring.capture.post_journal",
		platformerrors.E("ledger.post_journal.insert_entry",
			fmt.Errorf("wrap: %w", ledger.ErrUnbalancedJournal)))
	recorder := httptest.NewRecorder()
	platformerrors.WriteHTTP(recorder, httptest.NewRequest("POST", "/x", nil), shaped)
	if recorder.Code != 422 {
		t.Fatalf("cross-layer sentinel produced %d, want 422", recorder.Code)
	}
	if !strings.Contains(recorder.Body.String(), "unbalanced_journal") {
		t.Fatalf("client code missing: %s", recorder.Body.String())
	}
}

// raw database/runtime failures are internal: generic message, no leakage.
func TestRawFailuresNeverLeakInternals(t *testing.T) {
	shaped := platformerrors.E("acquiring.capture.post_journal", fmt.Errorf("pq: deadlock detected in tx 52441 on relation ledger_postings"))
	recorder := httptest.NewRecorder()
	platformerrors.WriteHTTP(recorder, httptest.NewRequest("POST", "/x", nil), shaped)
	if recorder.Code != 500 {
		t.Fatalf("status = %d, want 500", recorder.Code)
	}
	body := recorder.Body.String()
	if strings.Contains(body, "deadlock") || strings.Contains(body, "ledger_postings") || strings.Contains(body, "pq:") {
		t.Fatalf("internal detail leaked: %s", body)
	}
}
