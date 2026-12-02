package issuing_test

import (
	"context"
	"errors"
	"testing"

	"full_card/internal/cardholder"
	"full_card/internal/database"
	"full_card/internal/issuing"
	"full_card/internal/ledger"
	"full_card/internal/testutil"
)

type fixture struct {
	db       database.Service
	programs *issuing.SQLStore
	parties  *cardholder.SQLStore
	program  issuing.Program
	party    cardholder.Party
	account  ledger.Account
}

func newFixture(t *testing.T) fixture {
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

	ctx := context.Background()
	ledgerService := ledger.NewSQLService(db.DB())
	asset, err := ledgerService.CreateAsset(ctx, ledger.Asset{Code: "KES", Type: ledger.AssetTypeFiat, Scale: 2})
	if err != nil {
		t.Fatalf("create asset: %v", err)
	}
	account, err := ledgerService.CreateAccount(ctx, ledger.Account{
		Class:         ledger.AccountClassLiability,
		NormalBalance: ledger.NormalBalanceCredit,
		AssetCode:     asset.Code,
	})
	if err != nil {
		t.Fatalf("create ledger account: %v", err)
	}

	parties := cardholder.NewSQLStore(db.DB())
	party, err := parties.CreateParty(ctx, cardholder.CreatePartyInput{
		Type: cardholder.PartyTypeIndividual, LegalName: "Jane Example", Country: "KE", Resident: true,
	})
	if err != nil {
		t.Fatalf("create party: %v", err)
	}

	programs := issuing.NewSQLStore(db.DB())
	program, err := programs.CreateProgram(ctx, issuing.CreateProgramInput{
		Code: "consumer-debit", Name: "Consumer Debit", BIN: "424242", AssetCode: asset.Code,
	})
	if err != nil {
		t.Fatalf("create program: %v", err)
	}
	return fixture{db: db, programs: programs, parties: parties, program: program, party: party, account: account}
}

func validCardInput(f fixture) issuing.CreateCardInput {
	return issuing.CreateCardInput{
		ProgramID:       f.program.ID,
		PartyID:         f.party.ID,
		LedgerAccountID: f.account.ID,
		BIN:             "424242",
		Last4:           "1234",
		TokenRef:        "tok_test_1",
		Controls:        issuing.Controls{OnlineEnabled: true, ContactlessEnabled: true, ATMEnabled: true},
	}
}

func TestSQLStoreCreateAndGetCard(t *testing.T) {
	f := newFixture(t)
	card, err := f.programs.CreateCard(context.Background(), validCardInput(f))
	if err != nil {
		t.Fatalf("create card: %v", err)
	}
	if card.ID == "" || card.Status != issuing.CardStatusPending || card.LedgerAccountID != f.account.ID || !card.Controls.OnlineEnabled {
		t.Fatalf("unexpected card: %+v", card)
	}
	loaded, err := f.programs.GetCard(context.Background(), card.ID)
	if err != nil {
		t.Fatalf("get card: %v", err)
	}
	if loaded.ID != card.ID || loaded.TokenRef != card.TokenRef || loaded.LedgerAccountID != card.LedgerAccountID {
		t.Fatalf("unexpected round-trip: %+v", loaded)
	}
}

func TestSQLStoreCreateCardValidation(t *testing.T) {
	f := newFixture(t)
	input := validCardInput(f)
	input.Last4 = "12"
	if _, err := f.programs.CreateCard(context.Background(), input); !errors.Is(err, issuing.ErrInvalidCard) {
		t.Fatalf("expected ErrInvalidCard, got %v", err)
	}
	input = validCardInput(f)
	input.TokenRef = ""
	if _, err := f.programs.CreateCard(context.Background(), input); !errors.Is(err, issuing.ErrInvalidCard) {
		t.Fatalf("expected ErrInvalidCard, got %v", err)
	}
	input = validCardInput(f)
	input.PartyID = "019b32a1-4767-7000-8000-000000000099"
	if _, err := f.programs.CreateCard(context.Background(), input); !errors.Is(err, issuing.ErrInvalidCard) {
		t.Fatalf("expected ErrInvalidCard for missing party, got %v", err)
	}
}

