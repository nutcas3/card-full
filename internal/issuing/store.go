package issuing

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/uptrace/bun"
)

var (
	ErrNotFound = errors.New("issuing resource not found")
	ErrConflict = errors.New("issuing resource conflict")
)

type CreateProgramInput struct {
	Code      string         `json:"code"`
	Name      string         `json:"name"`
	BIN       string         `json:"bin"`
	AssetCode string         `json:"asset_code"`
	Metadata  map[string]any `json:"metadata,omitempty"`
}

type Program struct {
	ID        string         `json:"id"`
	Code      string         `json:"code"`
	Name      string         `json:"name"`
	BIN       string         `json:"bin"`
	AssetCode string         `json:"asset_code"`
	Status    string         `json:"status"`
	Metadata  map[string]any `json:"metadata,omitempty"`
}

type CreateCardInput struct {
	ProgramID       string         `json:"program_id"`
	PartyID         string         `json:"party_id"`
	LedgerAccountID string         `json:"ledger_account_id"`
	BIN             string         `json:"bin"`
	Last4           string         `json:"last4"`
	TokenRef        string         `json:"token_ref"`
	Controls        Controls       `json:"controls"`
	ExpiryMonth     *int           `json:"expiry_month,omitempty"`
	ExpiryYear      *int           `json:"expiry_year,omitempty"`
	Metadata        map[string]any `json:"metadata,omitempty"`
}

type SQLStore struct {
	db *bun.DB
}

func NewSQLStore(db *bun.DB) *SQLStore {
	return &SQLStore{db: db}
}

func (s *SQLStore) CreateProgram(ctx context.Context, input CreateProgramInput) (Program, error) {
	if err := ValidateCreateProgramInput(input); err != nil {
		return Program{}, err
	}
	metadataJSON, err := marshalJSON(input.Metadata)
	if err != nil {
		return Program{}, err
	}
	row := s.db.QueryRowContext(ctx, `
		INSERT INTO card_programs (code, name, bin, asset_code, metadata)
		VALUES (?, ?, ?, ?, ?::jsonb)
		RETURNING id::text, code, name, bin, asset_code, status, metadata`,
		input.Code, input.Name, input.BIN, strings.ToUpper(input.AssetCode), metadataJSON)
	return scanProgram(row)
}

func (s *SQLStore) GetProgram(ctx context.Context, id string) (Program, error) {
	if _, err := uuid.Parse(id); err != nil {
		return Program{}, fmt.Errorf("%w: program id must be a UUID", ErrInvalidProgram)
	}
	program, err := scanProgram(s.db.QueryRowContext(ctx, `SELECT id::text, code, name, bin, asset_code, status, metadata FROM card_programs WHERE id = ?::uuid`, id))
	if err == sql.ErrNoRows {
		return Program{}, fmt.Errorf("%w: card program %s", ErrNotFound, id)
	}
	return program, err
}

func (s *SQLStore) CreateCard(ctx context.Context, input CreateCardInput) (Card, error) {
	if err := ValidateCreateCardInput(input); err != nil {
		return Card{}, err
	}
	controlsJSON, err := marshalJSON(input.Controls)
	if err != nil {
		return Card{}, err
	}
	metadataJSON, err := marshalJSON(input.Metadata)
	if err != nil {
		return Card{}, err
	}
	row := s.db.QueryRowContext(ctx, `
		INSERT INTO cards (program_id, party_id, ledger_account_id, bin, last4, token_ref, controls, expiry_month, expiry_year, metadata)
		VALUES (?::uuid, ?::uuid, ?::uuid, ?, ?, ?, ?::jsonb, ?, ?, ?::jsonb)
		RETURNING `+cardColumns,
		input.ProgramID, input.PartyID, input.LedgerAccountID, input.BIN, input.Last4, input.TokenRef,
		controlsJSON, nullableInt(input.ExpiryMonth), nullableInt(input.ExpiryYear), metadataJSON)
	card, err := scanCard(row)
	if err != nil && strings.Contains(err.Error(), "cards_token_ref_key") {
		return Card{}, fmt.Errorf("%w: token reference %s is already registered", ErrConflict, input.TokenRef)
	}
	if err != nil && strings.Contains(err.Error(), "violates foreign key constraint") {
		return Card{}, fmt.Errorf("%w: program, party, or ledger account does not exist", ErrInvalidCard)
	}
	return card, err
}

