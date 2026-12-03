package issuing

import (
	"time"

	"github.com/shopspring/decimal"
)

type Channel string

const (
	ChannelPOS         Channel = "POS"
	ChannelATM         Channel = "ATM"
	ChannelEcommerce   Channel = "ECOM"
	ChannelContactless Channel = "CONTACTLESS"
)

type AuthorizationStatus string

const (
	AuthorizationStatusApproved         AuthorizationStatus = "APPROVED"
	AuthorizationStatusDeclined         AuthorizationStatus = "DECLINED"
	AuthorizationStatusReversed         AuthorizationStatus = "REVERSED"
	AuthorizationStatusExpired          AuthorizationStatus = "EXPIRED"
	AuthorizationStatusPartiallyCleared AuthorizationStatus = "PARTIALLY_CLEARED"
	AuthorizationStatusCleared          AuthorizationStatus = "CLEARED"
)

type VelocityLimit struct {
	WindowSeconds int64           `json:"window_seconds"`
	MaxCount      int32           `json:"max_count,omitempty"`
	MaxAmount     decimal.Decimal `json:"max_amount"`
}

type Authorization struct {
	ID             string              `json:"id"`
	IdempotencyKey string              `json:"idempotency_key"`
	CardID         string              `json:"card_id"`
	Amount         decimal.Decimal     `json:"amount"`
	AssetCode      string              `json:"asset_code"`
	MCC            string              `json:"mcc,omitempty"`
	Country        string              `json:"country,omitempty"`
	Channel        Channel             `json:"channel"`
	STAN           string              `json:"stan"`
	RRN            string              `json:"rrn"`
	Status         AuthorizationStatus `json:"status"`
	ResponseCode   string              `json:"response_code"`
	Reason         string              `json:"reason,omitempty"`
	HoldID         string              `json:"hold_id,omitempty"`
	RequestHash    string              `json:"request_hash"`
	OccurredAt     time.Time           `json:"occurred_at"`
	ExpiresAt      *time.Time          `json:"expires_at,omitempty"`
	CreatedAt      time.Time           `json:"created_at"`
	UpdatedAt      time.Time           `json:"updated_at"`
	FXEstimate     *FXEstimate         `json:"fx_estimate,omitempty"`
}

type AuthorizationRequest struct {
	CardID         string          `json:"card_id"`
	IdempotencyKey string          `json:"idempotency_key"`
	Amount         decimal.Decimal `json:"amount"`
	Currency       string          `json:"currency"`
	MCC            string          `json:"mcc,omitempty"`
	Country        string          `json:"country,omitempty"`
	Channel        Channel         `json:"channel"`
	STAN           string          `json:"stan"`
	RRN            string          `json:"rrn"`
	OccurredAt     time.Time       `json:"occurred_at"`
	ExpiresAt      *time.Time      `json:"expires_at,omitempty"`
}
