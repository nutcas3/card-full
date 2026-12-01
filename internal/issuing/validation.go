package issuing

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

var (
	ErrInvalidProgram    = errors.New("invalid card program")
	ErrInvalidCard       = errors.New("invalid card")
	ErrInvalidTransition = errors.New("invalid card status transition")
	ErrInvalidControls   = errors.New("invalid card controls")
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
