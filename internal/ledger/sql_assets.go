package ledger

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/uptrace/bun"
)

const assetColumns = "code, type, scale, COALESCE(chain, ''), COALESCE(network, ''), COALESCE(token_address, ''), created_at"

func (s *SQLService) CreateAsset(ctx context.Context, asset Asset) (Asset, error) {
	if err := ValidateAsset(asset); err != nil {
		return Asset{}, err
	}

	var created Asset
	var createdType string
	err := s.db.QueryRowContext(ctx, `
		INSERT INTO assets (code, type, scale, chain, network, token_address)
		VALUES (?, ?::asset_type, ?, ?, ?, ?)
		ON CONFLICT (code) DO NOTHING
		RETURNING `+assetColumns,
		asset.Code,
		string(asset.Type),
		asset.Scale,
		nullableString(asset.Chain),
		nullableString(asset.Network),
		nullableString(asset.TokenAddress),
	).Scan(
		&created.Code,
		&createdType,
		&created.Scale,
		&created.Chain,
		&created.Network,
		&created.TokenAddress,
		&created.CreatedAt,
	)
	if err == nil {
		created.Type = AssetType(createdType)
		return created, nil
	}
	if err != sql.ErrNoRows {
		return Asset{}, fmt.Errorf("create asset %s: %w", asset.Code, err)
	}

	existing, err := s.GetAsset(ctx, asset.Code)
	if err != nil {
		return Asset{}, err
	}
	if existing.Type != asset.Type || existing.Scale != asset.Scale || existing.Chain != asset.Chain || existing.Network != asset.Network || existing.TokenAddress != asset.TokenAddress {
		return Asset{}, fmt.Errorf("%w: asset %s already exists with a different definition", ErrConflict, asset.Code)
	}
	return existing, nil
}

func (s *SQLService) GetAsset(ctx context.Context, code string) (Asset, error) {
	return getAsset(ctx, s.db, code)
}

func getAsset(ctx context.Context, conn bun.IConn, code string) (Asset, error) {
	if strings.TrimSpace(code) == "" {
		return Asset{}, fmt.Errorf("%w: asset code is required", ErrInvalidAsset)
	}

	var asset Asset
	var assetType string
	err := conn.QueryRowContext(ctx, `SELECT `+assetColumns+` FROM assets WHERE code = ?`, code).Scan(
		&asset.Code,
		&assetType,
		&asset.Scale,
		&asset.Chain,
		&asset.Network,
		&asset.TokenAddress,
		&asset.CreatedAt,
	)
	if err == sql.ErrNoRows {
		return Asset{}, fmt.Errorf("%w: asset %s", ErrNotFound, code)
	}
	if err != nil {
		return Asset{}, fmt.Errorf("get asset %s: %w", code, err)
	}
	asset.Type = AssetType(assetType)
	return asset, nil
}
