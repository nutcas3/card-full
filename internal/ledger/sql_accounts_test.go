package ledger_test

import (
	"context"
	"errors"
	"testing"

	"full_card/internal/ledger"
)

func createTestAsset(t *testing.T, service *ledger.SQLService) {
	t.Helper()
	_, err := service.CreateAsset(context.Background(), ledger.Asset{Code: "KES", Type: ledger.AssetTypeFiat, Scale: 2})
	if err != nil {
		t.Fatalf("create test asset: %v", err)
	}
}

func TestSQLServiceCreateAndGetAccount(t *testing.T) {
	service := newTestSQLService(t)
	createTestAsset(t, service)

	account := ledger.Account{
		Class:         ledger.AccountClassAsset,
		NormalBalance: ledger.NormalBalanceDebit,
		OwnerType:     "cardholder",
		OwnerID:       "party-1",
		AssetCode:     "KES",
		Metadata:      map[string]any{"purpose": "operating"},
	}
	created, err := service.CreateAccount(context.Background(), account)
	if err != nil {
		t.Fatalf("create account: %v", err)
	}
	if created.ID == "" || created.Status != ledger.AccountStatusActive || created.CreatedAt.IsZero() {
		t.Fatalf("unexpected created account: %+v", created)
	}
	if created.Metadata["purpose"] != "operating" {
		t.Fatalf("expected metadata to round-trip, got %+v", created.Metadata)
	}

	loaded, err := service.GetAccount(context.Background(), created.ID)
	if err != nil {
		t.Fatalf("get account: %v", err)
	}
	if loaded.ID != created.ID || loaded.AssetCode != "KES" || loaded.OwnerID != "party-1" {
		t.Fatalf("unexpected loaded account: %+v", loaded)
	}
}

func TestSQLServiceGetMissingAccount(t *testing.T) {
	service := newTestSQLService(t)
	_, err := service.GetAccount(context.Background(), "019b32a1-4767-7000-8000-000000000001")
	if !errors.Is(err, ledger.ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
}

func TestSQLServiceRejectsAccountForMissingAsset(t *testing.T) {
	service := newTestSQLService(t)
	_, err := service.CreateAccount(context.Background(), ledger.Account{
		Class:         ledger.AccountClassAsset,
		NormalBalance: ledger.NormalBalanceDebit,
		AssetCode:     "KES",
	})
	if !errors.Is(err, ledger.ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
}
