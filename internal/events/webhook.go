package events

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"
)

// WebhookPublisher delivers outbox events to subscriber endpoints over HTTP,
// signed with the standard shared-secret scheme: the signature covers
// timestamp.body so receivers can reject replays outside the freshness
// window and re-deliveries of the same digest. Delivery is the transport
// half of at-least-once: subscribers must dedupe on event id, which the
// payload always carries.
type WebhookPublisher struct {
	client    *http.Client
	endpoints map[string]string // event type prefix -> subscriber URL; "" matches all
	secret    string
	now       func() time.Time
}

func NewWebhookPublisher(secret string, endpoints map[string]string) *WebhookPublisher {
	return &WebhookPublisher{
		client:    &http.Client{Timeout: 10 * time.Second},
		endpoints: endpoints,
		secret:    secret,
		now:       func() time.Time { return time.Now().UTC() },
	}
}

// SignWebhook computes the receiver-verifiable signature: hex HMAC-SHA256 of
// timestamp.body. Covering the timestamp is what makes replay outside the
// freshness window detectable — a signature over the body alone is valid
// forever once intercepted.
func SignWebhook(secret, timestamp, body string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(timestamp + "." + body))
	return hex.EncodeToString(mac.Sum(nil))
}

// VerifyWebhook authenticates an inbound delivery: constant-time signature
// comparison plus the freshness window. Receivers should additionally dedupe
// on the delivery digest for replays inside the window.
func VerifyWebhook(secret, timestamp, body, signatureHex string, tolerance time.Duration, now time.Time) bool {
	unix, err := strconv.ParseInt(timestamp, 10, 64)
	if err != nil {
		return false
	}
	sentAt := time.Unix(unix, 0)
	if diff := now.Sub(sentAt); diff > tolerance || diff < -tolerance {
		return false
	}
	expected := SignWebhook(secret, timestamp, body)
	return hmac.Equal([]byte(expected), []byte(signatureHex))
}

// endpointFor resolves the most specific subscriber: exact event type, then
// the longest matching prefix, then the wildcard.
func (p *WebhookPublisher) endpointFor(eventType string) string {
	if url, ok := p.endpoints[eventType]; ok {
		return url
	}
	best := ""
	bestLen := -1
	for prefix, url := range p.endpoints {
		if prefix == "" {
			continue
		}
		if len(prefix) <= len(eventType) && eventType[:len(prefix)] == prefix && len(prefix) > bestLen {
			best, bestLen = url, len(prefix)
		}
	}
	if best != "" {
		return best
	}
	return p.endpoints[""]
}

func (p *WebhookPublisher) Publish(ctx context.Context, event Event) error {
	url := p.endpointFor(event.Type)
	if url == "" {
		return fmt.Errorf("%w: no subscriber endpoint for %s", ErrNoPublisher, event.Type)
	}
	body, err := json.Marshal(event)
	if err != nil {
		return fmt.Errorf("marshal event: %w", err)
	}
	timestamp := strconv.FormatInt(p.now().Unix(), 10)
	signature := SignWebhook(p.secret, timestamp, string(body))
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-Webhook-Timestamp", timestamp)
	request.Header.Set("X-Webhook-Signature", signature)
	request.Header.Set("X-Webhook-Event", event.Type)
	response, err := p.client.Do(request)
	if err != nil {
		return fmt.Errorf("deliver webhook: %w", err)
	}
	defer response.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 1024))
	if response.StatusCode >= 300 {
		return fmt.Errorf("subscriber returned %d", response.StatusCode)
	}
	return nil
}
