package events_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"full_card/internal/events"
)

func TestWebhookPublisherDeliversSignedEvents(t *testing.T) {
	var received atomic.Int32
	var capturedSignature, capturedTimestamp string
	var capturedBody []byte
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedSignature = r.Header.Get("X-Webhook-Signature")
		capturedTimestamp = r.Header.Get("X-Webhook-Timestamp")
		capturedBody, _ = io.ReadAll(r.Body)
		received.Add(1)
		w.WriteHeader(200)
	}))
	defer server.Close()

	publisher := events.NewWebhookPublisher("secret-1", map[string]string{"": server.URL})
	err := publisher.Publish(context.Background(), events.Event{
		ID: "evt-1", Type: "payout.settled", Payload: map[string]any{"amount": "100"}, OccurredAt: time.Now().UTC(),
	})
	if err != nil {
		t.Fatalf("publish: %v", err)
	}
	if received.Load() != 1 {
		t.Fatal("subscriber never received the event")
	}
	if !events.VerifyWebhook("secret-1", capturedTimestamp, string(capturedBody), capturedSignature, time.Minute, time.Now().UTC()) {
		t.Fatal("receiver-side verification must accept the publisher's own signature")
	}
}

func TestVerifyWebhookRejectsTamperingStaleAndWrongSecret(t *testing.T) {
	now := time.Now().UTC()
	timestamp := strconv.FormatInt(now.Unix(), 10)
	body := `{"id":"evt-1"}`
	signature := events.SignWebhook("secret-1", timestamp, body)

	if events.VerifyWebhook("wrong-secret", timestamp, body, signature, time.Minute, now) {
		t.Fatal("wrong secret must fail verification")
	}
	if events.VerifyWebhook("secret-1", timestamp, body+"tampered", signature, time.Minute, now) {
		t.Fatal("tampered body must fail verification")
	}
	stale := strconv.FormatInt(now.Add(-10*time.Minute).Unix(), 10)
	staleSig := events.SignWebhook("secret-1", stale, body)
	if events.VerifyWebhook("secret-1", stale, body, staleSig, time.Minute, now) {
		t.Fatal("stale timestamp outside the freshness window must fail — replay protection")
	}
	if events.VerifyWebhook("secret-1", "not-a-number", body, signature, time.Minute, now) {
		t.Fatal("malformed timestamp must fail")
	}
	if !events.VerifyWebhook("secret-1", timestamp, body, signature, time.Minute, now) {
		t.Fatal("fresh valid signature must pass")
	}
}

func TestWebhookPublisherRoutesByEventTypePrefix(t *testing.T) {
	var payoutHits, wildcardHits atomic.Int32
	payoutServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { payoutHits.Add(1) }))
	defer payoutServer.Close()
	wildcardServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { wildcardHits.Add(1) }))
	defer wildcardServer.Close()

	publisher := events.NewWebhookPublisher("s", map[string]string{"payout.": payoutServer.URL, "": wildcardServer.URL})
	_ = publisher.Publish(context.Background(), events.Event{ID: "1", Type: "payout.settled", Payload: map[string]any{}, OccurredAt: time.Now().UTC()})
	_ = publisher.Publish(context.Background(), events.Event{ID: "2", Type: "treasury.transfer.confirmed", Payload: map[string]any{}, OccurredAt: time.Now().UTC()})
	if payoutHits.Load() != 1 || wildcardHits.Load() != 1 {
		t.Fatalf("routing wrong: payout %d wildcard %d", payoutHits.Load(), wildcardHits.Load())
	}
}

func TestWebhookPublisherRetriesOnSubscriberFailure(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(500) }))
	defer server.Close()
	publisher := events.NewWebhookPublisher("s", map[string]string{"": server.URL})
	err := publisher.Publish(context.Background(), events.Event{ID: "1", Type: "x", Payload: map[string]any{}, OccurredAt: time.Now().UTC()})
	if err == nil {
		t.Fatal("subscriber 500 must surface as an error so the dispatcher retries")
	}
}