func (s *SQLStore) GetCard(ctx context.Context, id string) (Card, error) {
	if _, err := uuid.Parse(id); err != nil {
		return Card{}, fmt.Errorf("%w: card id must be a UUID", ErrInvalidCard)
	}
	card, err := scanCard(s.db.QueryRowContext(ctx, `SELECT `+cardColumns+` FROM cards WHERE id = ?::uuid`, id))
	if err == sql.ErrNoRows {
		return Card{}, fmt.Errorf("%w: card %s", ErrNotFound, id)
	}
	return card, err
}

func (s *SQLStore) GetCardByTokenRef(ctx context.Context, tokenRef string) (Card, error) {
	return scanCard(s.db.QueryRowContext(ctx, `SELECT `+cardColumns+` FROM cards WHERE token_ref = ?`, tokenRef))
}

func (s *SQLStore) UpdateCardStatus(ctx context.Context, id string, status CardStatus) (Card, error) {
	card, err := s.GetCard(ctx, id)
	if err != nil {
		return Card{}, err
	}
	if err := ValidateCardTransition(card.Status, status); err != nil {
		return Card{}, err
	}
	if card.Status == status {
		return card, nil
	}
	updated, err := scanCard(s.db.QueryRowContext(ctx, `
		UPDATE cards SET status = ?, updated_at = NOW() WHERE id = ?::uuid
		RETURNING `+cardColumns, string(status), id))
	if err != nil {
		return Card{}, fmt.Errorf("update card status: %w", err)
	}
	return updated, nil
}

func (s *SQLStore) UpdateControls(ctx context.Context, id string, controls Controls) (Card, error) {
	if err := ValidateControls(controls); err != nil {
		return Card{}, err
	}
	if _, err := s.GetCard(ctx, id); err != nil {
		return Card{}, err
	}
	controlsJSON, err := marshalJSON(controls)
	if err != nil {
		return Card{}, err
	}
	updated, err := scanCard(s.db.QueryRowContext(ctx, `
		UPDATE cards SET controls = ?::jsonb, updated_at = NOW() WHERE id = ?::uuid
		RETURNING `+cardColumns, controlsJSON, id))
	if err != nil {
		return Card{}, fmt.Errorf("update card controls: %w", err)
	}
	return updated, nil
}

const cardColumns = `id::text, program_id::text, party_id::text, ledger_account_id::text, bin, last4, token_ref, status, controls, created_at, updated_at`

func scanProgram(row interface{ Scan(...any) error }) (Program, error) {
	var program Program
	var metadataBytes []byte
	if err := row.Scan(&program.ID, &program.Code, &program.Name, &program.BIN, &program.AssetCode, &program.Status, &metadataBytes); err != nil {
		return Program{}, err
	}
	if len(metadataBytes) > 0 {
		if err := json.Unmarshal(metadataBytes, &program.Metadata); err != nil {
			return Program{}, fmt.Errorf("unmarshal program metadata: %w", err)
		}
	}
	return program, nil
}

func scanCard(row interface{ Scan(...any) error }) (Card, error) {
	var card Card
	var status string
	var controlsBytes []byte
	if err := row.Scan(
		&card.ID, &card.ProgramID, &card.PartyID, &card.LedgerAccountID, &card.BIN, &card.Last4, &card.TokenRef,
		&status, &controlsBytes, &card.CreatedAt, &card.UpdatedAt,
	); err != nil {
		return Card{}, err
	}
	card.Status = CardStatus(status)
	if len(controlsBytes) > 0 {
		if err := json.Unmarshal(controlsBytes, &card.Controls); err != nil {
			return Card{}, fmt.Errorf("unmarshal card controls: %w", err)
		}
	}
	return card, nil
}

func marshalJSON(value any) (string, error) {
	if value == nil {
		return "{}", nil
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return "", fmt.Errorf("marshal json: %w", err)
	}
	return string(encoded), nil
}

func nullableInt(value *int) any {
	if value == nil {
		return nil
	}
	return *value
}
