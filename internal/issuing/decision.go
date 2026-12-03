package issuing

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/uptrace/bun"

	"full_card/internal/ledger"

	"github.com/shopspring/decimal"
)

const (
	ResponseApproved               = "00"
	ResponseDoNotHonor             = "05"
	ResponseInsufficientFunds      = "51"
	ResponseExpiredCard            = "54"
	ResponseExceedsAmountLimit     = "61"
	ResponseExceedsCountLimit      = "65"
	ResponseDuplicateTransmission  = "94"
	authorizationHoldReferenceType = "card_authorization"
)

type DecisionService struct {
	db     *bun.DB
	cards  *SQLStore
	ledger ledger.Service
	fx     *FXConfig
	now    func() time.Time
}

func NewDecisionService(db *bun.DB, cards *SQLStore, ledgerService ledger.Service) *DecisionService {
	return &DecisionService{db: db, cards: cards, ledger: ledgerService, now: time.Now}
}

// WithFX enables cross-currency authorization and clearing under the
// fixed-rate guarantee model: holds size at the authorization-time estimated
// rate and the house realizes variance against the clearing-time actual.
func (s *DecisionService) WithFX(config FXConfig) *DecisionService {
	s.fx = &config
	return s
}

func authorizationRequestHash(request AuthorizationRequest) (string, error) {
	canonical := struct {
		CardID     string `json:"card_id"`
		Amount     string `json:"amount"`
		Currency   string `json:"currency"`
		MCC        string `json:"mcc"`
		Country    string `json:"country"`
		Channel    string `json:"channel"`
		STAN       string `json:"stan"`
		RRN        string `json:"rrn"`
		OccurredAt string `json:"occurred_at"`
	}{
		CardID:     request.CardID,
		Amount:     request.Amount.String(),
		Currency:   request.Currency,
		MCC:        request.MCC,
		Country:    request.Country,
		Channel:    string(request.Channel),
		STAN:       request.STAN,
		RRN:        request.RRN,
		OccurredAt: request.OccurredAt.UTC().Format(time.RFC3339Nano),
	}
	encoded, err := json.Marshal(canonical)
	if err != nil {
		return "", fmt.Errorf("marshal authorization request: %w", err)
	}
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:]), nil
}

func (s *DecisionService) Authorize(ctx context.Context, request AuthorizationRequest) (Authorization, error) {
	if err := ValidateAuthorizationRequest(request); err != nil {
		return Authorization{}, err
	}
	if request.OccurredAt.IsZero() {
		request.OccurredAt = s.now().UTC()
	}
	requestHash, err := authorizationRequestHash(request)
	if err != nil {
		return Authorization{}, err
	}

	if existing, err := authorizationByIdempotencyKey(ctx, s.db, request.IdempotencyKey); err == nil {
		if existing.RequestHash != requestHash {
			return Authorization{}, fmt.Errorf("%w: %s", ErrIdempotencyConflict, request.IdempotencyKey)
		}
		return existing, nil
	} else if !errors.Is(err, ErrNotFound) {
		return Authorization{}, err
	}

	card, err := s.cards.GetCard(ctx, request.CardID)
	if err != nil {
		return Authorization{}, err
	}

	if duplicate, err := authorizationByNetworkReference(ctx, s.db, card.ID, request.STAN, request.RRN); err == nil {
		return duplicate, nil
	} else if !errors.Is(err, ErrNotFound) {
		return Authorization{}, err
	}

	if code, reason, declined := evaluateStaticRules(card, request); declined {
		return s.recordDecision(ctx, request, requestHash, AuthorizationStatusDeclined, code, reason, "")
	}

	if code, reason, declined, err := s.evaluateVelocity(ctx, card, request); err != nil {
		return Authorization{}, err
	} else if declined {
		return s.recordDecision(ctx, request, requestHash, AuthorizationStatusDeclined, code, reason, "")
	}

	return s.approve(ctx, card, request, requestHash)
}

