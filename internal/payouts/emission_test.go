package payouts_test

import (
	"context"
	"testing"

	"full_card/internal/events"
	"full_card/internal/payouts"
)

func TestPayoutStateTransitionsEmitDomainEvents(t *testing.T) {
	f := newPayoutFixture(t)
	outbox := events.NewSQLOutbox(f.db.DB())
	f.service.WithEvents(events.NewEmitter(outbox))
	payout := createFor(t, f, payoutRequest("emit-1", "400.00", "KE01001001"))
	if payout.ID == "" {
		t.Fatal("payout not created")
	}
	rows, err := f.db.DB().QueryContext(context.Background(),
		`SELECT type, aggregate_type, aggregate_id::text FROM outbox_events ORDER BY created_at`)
	if err != nil {
		t.Fatalf("query outbox: %v", err)
	}
	defer rows.Close()
	var types []string
	for rows.Next() {
		var eventType, aggregateType, aggregateID string
		if err := rows.Scan(&eventType, &aggregateType, &aggregateID); err != nil {
			t.Fatalf("scan: %v", err)
		}
		if aggregateType == "payout" && aggregateID == payout.ID {
			types = append(types, eventType)
		}
	}
	if len(types) == 0 {
		t.Fatal("no payout events emitted — state transitions must reach the outbox")
	}
	// the machine passed through compliance and reservation at minimum
	want := map[string]bool{"payout.compliance_checked": false, "payout.funds_reserved": false}
	for _, eventType := range types {
		if _, ok := want[eventType]; ok {
			want[eventType] = true
		}
	}
	for eventType, seen := range want {
		if !seen {
			t.Fatalf("missing %s in emitted %v", eventType, types)
		}
	}
}

func TestPayoutsWithoutEmitterDoNotFail(t *testing.T) {
	// emission is optional — minimal deployments wire no outbox
	f := newPayoutFixture(t)
	payout := createFor(t, f, payoutRequest("emit-2", "100.00", "KE01001001"))
	if payout.Status != payouts.StatusSubmitted && payout.Status != payouts.StatusPending && payout.Status != payouts.StatusFundsReserved {
		t.Fatalf("unexpected status without emitter: %s", payout.Status)
	}
}
