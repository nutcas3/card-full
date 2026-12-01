package cardholder

import (
	"errors"
	"fmt"
	"strings"
)

var (
	ErrInvalidParty      = errors.New("invalid party")
	ErrInvalidTransition = errors.New("invalid kyc status transition")
)

func validateType(partyType PartyType) error {
	switch partyType {
	case PartyTypeIndividual, PartyTypeBusiness, PartyTypeMerchant, PartyTypeProvider:
		return nil
	default:
		return fmt.Errorf("%w: unsupported party type %q", ErrInvalidParty, partyType)
	}
}

func ValidateStatus(status KYCStatus) error {
	switch status {
	case KYCStatusPending, KYCStatusApproved, KYCStatusRejected, KYCStatusReview:
		return nil
	default:
		return fmt.Errorf("%w: unsupported kyc status %q", ErrInvalidParty, status)
	}
}

func validateCountry(country string) error {
	if len(country) != 2 || strings.ToUpper(country) != country {
		return fmt.Errorf("%w: country must be an uppercase ISO 3166-1 alpha-2 code", ErrInvalidParty)
	}
	return nil
}

func ValidateCreateInput(input CreatePartyInput) error {
	if err := validateType(input.Type); err != nil {
		return err
	}
	if strings.TrimSpace(input.LegalName) == "" {
		return fmt.Errorf("%w: legal name is required", ErrInvalidParty)
	}
	return validateCountry(input.Country)
}

var kycTransitions = map[KYCStatus]map[KYCStatus]bool{
	KYCStatusPending:  {KYCStatusReview: true, KYCStatusApproved: true, KYCStatusRejected: true},
	KYCStatusReview:   {KYCStatusApproved: true, KYCStatusRejected: true},
	KYCStatusApproved: {KYCStatusReview: true},
	KYCStatusRejected: {KYCStatusReview: true},
}

func ValidateKYCTransition(from, to KYCStatus) error {
	if err := ValidateStatus(from); err != nil {
		return err
	}
	if err := ValidateStatus(to); err != nil {
		return err
	}
	if from == to {
		return nil
	}
	if !kycTransitions[from][to] {
		return fmt.Errorf("%w: cannot move kyc status from %s to %s", ErrInvalidTransition, from, to)
	}
	return nil
}