func evaluateStaticRules(card Card, request AuthorizationRequest) (code, reason string, declined bool) {
	if card.Status != CardStatusActive {
		if card.Status == CardStatusExpired {
			return ResponseExpiredCard, "card_expired", true
		}
		return ResponseDoNotHonor, "card_not_active", true
	}
	if !channelEnabled(card.Controls, request.Channel) {
		return ResponseDoNotHonor, "channel_disabled", true
	}
	for _, blocked := range card.Controls.BlockedMCCs {
		if request.MCC != "" && blocked == request.MCC {
			return ResponseDoNotHonor, "mcc_blocked", true
		}
	}
	if len(card.Controls.AllowedMCCs) > 0 && !containsString(card.Controls.AllowedMCCs, request.MCC) {
		return ResponseDoNotHonor, "mcc_not_allowed", true
	}
	if len(card.Controls.AllowedCountries) > 0 && !containsString(card.Controls.AllowedCountries, request.Country) {
		return ResponseDoNotHonor, "country_not_allowed", true
	}
	return "", "", false
}

func channelEnabled(controls Controls, channel Channel) bool {
	switch channel {
	case ChannelATM:
		return controls.ATMEnabled
	case ChannelContactless:
		return controls.ContactlessEnabled
	case ChannelEcommerce:
		return controls.OnlineEnabled
	default:
		return true
	}
}

func (s *DecisionService) evaluateVelocity(ctx context.Context, card Card, request AuthorizationRequest) (code, reason string, declined bool, err error) {
	for _, limit := range card.Controls.VelocityLimits {
		since := request.OccurredAt.Add(-time.Duration(limit.WindowSeconds) * time.Second)
		stats, err := authorizationVelocityStats(ctx, s.db, card.ID, since)
		if err != nil {
			return "", "", false, err
		}
		if limit.MaxCount > 0 && stats.Count+1 > limit.MaxCount {
			return ResponseExceedsCountLimit, "velocity_count_exceeded", true, nil
		}
		if !limit.MaxAmount.IsZero() && stats.Total.Add(request.Amount).GreaterThan(limit.MaxAmount) {
			return ResponseExceedsAmountLimit, "velocity_amount_exceeded", true, nil
		}
	}
	return "", "", false, nil
}

func (s *DecisionService) approve(ctx context.Context, card Card, request AuthorizationRequest, requestHash string) (Authorization, error) {
	holdAmount, fundingAsset, estimate, err := s.sizeHold(ctx, card, request)
	if err != nil {
		return Authorization{}, err
	}
	hold, err := s.ledger.PlaceHold(ctx, ledger.Hold{
		AccountID:      card.LedgerAccountID,
		AssetCode:      fundingAsset,
		Amount:         holdAmount,
		ReferenceType:  authorizationHoldReferenceType,
		ReferenceID:    request.IdempotencyKey,
		IdempotencyKey: "card-auth-hold:" + request.IdempotencyKey,
		ExpiresAt:      request.ExpiresAt,
	})
	if errors.Is(err, ledger.ErrInsufficientFunds) {
		return s.recordDecision(ctx, request, requestHash, AuthorizationStatusDeclined, ResponseInsufficientFunds, "insufficient_funds", "")
	}
	if err != nil {
		return Authorization{}, fmt.Errorf("place authorization hold: %w", err)
	}

	authorization, err := s.recordDecision(ctx, request, requestHash, AuthorizationStatusApproved, ResponseApproved, "", hold.ID)
	if err == nil && estimate != nil {
		if updated, updateErr := s.attachEstimate(ctx, authorization.ID, estimate); updateErr == nil {
			authorization = updated
		}
	}
	if err != nil {
		if releaseErr := s.releaseHoldBestEffort(hold.ID); releaseErr != nil {
			return Authorization{}, fmt.Errorf("record authorization: %w (additionally failed to release hold %s: %v)", err, hold.ID, releaseErr)
		}
		if errors.Is(err, errDuplicateNetworkReference) {
			if duplicate, lookupErr := authorizationByNetworkReference(ctx, s.db, card.ID, request.STAN, request.RRN); lookupErr == nil {
				return duplicate, nil
			}
		}
		return Authorization{}, err
	}
	return authorization, nil
}

