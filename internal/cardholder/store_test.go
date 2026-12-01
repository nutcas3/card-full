package cardholder_test

import (
	"context"
	"errors"
	"testing"

	"full_card/internal/cardholder"
	"full_card/internal/database"
	"full_card/internal/testutil"
)

func newTestStore(t *testing.T) *cardholder.SQLStore {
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
	return cardholder.NewSQLStore(db.DB())
}

func validInput() cardholder.CreatePartyInput {
	return cardholder.CreatePartyInput{
		Type:      cardholder.PartyTypeIndividual,
		LegalName: "Jane Example",
		Country:   "KE",
		Resident:  true,
	}
}

func TestSQLStoreCreateAndGetParty(t *testing.T) {
	store := newTestStore(t)
	party, err := store.CreateParty(context.Background(), validInput())
	if err != nil {
		t.Fatalf("create party: %v", err)
	}
	if party.ID == "" || party.KYCStatus != cardholder.KYCStatusPending || party.LegalName != "Jane Example" {
		t.Fatalf("unexpected party: %+v", party)
	}

	loaded, err := store.GetParty(context.Background(), party.ID)
	if err != nil {
		t.Fatalf("get party: %v", err)
	}
	if loaded.ID != party.ID || loaded.Type != party.Type || loaded.KYCStatus != party.KYCStatus || loaded.LegalName != party.LegalName || !loaded.CreatedAt.Equal(party.CreatedAt) {
		t.Fatalf("expected round-trip equality, got %+v vs %+v", loaded, party)
	}
}

func TestSQLStoreCreatePartyValidation(t *testing.T) {
	store := newTestStore(t)
	input := validInput()
	input.Country = "kenya"
	if _, err := store.CreateParty(context.Background(), input); !errors.Is(err, cardholder.ErrInvalidParty) {
		t.Fatalf("expected ErrInvalidParty, got %v", err)
	}
	input = validInput()
	input.LegalName = " "
	if _, err := store.CreateParty(context.Background(), input); !errors.Is(err, cardholder.ErrInvalidParty) {
		t.Fatalf("expected ErrInvalidParty, got %v", err)
	}
}

func TestSQLStoreGetMissingParty(t *testing.T) {
	store := newTestStore(t)
	if _, err := store.GetParty(context.Background(), "019b32a1-4767-7000-8000-000000000099"); !errors.Is(err, cardholder.ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
}

func TestSQLStoreKYCStateMachine(t *testing.T) {
	store := newTestStore(t)
	party, err := store.CreateParty(context.Background(), validInput())
	if err != nil {
		t.Fatalf("create party: %v", err)
	}

	if _, err := store.UpdateKYCStatus(context.Background(), party.ID, cardholder.KYCStatusApproved); err != nil {
		t.Fatalf("approve party: %v", err)
	}
	if _, err := store.UpdateKYCStatus(context.Background(), party.ID, cardholder.KYCStatusPending); !errors.Is(err, cardholder.ErrInvalidTransition) {
		t.Fatalf("expected ErrInvalidTransition moving back to pending, got %v", err)
	}
	if _, err := store.UpdateKYCStatus(context.Background(), party.ID, cardholder.KYCStatusReview); err != nil {
		t.Fatalf("move to review: %v", err)
	}
	if _, err := store.UpdateKYCStatus(context.Background(), party.ID, cardholder.KYCStatusRejected); err != nil {
		t.Fatalf("reject after review: %v", err)
	}
	final, err := store.GetParty(context.Background(), party.ID)
	if err != nil {
		t.Fatalf("get party: %v", err)
	}
	if final.KYCStatus != cardholder.KYCStatusRejected {
		t.Fatalf("expected REJECTED, got %+v", final)
	}
}

func TestSQLStoreKYCUpdateSameStatusIsIdempotent(t *testing.T) {
	store := newTestStore(t)
	party, err := store.CreateParty(context.Background(), validInput())
	if err != nil {
		t.Fatalf("create party: %v", err)
	}
	updated, err := store.UpdateKYCStatus(context.Background(), party.ID, cardholder.KYCStatusPending)
	if err != nil {
		t.Fatalf("no-op kyc update: %v", err)
	}
	if updated.KYCStatus != cardholder.KYCStatusPending {
		t.Fatalf("unexpected status: %+v", updated)
	}
}
