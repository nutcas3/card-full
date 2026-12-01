package ledger_test

import (
	"context"
	"errors"
	"testing"

	"full_card/internal/database"
	"full_card/internal/ledger"
	"full_card/internal/testutil"
)

func newTestSQLService(t *testing.T) *ledger.SQLService {
	t.Helper()
	service, _ := newTestLedger(t)
	return service
}

func newTestLedger(t *testing.T) (*ledger.SQLService, database.Service) {
	t.Helper()

	db := database.NewWithDSN(testutil.StartPostgres(t))
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("close database: %v", err)
		}
	})
	if err := database.RunMigrations(context.Background(), db, "../../migrations"); err != nil {
		t.Fatalf("run migrations: %v", err)
	}
	return ledger.NewSQLService(db.DB()), db
}

func TestSQLServiceCreateAndGetAsset(t *testing.T) {
	service := newTestSQLService(t)
	asset := ledger.Asset{Code: "KES", Type: ledger.AssetTypeFiat, Scale: 2}

	created, err := service.CreateAsset(context.Background(), asset)
	if err != nil {
		t.Fatalf("create asset: %v", err)
	}
	if created.Code != asset.Code || created.Scale != asset.Scale || created.CreatedAt.IsZero() {
		t.Fatalf("unexpected created asset: %+v", created)
	}

	loaded, err := service.GetAsset(context.Background(), asset.Code)
	if err != nil {
		t.Fatalf("get asset: %v", err)
	}
	if loaded.Type != ledger.AssetTypeFiat || loaded.Scale != 2 {
		t.Fatalf("unexpected loaded asset: %+v", loaded)
	}
}

func TestSQLServiceCreateAssetReturnsExistingIdenticalAsset(t *testing.T) {
	service := newTestSQLService(t)
	asset := ledger.Asset{Code: "USDC", Type: ledger.AssetTypeCrypto, Scale: 6, Chain: "ethereum", Network: "mainnet"}

	if _, err := service.CreateAsset(context.Background(), asset); err != nil {
		t.Fatalf("create asset: %v", err)
	}
	existing, err := service.CreateAsset(context.Background(), asset)
	if err != nil {
		t.Fatalf("recreate identical asset: %v", err)
	}
	if existing.Chain != "ethereum" || existing.Network != "mainnet" {
		t.Fatalf("unexpected crypto metadata: %+v", existing)
	}
}

func TestSQLServiceCreateAssetRejectsConflictingDefinition(t *testing.T) {
	service := newTestSQLService(t)
	asset := ledger.Asset{Code: "KES", Type: ledger.AssetTypeFiat, Scale: 2}
	if _, err := service.CreateAsset(context.Background(), asset); err != nil {
		t.Fatalf("create asset: %v", err)
	}

	asset.Scale = 3
	if _, err := service.CreateAsset(context.Background(), asset); !errors.Is(err, ledger.ErrConflict) {
		t.Fatalf("expected ErrConflict, got %v", err)
	}
}
