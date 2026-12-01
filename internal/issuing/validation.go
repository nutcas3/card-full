package issuing

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

var (
	ErrInvalidProgram       = errors.New("invalid card program")
	ErrInvalidCard          = errors.New("invalid card")
	ErrInvalidTransition    = errors.New("invalid card status transition")
	ErrInvalidControls      = errors.New("invalid card controls")
	ErrInvalidAuthorization = errors.New("invalid authorization request")
	ErrIdempotencyConflict  = errors.New("authorization idempotency key was used with a different request")
)

var (
	binPattern     = regexp.MustCompile(`^[0-9]{6,8}$`)
	last4Pattern   = regexp.MustCompile(`^[0-9]{4}$`)
	mccPattern     = regexp.MustCompile(`^[0-9]{4}$`)
	countryPattern = regexp.MustCompile(`^[A-Z]{2}$`)
)

func ValidateProgramStatus(status string) error {
	switch status {
	case "ACTIVE", "SUSPENDED", "CLOSED":
		return nil
	default:
		return fmt.Errorf("%w: unsupported program status %q", ErrInvalidProgram, status)
	}
}

func ValidateCreateProgramInput(input CreateProgramInput) error {
	if strings.TrimSpace(input.Code) == "" {
		return fmt.Errorf("%w: code is required", ErrInvalidProgram)
	}
	if strings.TrimSpace(input.Name) == "" {
		return fmt.Errorf("%w: name is required", ErrInvalidProgram)
	}
	if !binPattern.MatchString(input.BIN) {
		return fmt.Errorf("%w: bin must be 6 to 8 digits", ErrInvalidProgram)
	}
	if strings.TrimSpace(input.AssetCode) == "" {
		return fmt.Errorf("%w: asset code is required", ErrInvalidProgram)
	}
	return nil
}

func ValidateCreateCardInput(input CreateCardInput) error {
	if strings.TrimSpace(input.ProgramID) == "" || strings.TrimSpace(input.PartyID) == "" {
		return fmt.Errorf("%w: program id and party id are required", ErrInvalidCard)
	}
	if strings.TrimSpace(input.LedgerAccountID) == "" {
		return fmt.Errorf("%w: ledger account id is required", ErrInvalidCard)
	}
	if !binPattern.MatchString(input.BIN) {
		return fmt.Errorf("%w: bin must be 6 to 8 digits", ErrInvalidCard)
	}
	if !last4Pattern.MatchString(input.Last4) {
		return fmt.Errorf("%w: last4 must be exactly 4 digits", ErrInvalidCard)
	}
	if strings.TrimSpace(input.TokenRef) == "" {
		return fmt.Errorf("%w: token reference is required", ErrInvalidCard)
	}
	if input.ExpiryMonth != nil && (*input.ExpiryMonth < 1 || *input.ExpiryMonth > 12) {
		return fmt.Errorf("%w: expiry month must be between 1 and 12", ErrInvalidCard)
	}
	return ValidateControls(input.Controls)
}

func ValidateControls(controls Controls) error {
	for _, mcc := range controls.AllowedMCCs {
		if !mccPattern.MatchString(mcc) {
			return fmt.Errorf("%w: allowed mcc %q must be 4 digits", ErrInvalidControls, mcc)
		}
	}
	for _, mcc := range controls.BlockedMCCs {
		if !mccPattern.MatchString(mcc) {
			return fmt.Errorf("%w: blocked mcc %q must be 4 digits", ErrInvalidControls, mcc)
		}
	}
	for _, country := range controls.AllowedCountries {
		if !countryPattern.MatchString(country) {
			return fmt.Errorf("%w: country %q must be an uppercase ISO 3166-1 alpha-2 code", ErrInvalidControls, country)
		}
	}
	for _, limit := range controls.VelocityLimits {
		if err := ValidateVelocityLimit(limit); err != nil {
			return err
		}
	}
	return nil
}

var cardTransitions = map[CardStatus]map[CardStatus]bool{
	CardStatusPending: {CardStatusActive: true, CardStatusTerminated: true},
	CardStatusActive:  {CardStatusFrozen: true, CardStatusTerminated: true, CardStatusExpired: true, CardStatusReplaced: true},
	CardStatusFrozen:  {CardStatusActive: true, CardStatusTerminated: true, CardStatusExpired: true},
	CardStatusExpired: {CardStatusReplaced: true, CardStatusTerminated: true},
}

func ValidateCardTransition(from, to CardStatus) error {
	if !isCardStatus(from) || !isCardStatus(to) {
		return fmt.Errorf("%w: unsupported card status", ErrInvalidCard)
	}
	if from == to {
		return nil
	}
	if !cardTransitions[from][to] {
		return fmt.Errorf("%w: cannot move card from %s to %s", ErrInvalidTransition, from, to)
	}
	return nil
}

func isCardStatus(status CardStatus) bool {
	switch status {
	case CardStatusPending, CardStatusActive, CardStatusFrozen, CardStatusTerminated, CardStatusExpired, CardStatusReplaced:
		return true
	default:
		return false
	}
}

func ValidateAuthorizationRequest(request AuthorizationRequest) error {
	if strings.TrimSpace(request.IdempotencyKey) == "" {
		return fmt.Errorf("%w: idempotency key is required", ErrInvalidAuthorization)
	}
	if strings.TrimSpace(request.CardID) == "" {
		return fmt.Errorf("%w: card id is required", ErrInvalidAuthorization)
	}
	if !request.Amount.IsPositive() {
		return fmt.Errorf("%w: amount must be positive", ErrInvalidAuthorization)
	}
	if len(request.Currency) != 3 || strings.ToUpper(request.Currency) != request.Currency {
		return fmt.Errorf("%w: currency must be an uppercase ISO 4217 code", ErrInvalidAuthorization)
	}
	switch request.Channel {
	case ChannelPOS, ChannelATM, ChannelEcommerce, ChannelContactless:
	default:
		return fmt.Errorf("%w: unsupported channel %q", ErrInvalidAuthorization, request.Channel)
	}
	if strings.TrimSpace(request.STAN) == "" || strings.TrimSpace(request.RRN) == "" {
		return fmt.Errorf("%w: stan and rrn are required", ErrInvalidAuthorization)
	}
	if request.MCC != "" && !mccPattern.MatchString(request.MCC) {
		return fmt.Errorf("%w: mcc must be 4 digits", ErrInvalidAuthorization)
	}
	if request.Country != "" && !countryPattern.MatchString(request.Country) {
		return fmt.Errorf("%w: country must be an uppercase ISO 3166-1 alpha-2 code", ErrInvalidAuthorization)
	}
	return nil
}

func ValidateVelocityLimit(limit VelocityLimit) error {
	if limit.WindowSeconds <= 0 {
		return fmt.Errorf("%w: velocity window must be positive", ErrInvalidControls)
	}
	if limit.MaxCount < 0 {
		return fmt.Errorf("%w: velocity max count cannot be negative", ErrInvalidControls)
	}
	if limit.MaxAmount.IsNegative() {
		return fmt.Errorf("%w: velocity max amount cannot be negative", ErrInvalidControls)
	}
	if limit.MaxCount == 0 && limit.MaxAmount.IsZero() {
		return fmt.Errorf("%w: velocity limit must constrain count or amount", ErrInvalidControls)
	}
	return nil
}
