package acquiring

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/uptrace/bun"
)

type SQLStore struct {
	db *bun.DB
}

func NewSQLStore(db *bun.DB) *SQLStore {
	return &SQLStore{db: db}
}

func (s *SQLStore) CreateMerchant(ctx context.Context, input CreateMerchantInput) (Merchant, error) {
	if err := ValidateCreateMerchantInput(input); err != nil {
		return Merchant{}, err
	}
	metadataJSON, err := marshalMetadata(input.Metadata)
	if err != nil {
		return Merchant{}, err
	}
	row := s.db.QueryRowContext(ctx, `
		INSERT INTO merchants (party_id, code, mcc, country, settlement_account_id, reserve_account_id, reserve_rate, metadata)
		VALUES (?::uuid, ?, ?, ?, ?::uuid, ?::uuid, ?, ?::jsonb)
		RETURNING `+merchantColumns,
		input.PartyID, input.Code, input.MCC, input.Country, input.SettlementAccountID,
		nullableUUID(input.ReserveAccountID), input.ReserveRate, metadataJSON)
	merchant, err := scanMerchant(row)
	if err != nil && strings.Contains(err.Error(), "merchants_code_key") {
		return Merchant{}, fmt.Errorf("%w: merchant code %s is already registered", ErrMerchantConflict, input.Code)
	}
	if err != nil && strings.Contains(err.Error(), "violates foreign key constraint") {
		return Merchant{}, fmt.Errorf("%w: party or ledger account does not exist", ErrInvalidMerchant)
	}
	return merchant, err
}

func (s *SQLStore) GetMerchant(ctx context.Context, id string) (Merchant, error) {
	if _, err := uuid.Parse(id); err != nil {
		return Merchant{}, fmt.Errorf("%w: merchant id must be a UUID", ErrInvalidMerchant)
	}
	merchant, err := scanMerchant(s.db.QueryRowContext(ctx, `SELECT `+merchantColumns+` FROM merchants WHERE id = ?::uuid`, id))
	if err == sql.ErrNoRows {
		return Merchant{}, fmt.Errorf("%w: %s", ErrMerchantNotFound, id)
	}
	return merchant, err
}

func (s *SQLStore) UpdateMerchantStatus(ctx context.Context, id string, status MerchantStatus) (Merchant, error) {
	merchant, err := s.GetMerchant(ctx, id)
	if err != nil {
		return Merchant{}, err
	}
	if err := ValidateMerchantTransition(merchant.Status, status); err != nil {
		return Merchant{}, err
	}
	if merchant.Status == status {
		return merchant, nil
	}
	updated, err := scanMerchant(s.db.QueryRowContext(ctx, `
		UPDATE merchants SET status = ?, updated_at = NOW() WHERE id = ?::uuid
		RETURNING `+merchantColumns, string(status), id))
	if err != nil {
		return Merchant{}, fmt.Errorf("update merchant status: %w", err)
	}
	return updated, nil
}

func (s *SQLStore) CreateFeeSchedule(ctx context.Context, merchantID string, input CreateFeeScheduleInput) (FeeSchedule, error) {
	if _, err := s.GetMerchant(ctx, merchantID); err != nil {
		return FeeSchedule{}, err
	}
	if err := ValidateCreateFeeScheduleInput(input); err != nil {
		return FeeSchedule{}, err
	}
	row := s.db.QueryRowContext(ctx, `
		INSERT INTO merchant_fee_schedules (merchant_id, version, effective_from, mdr_rate, fixed_fee, interchange_rate, scheme_rate, gateway_fixed)
		VALUES (?::uuid, ?, ?, ?, ?, ?, ?, ?)
		RETURNING `+feeScheduleColumns,
		merchantID, input.Version, input.EffectiveFrom.UTC(), input.MDRRate, input.FixedFee, input.InterchangeRate, input.SchemeRate, input.GatewayFixed)
	schedule, err := scanFeeSchedule(row)
	if err != nil && strings.Contains(err.Error(), "merchant_fee_schedules_merchant_id_version_key") {
		return FeeSchedule{}, fmt.Errorf("%w: merchant %s already has fee schedule version %d", ErrMerchantConflict, merchantID, input.Version)
	}
	return schedule, err
}

func (s *SQLStore) ActiveFeeSchedule(ctx context.Context, merchantID string, at time.Time) (FeeSchedule, error) {
	schedule, err := scanFeeSchedule(s.db.QueryRowContext(ctx, `
		SELECT `+feeScheduleColumns+` FROM merchant_fee_schedules
		WHERE merchant_id = ?::uuid AND effective_from <= ?
		ORDER BY effective_from DESC, version DESC LIMIT 1`, merchantID, at.UTC()))
	if err == sql.ErrNoRows {
		return FeeSchedule{}, fmt.Errorf("%w: no active fee schedule for merchant %s", ErrMerchantNotFound, merchantID)
	}
	return schedule, err
}

const merchantColumns = `id::text, party_id::text, code, mcc, country, settlement_account_id::text, COALESCE(reserve_account_id::text, ''), reserve_rate, status, metadata, created_at, updated_at`
const feeScheduleColumns = `id::text, merchant_id::text, version, effective_from, mdr_rate, fixed_fee, interchange_rate, scheme_rate, gateway_fixed, created_at`

func scanMerchant(row interface{ Scan(...any) error }) (Merchant, error) {
	var merchant Merchant
	var status string
	var metadataBytes []byte
	if err := row.Scan(
		&merchant.ID, &merchant.PartyID, &merchant.Code, &merchant.MCC, &merchant.Country,
		&merchant.SettlementAccountID, &merchant.ReserveAccountID, &merchant.ReserveRate,
		&status, &metadataBytes, &merchant.CreatedAt, &merchant.UpdatedAt,
	); err != nil {
		return Merchant{}, err
	}
	merchant.Status = MerchantStatus(status)
	if len(metadataBytes) > 0 {
		if err := json.Unmarshal(metadataBytes, &merchant.Metadata); err != nil {
			return Merchant{}, fmt.Errorf("unmarshal merchant metadata: %w", err)
		}
	}
	return merchant, nil
}

func scanFeeSchedule(row interface{ Scan(...any) error }) (FeeSchedule, error) {
	var schedule FeeSchedule
	if err := row.Scan(
		&schedule.ID, &schedule.MerchantID, &schedule.Version, &schedule.EffectiveFrom,
		&schedule.MDRRate, &schedule.FixedFee, &schedule.InterchangeRate, &schedule.SchemeRate,
		&schedule.GatewayFixed, &schedule.CreatedAt,
	); err != nil {
		return FeeSchedule{}, err
	}
	return schedule, nil
}

func marshalMetadata(metadata map[string]any) (string, error) {
	if metadata == nil {
		return "{}", nil
	}
	encoded, err := json.Marshal(metadata)
	if err != nil {
		return "", fmt.Errorf("marshal metadata: %w", err)
	}
	return string(encoded), nil
}

func nullableUUID(value string) any {
	if value == "" {
		return nil
	}
	return value
}
