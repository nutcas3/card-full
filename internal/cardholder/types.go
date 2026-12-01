package cardholder

import "time"

type PartyType string

const (
	PartyTypeIndividual PartyType = "INDIVIDUAL"
	PartyTypeBusiness   PartyType = "BUSINESS"
	PartyTypeMerchant   PartyType = "MERCHANT"
	PartyTypeProvider   PartyType = "PROVIDER"
)

type KYCStatus string

const (
	KYCStatusPending  KYCStatus = "PENDING"
	KYCStatusApproved KYCStatus = "APPROVED"
	KYCStatusRejected KYCStatus = "REJECTED"
	KYCStatusReview   KYCStatus = "REVIEW"
)

type Party struct {
	ID        string         `json:"id"`
	Type      PartyType      `json:"type"`
	LegalName string         `json:"legal_name"`
	Country   string         `json:"country"`
	Resident  bool           `json:"resident"`
	TaxIDRef  string         `json:"tax_id_ref,omitempty"`
	KYCStatus KYCStatus      `json:"kyc_status"`
	Metadata  map[string]any `json:"metadata,omitempty"`
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
}
