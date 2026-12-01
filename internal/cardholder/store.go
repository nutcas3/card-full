package cardholder

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/uptrace/bun"
)

var ErrNotFound = errors.New("party not found")

type CreatePartyInput struct {
	Type      PartyType      `json:"type"`
	LegalName string         `json:"legal_name"`
	Country   string         `json:"country"`
	Resident  bool           `json:"resident"`
	TaxIDRef  string         `json:"tax_id_ref,omitempty"`
	Metadata  map[string]any `json:"metadata,omitempty"`
}

type SQLStore struct {
	db *bun.DB
}

func NewSQLStore(db *bun.DB) *SQLStore {
	return &SQLStore{db: db}
}

func (s *SQLStore) CreateParty(ctx context.Context, input CreatePartyInput) (Party, error) {
	if err := ValidateCreateInput(input); err != nil {
		return Party{}, err
	}
	metadata := input.Metadata
	if metadata == nil {
		metadata = map[string]any{}
	}
	metadataJSON, err := json.Marshal(metadata)
	if err != nil {
		return Party{}, fmt.Errorf("marshal party metadata: %w", err)
	}
	row := s.db.QueryRowContext(ctx, `
		INSERT INTO parties (type, legal_name, country, resident, tax_id_ref, metadata)
		VALUES (?, ?, ?, ?, ?, ?::jsonb)
		RETURNING `+partyColumns,
		string(input.Type), input.LegalName, input.Country, input.Resident, nullableString(input.TaxIDRef), string(metadataJSON))
	return scanParty(row)
}

func (s *SQLStore) GetParty(ctx context.Context, id string) (Party, error) {
	if _, err := uuid.Parse(id); err != nil {
		return Party{}, fmt.Errorf("%w: party id must be a UUID", ErrInvalidParty)
	}
	party, err := scanParty(s.db.QueryRowContext(ctx, `SELECT `+partyColumns+` FROM parties WHERE id = ?::uuid`, id))
	if err == sql.ErrNoRows {
		return Party{}, fmt.Errorf("%w: %s", ErrNotFound, id)
	}
	return party, err
}

func (s *SQLStore) UpdateKYCStatus(ctx context.Context, id string, status KYCStatus) (Party, error) {
	if err := ValidateStatus(status); err != nil {
		return Party{}, err
	}
	return s.updateKYC(ctx, s.db, id, status)
}

func (s *SQLStore) updateKYC(ctx context.Context, conn bun.IConn, id string, status KYCStatus) (Party, error) {
	party, err := s.GetParty(ctx, id)
	if err != nil {
		return Party{}, err
	}
	if err := ValidateKYCTransition(party.KYCStatus, status); err != nil {
		return Party{}, err
	}
	if party.KYCStatus == status {
		return party, nil
	}
	updated, err := scanParty(conn.QueryRowContext(ctx, `
		UPDATE parties SET kyc_status = ?, updated_at = NOW() WHERE id = ?::uuid
		RETURNING `+partyColumns, string(status), id))
	if err != nil {
		return Party{}, fmt.Errorf("update party kyc status: %w", err)
	}
	return updated, nil
}

const partyColumns = `id::text, type, legal_name, country, resident, COALESCE(tax_id_ref, ''), kyc_status, metadata, created_at, updated_at`

func scanParty(row interface{ Scan(...any) error }) (Party, error) {
	var party Party
	var partyType, kycStatus string
	var metadataBytes []byte
	if err := row.Scan(
		&party.ID, &partyType, &party.LegalName, &party.Country, &party.Resident,
		&party.TaxIDRef, &kycStatus, &metadataBytes, &party.CreatedAt, &party.UpdatedAt,
	); err != nil {
		return Party{}, err
	}
	party.Type = PartyType(partyType)
	party.KYCStatus = KYCStatus(kycStatus)
	if len(metadataBytes) > 0 {
		if err := json.Unmarshal(metadataBytes, &party.Metadata); err != nil {
			return Party{}, fmt.Errorf("unmarshal party metadata: %w", err)
		}
	}
	return party, nil
}

func nullableString(value string) any {
	if value == "" {
		return nil
	}
	return value
}
