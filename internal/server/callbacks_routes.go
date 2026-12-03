package server

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"time"

	"full_card/internal/events"
	"full_card/internal/platformerrors"
	"full_card/internal/platformhttp"
)

// Provider callbacks are machine-to-machine endpoints authenticated by the
// shared-secret HMAC signature — not by API keys, which is why the central
// authorization table deliberately exempts the /api/v1/callbacks prefix.
// Every layer of abuse resistance lives here instead:
//
//   - signature over timestamp.body, verified constant-time (freshness
//     window makes intercepted signatures expire)
//   - replay dedupe: the signature digest is unique in webhook_deliveries,
//     so re-deliveries inside the window are acknowledged without re-applying
//   - unknown provider references are accepted-and-ignored (200) rather than
//     erroring, because providers retry non-200s forever and the reference
//     may belong to a different environment
const callbackFreshness = 5 * time.Minute

type callbackConfig struct {
	// TreasurySecret authenticates stablecoin provider callbacks;
	// PayoutSecret authenticates rail callbacks. Empty disables the endpoint.
	TreasurySecret string
	PayoutSecret   string
}

// CallbackSecretsFromEnv wires callback authentication from deployment
// configuration: TREASURY_CALLBACK_SECRET and PAYOUT_CALLBACK_SECRET.
func CallbackSecretsFromEnv() callbackConfig {
	return callbackConfig{
		TreasurySecret: os.Getenv("TREASURY_CALLBACK_SECRET"),
		PayoutSecret:   os.Getenv("PAYOUT_CALLBACK_SECRET"),
	}
}

type providerCallback struct {
	ProviderReference string `json:"provider_reference"`
	Status            string `json:"status,omitempty"`
	ChainTxHash       string `json:"chain_transaction_hash,omitempty"`
	Confirmations     int    `json:"confirmations,omitempty"`
}

func (s *Server) callbacksRoute(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/v1/callbacks/treasury", s.treasuryCallback)
	mux.HandleFunc("POST /api/v1/callbacks/payouts", s.payoutCallback)
}

// verifyAndDedupe authenticates the delivery and records its digest. The
// second return is false when the request must not be applied — either
// unauthenticated (caller responds 401) or a replay (caller responds 200
// without re-applying; the duplicate flag distinguishes them).
func (s *Server) verifyAndDedupe(w http.ResponseWriter, r *http.Request, secret, endpoint string) (body []byte, duplicate bool, ok bool) {
	if secret == "" || s.db == nil {
		platformhttp.WriteError(w, http.StatusNotImplemented, "callbacks are not configured", nil)
		return nil, false, false
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		platformhttp.WriteError(w, http.StatusBadRequest, "unreadable body", nil)
		return nil, false, false
	}
	timestamp := r.Header.Get("X-Webhook-Timestamp")
	signature := r.Header.Get("X-Webhook-Signature")
	if !events.VerifyWebhook(secret, timestamp, string(body), signature, callbackFreshness, time.Now().UTC()) {
		platformhttp.WriteError(w, http.StatusUnauthorized, "invalid callback signature", nil)
		return nil, false, false
	}
	digest := sha256.Sum256([]byte(signature))
	result, err := s.db.DB().ExecContext(r.Context(),
		`INSERT INTO webhook_deliveries (digest, endpoint) VALUES (?, ?) ON CONFLICT (digest) DO NOTHING`,
		hex.EncodeToString(digest[:]), endpoint)
	if err != nil {
		platformerrors.WriteHTTP(w, r, err)
		return nil, false, false
	}
	if affected, _ := result.RowsAffected(); affected == 0 {
		return body, true, true // replay inside the window: acknowledge, don't re-apply
	}
	return body, false, true
}

func (s *Server) treasuryCallback(w http.ResponseWriter, r *http.Request) {
	body, duplicate, ok := s.verifyAndDedupe(w, r, s.callbacks.TreasurySecret, "treasury")
	if !ok {
		return
	}
	if duplicate {
		platformhttp.WriteJSON(w, http.StatusOK, map[string]string{"status": "duplicate"})
		return
	}
	var callback providerCallback
	if err := json.Unmarshal(body, &callback); err != nil || callback.ProviderReference == "" {
		platformhttp.WriteError(w, http.StatusBadRequest, "callback requires provider_reference", nil)
		return
	}
	if s.treasury == nil {
		platformhttp.WriteError(w, http.StatusNotImplemented, "stablecoin treasury is not configured", nil)
		return
	}
	transfer, err := s.treasury.ByProviderReference(r.Context(), callback.ProviderReference)
	if err != nil {
		// unknown references are acknowledged so the provider stops retrying
		platformhttp.WriteJSON(w, http.StatusOK, map[string]string{"status": "ignored"})
		return
	}
	// the callback is a hint; Refresh re-queries the provider so a forged
	// but correctly-signed payload can at worst trigger a status check,
	// never inject a status the provider does not confirm
	if _, err := s.treasury.Refresh(r.Context(), transfer.ID); err != nil {
		platformerrors.WriteHTTP(w, r, err)
		return
	}
	platformhttp.WriteJSON(w, http.StatusOK, map[string]string{"status": "applied"})
}

func (s *Server) payoutCallback(w http.ResponseWriter, r *http.Request) {
	body, duplicate, ok := s.verifyAndDedupe(w, r, s.callbacks.PayoutSecret, "payouts")
	if !ok {
		return
	}
	if duplicate {
		platformhttp.WriteJSON(w, http.StatusOK, map[string]string{"status": "duplicate"})
		return
	}
	var callback providerCallback
	if err := json.Unmarshal(body, &callback); err != nil || callback.ProviderReference == "" {
		platformhttp.WriteError(w, http.StatusBadRequest, "callback requires provider_reference", nil)
		return
	}
	if s.payouts == nil {
		platformhttp.WriteError(w, http.StatusNotImplemented, "payouts are not configured", nil)
		return
	}
	payout, err := s.payouts.ByProviderReference(r.Context(), callback.ProviderReference)
	if err != nil {
		platformhttp.WriteJSON(w, http.StatusOK, map[string]string{"status": "ignored"})
		return
	}
	if _, err := s.payouts.Refresh(r.Context(), payout.ID); err != nil {
		platformerrors.WriteHTTP(w, r, err)
		return
	}
	platformhttp.WriteJSON(w, http.StatusOK, map[string]string{"status": "applied"})
}