var errDuplicateNetworkReference = errors.New("duplicate network reference")

func (s *DecisionService) releaseHoldBestEffort(holdID string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, err := s.ledger.ReleaseHold(ctx, holdID)
	return err
}

func (s *DecisionService) recordDecision(ctx context.Context, request AuthorizationRequest, requestHash string, status AuthorizationStatus, code, reason, holdID string) (Authorization, error) {
	authorization := Authorization{
		IdempotencyKey: request.IdempotencyKey,
		CardID:         request.CardID,
		Amount:         request.Amount,
		AssetCode:      request.Currency,
		MCC:            request.MCC,
		Country:        request.Country,
		Channel:        request.Channel,
		STAN:           request.STAN,
		RRN:            request.RRN,
		Status:         status,
		ResponseCode:   code,
		Reason:         reason,
		HoldID:         holdID,
		RequestHash:    requestHash,
		OccurredAt:     request.OccurredAt,
		ExpiresAt:      request.ExpiresAt,
	}
	stored, err := saveAuthorization(ctx, s.db, authorization)
	if err == nil {
		return stored, nil
	}
	if existing, lookupErr := authorizationByIdempotencyKey(ctx, s.db, request.IdempotencyKey); lookupErr == nil {
		if existing.RequestHash != requestHash {
			return Authorization{}, fmt.Errorf("%w: %s", ErrIdempotencyConflict, request.IdempotencyKey)
		}
		return existing, nil
	}
	if isNetworkReferenceViolation(err) {
		return Authorization{}, errDuplicateNetworkReference
	}
	return Authorization{}, fmt.Errorf("record authorization decision: %w", err)
}

func isNetworkReferenceViolation(err error) bool {
	return err != nil && strings.Contains(err.Error(), "card_authorizations_card_id_stan_rrn_key")
}

func containsString(values []string, target string) bool {
	return slices.Contains(values, target)
}

func (s *DecisionService) GetAuthorization(ctx context.Context, id string) (Authorization, error) {
	return authorizationByID(ctx, s.db, id)
}

// sizeHold determines the hold amount and asset. Same-currency
// authorizations hold the transaction amount unchanged. Cross-currency
// authorizations convert at the authorization-time estimate — the immutable
// FXEstimate records the rate; original amounts are never overwritten.
func (s *DecisionService) sizeHold(ctx context.Context, card Card, request AuthorizationRequest) (decimal.Decimal, string, *FXEstimate, error) {
	account, err := s.ledger.GetAccount(ctx, card.LedgerAccountID)
	if err != nil {
		return decimal.Zero, "", nil, fmt.Errorf("load funding account: %w", err)
	}
	fundingAsset := account.AssetCode
	if request.Currency == fundingAsset {
		return request.Amount, fundingAsset, nil, nil
	}
	if s.fx == nil {
		return decimal.Zero, "", nil, ErrCrossCurrencyUnsupported
	}
	asset, err := s.ledger.GetAsset(ctx, fundingAsset)
	if err != nil {
		return decimal.Zero, "", nil, fmt.Errorf("load funding asset: %w", err)
	}
	amount, estimate, err := s.fx.convertAtEstimate(ctx, request.Amount, request.Currency, fundingAsset, asset.Scale, request.OccurredAt)
	if err != nil {
		return decimal.Zero, "", nil, err
	}
	return amount, fundingAsset, estimate, nil
}

func (s *DecisionService) attachEstimate(ctx context.Context, authorizationID string, estimate *FXEstimate) (Authorization, error) {
	encoded, err := json.Marshal(estimate)
	if err != nil {
		return Authorization{}, err
	}
	return scanAuthorization(s.db.QueryRowContext(ctx, `
		UPDATE card_authorizations SET fx_estimate = ?::jsonb, updated_at = NOW() WHERE id = ?::uuid
		RETURNING `+authorizationColumns, string(encoded), authorizationID))
}