func TestSQLStoreCreateCardRejectsDuplicateTokenRef(t *testing.T) {
	f := newFixture(t)
	if _, err := f.programs.CreateCard(context.Background(), validCardInput(f)); err != nil {
		t.Fatalf("create card: %v", err)
	}
	if _, err := f.programs.CreateCard(context.Background(), validCardInput(f)); !errors.Is(err, issuing.ErrConflict) {
		t.Fatalf("expected ErrConflict, got %v", err)
	}
}

func TestSQLStoreCardStatusMachine(t *testing.T) {
	f := newFixture(t)
	card, err := f.programs.CreateCard(context.Background(), validCardInput(f))
	if err != nil {
		t.Fatalf("create card: %v", err)
	}
	if _, err := f.programs.UpdateCardStatus(context.Background(), card.ID, issuing.CardStatusExpired); !errors.Is(err, issuing.ErrInvalidTransition) {
		t.Fatalf("expected ErrInvalidTransition from PENDING to EXPIRED, got %v", err)
	}
	steps := []issuing.CardStatus{issuing.CardStatusActive, issuing.CardStatusFrozen, issuing.CardStatusActive, issuing.CardStatusTerminated}
	for _, status := range steps {
		card, err = f.programs.UpdateCardStatus(context.Background(), card.ID, status)
		if err != nil {
			t.Fatalf("move to %s: %v", status, err)
		}
	}
	if card.Status != issuing.CardStatusTerminated {
		t.Fatalf("expected TERMINATED, got %+v", card)
	}
	if _, err := f.programs.UpdateCardStatus(context.Background(), card.ID, issuing.CardStatusActive); !errors.Is(err, issuing.ErrInvalidTransition) {
		t.Fatalf("expected terminated card to reject activation, got %v", err)
	}
}

func TestSQLStoreUpdateControls(t *testing.T) {
	f := newFixture(t)
	card, err := f.programs.CreateCard(context.Background(), validCardInput(f))
	if err != nil {
		t.Fatalf("create card: %v", err)
	}
	controls := issuing.Controls{BlockedMCCs: []string{"5999"}, AllowedCountries: []string{"KE", "UG"}, OnlineEnabled: false}
	updated, err := f.programs.UpdateControls(context.Background(), card.ID, controls)
	if err != nil {
		t.Fatalf("update controls: %v", err)
	}
	if len(updated.Controls.BlockedMCCs) != 1 || updated.Controls.BlockedMCCs[0] != "5999" || len(updated.Controls.AllowedCountries) != 2 || updated.Controls.OnlineEnabled {
		t.Fatalf("unexpected controls round-trip: %+v", updated.Controls)
	}

	invalid := issuing.Controls{BlockedMCCs: []string{"abc"}}
	if _, err := f.programs.UpdateControls(context.Background(), card.ID, invalid); !errors.Is(err, issuing.ErrInvalidControls) {
		t.Fatalf("expected ErrInvalidControls, got %v", err)
	}
}

func TestSQLStoreProgramValidation(t *testing.T) {
	f := newFixture(t)
	if _, err := f.programs.CreateProgram(context.Background(), issuing.CreateProgramInput{Code: "x", Name: "x", BIN: "12", AssetCode: "KES"}); !errors.Is(err, issuing.ErrInvalidProgram) {
		t.Fatalf("expected ErrInvalidProgram, got %v", err)
	}
	loaded, err := f.programs.GetProgram(context.Background(), f.program.ID)
	if err != nil || loaded.Code != "consumer-debit" || loaded.Status != "ACTIVE" {
		t.Fatalf("unexpected program round-trip: %+v %v", loaded, err)
	}
}
