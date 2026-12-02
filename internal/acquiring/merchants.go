package acquiring

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/shopspring/decimal"
)

var (
	ErrInvalidMerchant    = errors.New("invalid merchant")
	ErrInvalidFeeSchedule = errors.New("invalid fee schedule")
	ErrMerchantNotFound   = errors.New("merchant not found")
	ErrMerchantConflict   = errors.New("merchant conflict")
)

type MerchantStatus string

const (
	MerchantStatusPending   MerchantStatus = "PENDING"
	MerchantStatusActive    MerchantStatus = "ACTIVE"
	MerchantStatusSuspended MerchantStatus = "SUSPENDED"
	MerchantStatusClosed    MerchantStatus = "CLOSED"
)

type Merchant struct {
	ID                  string          `json:"id"`
	PartyID             string          `json:"party_id"`
	Code                string          `json:"code"`
	MCC                 string          `json:"mcc"`
	Country             string          `json:"country"`
	SettlementAccountID string          `json:"settlement_account_id"`
	ReserveAccountID    string          `json:"reserve_account_id,omitempty"`
	ReserveRate         decimal.Decimal `json:"reserve_rate"`
	Status              MerchantStatus  `json:"status"`
	Metadata            map[string]any  `json:"metadata,omitempty"`
	CreatedAt           time.Time       `json:"created_at"`
	UpdatedAt           time.Time       `json:"updated_at"`
}

type CreateMerchantInput struct {
	PartyID             string          `json:"party_id"`
	Code                string          `json:"code"`
	MCC                 string          `json:"mcc"`
	Country             string          `json:"country"`
	SettlementAccountID string          `json:"settlement_account_id"`
	ReserveAccountID    string          `json:"reserve_account_id,omitempty"`
	ReserveRate         decimal.Decimal `json:"reserve_rate"`
	Metadata            map[string]any  `json:"metadata,omitempty"`
}

type FeeSchedule struct {
	ID              string          `json:"id"`
	MerchantID      string          `json:"merchant_id"`
	Version         int32           `json:"version"`
	EffectiveFrom   time.Time       `json:"effective_from"`
	MDRRate         decimal.Decimal `json:"mdr_rate"`
	FixedFee        decimal.Decimal `json:"fixed_fee"`
	InterchangeRate decimal.Decimal `json:"interchange_rate"`
	SchemeRate      decimal.Decimal `json:"scheme_rate"`
	GatewayFixed    decimal.Decimal `json:"gateway_fixed"`
	CreatedAt       time.Time       `json:"created_at"`
}

type CreateFeeScheduleInput struct {
	Version         int32           `json:"version"`
	EffectiveFrom   time.Time       `json:"effective_from"`
	MDRRate         decimal.Decimal `json:"mdr_rate"`
	FixedFee        decimal.Decimal `json:"fixed_fee"`
	InterchangeRate decimal.Decimal `json:"interchange_rate"`
	SchemeRate      decimal.Decimal `json:"scheme_rate"`
	GatewayFixed    decimal.Decimal `json:"gateway_fixed"`
}

var (
	merchantMCCPattern     = regexp.MustCompile(`^[0-9]{4}$`)
	merchantCountryPattern = regexp.MustCompile(`^[A-Z]{2}$`)
)

func ValidateCreateMerchantInput(input CreateMerchantInput) error {
	if strings.TrimSpace(input.PartyID) == "" {
		return fmt.Errorf("%w: party id is required", ErrInvalidMerchant)
	}
	if strings.TrimSpace(input.Code) == "" {
		return fmt.Errorf("%w: code is required", ErrInvalidMerchant)
	}
	if !merchantMCCPattern.MatchString(input.MCC) {
		return fmt.Errorf("%w: mcc must be 4 digits", ErrInvalidMerchant)
	}
	if !merchantCountryPattern.MatchString(input.Country) {
		return fmt.Errorf("%w: country must be an uppercase ISO 3166-1 alpha-2 code", ErrInvalidMerchant)
	}
	if strings.TrimSpace(input.SettlementAccountID) == "" {
		return fmt.Errorf("%w: settlement account id is required", ErrInvalidMerchant)
	}
	if input.ReserveRate.IsNegative() || input.ReserveRate.GreaterThan(decimal.NewFromInt(1)) {
		return fmt.Errorf("%w: reserve rate must be between 0 and 1", ErrInvalidMerchant)
	}
	return nil
}

func ValidateCreateFeeScheduleInput(input CreateFeeScheduleInput) error {
	if input.Version <= 0 {
		return fmt.Errorf("%w: version must be positive", ErrInvalidFeeSchedule)
	}
	if input.EffectiveFrom.IsZero() {
		return fmt.Errorf("%w: effective_from is required", ErrInvalidFeeSchedule)
	}
	one := decimal.NewFromInt(1)
	for name, rate := range map[string]decimal.Decimal{"mdr_rate": input.MDRRate, "interchange_rate": input.InterchangeRate, "scheme_rate": input.SchemeRate} {
		if rate.IsNegative() || rate.GreaterThan(one) {
			return fmt.Errorf("%w: %s must be between 0 and 1", ErrInvalidFeeSchedule, name)
		}
	}
	if input.FixedFee.IsNegative() || input.GatewayFixed.IsNegative() {
		return fmt.Errorf("%w: fixed fees cannot be negative", ErrInvalidFeeSchedule)
	}
	if input.InterchangeRate.Add(input.SchemeRate).GreaterThan(input.MDRRate) {
		return fmt.Errorf("%w: interchange plus scheme rates cannot exceed the mdr rate", ErrInvalidFeeSchedule)
	}
	return nil
}

var merchantTransitions = map[MerchantStatus]map[MerchantStatus]bool{
	MerchantStatusPending:   {MerchantStatusActive: true, MerchantStatusClosed: true},
	MerchantStatusActive:    {MerchantStatusSuspended: true, MerchantStatusClosed: true},
	MerchantStatusSuspended: {MerchantStatusActive: true, MerchantStatusClosed: true},
}

func ValidateMerchantTransition(from, to MerchantStatus) error {
	if from == to {
		return nil
	}
	if !merchantTransitions[from][to] {
		return fmt.Errorf("%w: cannot move merchant from %s to %s", ErrInvalidMerchant, from, to)
	}
	return nil
}
