package fx_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"full_card/internal/database"
	"full_card/internal/fx"
	"full_card/internal/ledger"
	"full_card/internal/testutil"
)

func dec(value string) decimal.Decimal {
	parsed, err := decimal.NewFromString(value)
	if err != nil {
		panic(err)
	}
	return parsed
}

type fxFixture struct {
	service  *fx.Service
	ledger   *ledger.SQLService
	usdCash  ledger.Account
	kesCash  ledger.Account
	usdHouse ledger.Account
	kesHouse ledger.Account
	gain     ledger.Account
	loss     ledger.Account
}

func newFxFixture(t *testing.T) fxFixture {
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
	for _, asset := range []ledger.Asset{
		{Code: "USD", Type: ledger.AssetTypeFiat, Scale: 2},
		{Code: "KES", Type: ledger.AssetTypeFiat, Scale: 2},
	} {
		if _, err := ledgerService.CreateAsset(ctx, asset); err != nil {
			t.Fatalf("create asset: %v", err)
		}
	}
	create := func(class ledger.AccountClass, normal ledger.NormalBalance, assetCode string) ledger.Account {
		account, err := ledgerService.CreateAccount(ctx, ledger.Account{Class: class, NormalBalance: normal, AssetCode: assetCode})
		if err != nil {
			t.Fatalf("create account: %v", err)
		}
		return account
	}
	usdCash := create(ledger.AccountClassAsset, ledger.NormalBalanceDebit, "USD")
	kesCash := create(ledger.AccountClassAsset, ledger.NormalBalanceDebit, "KES")
	usdHouse := create(ledger.AccountClassAsset, ledger.NormalBalanceDebit, "USD")
	kesHouse := create(ledger.AccountClassAsset, ledger.NormalBalanceDebit, "KES")
	gain := create(ledger.AccountClassRevenue, ledger.NormalBalanceCredit, "KES")
	loss := create(ledger.AccountClassExpense, ledger.NormalBalanceDebit, "KES")
	capital := create(ledger.AccountClassEquity, ledger.NormalBalanceCredit, "USD")
	// fund the usd cash position
	if _, err := ledgerService.PostJournal(ctx, ledger.JournalEntry{
		IdempotencyKey: "fund-usd", Type: "FUNDING", Status: ledger.JournalStatusPosted, OccurredAt: time.Now().UTC(),
	}, []ledger.Posting{
		{AccountID: usdCash.ID, AssetCode: "USD", Direction: ledger.PostingDirectionDebit, Amount: dec("10000.00"), Sequence: 1},
		{AccountID: capital.ID, AssetCode: "USD", Direction: ledger.PostingDirectionCredit, Amount: dec("10000.00"), Sequence: 2},
	}); err != nil {
		t.Fatalf("fund: %v", err)
	}
	service := fx.NewService(db.DB(), ledgerService, fx.Accounts{
		CounterpartyAccounts:  map[string]string{"USD": usdHouse.ID, "KES": kesHouse.ID},
		VarianceGainAccountID: gain.ID,
		VarianceLossAccountID: loss.ID,
	})
	return fxFixture{service: service, ledger: ledgerService, usdCash: usdCash, kesCash: kesCash, usdHouse: usdHouse, kesHouse: kesHouse, gain: gain, loss: loss}
}

func quoteRequest(key, mid, spread string) fx.CreateQuoteRequest {
	return fx.CreateQuoteRequest{
		IdempotencyKey: key, BaseAsset: "USD", QuoteAsset: "KES",
		MidRate: dec(mid), SpreadRate: dec(spread), Source: "treasury-feed",
		QuotedAt: time.Now().UTC(), TTL: time.Hour,
	}
}

func convertRequest(key string, quote fx.Quote, kind fx.ConversionKind, refID, amount string) fx.ConvertRequest {
	return fx.ConvertRequest{
		IdempotencyKey: key, QuoteID: quote.ID, Kind: kind,
		ReferenceType: "acquiring_transaction", ReferenceID: refID,
		BaseAmount: dec(amount),
	}
}

func convertFor(t *testing.T, f fxFixture, request fx.ConvertRequest) fx.Conversion {
	t.Helper()
	request.BaseSourceAccountID = f.usdCash.ID
	request.QuoteDestAccountID = f.kesCash.ID
	conversion, err := f.service.Convert(context.Background(), request)
	if err != nil {
		t.Fatalf("convert: %v", err)
	}
	return conversion
}

func balanceOf(t *testing.T, f fxFixture, accountID string) decimal.Decimal {
	t.Helper()
	balance, err := f.ledger.Balance(context.Background(), accountID)
	if err != nil {
		t.Fatalf("balance: %v", err)
	}
	return balance
}

func TestQuoteAppliesSpreadToEffectiveRate(t *testing.T) {
	f := newFxFixture(t)
	quote, err := f.service.CreateQuote(context.Background(), quoteRequest("q-1", "130.00", "0.005"))
	if err != nil {
		t.Fatalf("create quote: %v", err)
	}
	if !quote.EffectiveRate.Equal(dec("129.35")) {
		t.Fatalf("effective rate = %s, want 129.35 (130 less 0.5%% spread)", quote.EffectiveRate)
	}
}

func TestConversionMovesBothAssetLegs(t *testing.T) {
	f := newFxFixture(t)
	quote, err := f.service.CreateQuote(context.Background(), quoteRequest("q-1", "130.00", "0"))
	if err != nil {
		t.Fatalf("create quote: %v", err)
	}
	conversion := convertFor(t, f, convertRequest("conv-1", quote, fx.KindEstimate, "txn-1", "100.00"))
	if !conversion.QuoteAmount.Equal(dec("13000.00")) {
		t.Fatalf("quote amount = %s, want 13000", conversion.QuoteAmount)
	}
	if !balanceOf(t, f, f.usdCash.ID).Equal(dec("9900.00")) {
		t.Fatalf("usd cash = %s, want 9900", balanceOf(t, f, f.usdCash.ID))
	}
	if !balanceOf(t, f, f.kesCash.ID).Equal(dec("13000.00")) {
		t.Fatalf("kes cash = %s, want 13000", balanceOf(t, f, f.kesCash.ID))
	}
	if !balanceOf(t, f, f.usdHouse.ID).Equal(dec("100.00")) {
		t.Fatalf("usd house = %s, want 100", balanceOf(t, f, f.usdHouse.ID))
	}
}

func TestActualConversionPostsRealizedGainVariance(t *testing.T) {
	f := newFxFixture(t)
	estimate, err := f.service.CreateQuote(context.Background(), quoteRequest("q-est", "130.00", "0"))
	if err != nil {
		t.Fatalf("estimate quote: %v", err)
	}
	convertFor(t, f, convertRequest("conv-est", estimate, fx.KindEstimate, "txn-1", "100.00"))
	// rate improved by clearing time: 131 vs estimated 130 → 100 KES gain on 100 USD
	actual, err := f.service.CreateQuote(context.Background(), quoteRequest("q-act", "131.00", "0"))
	if err != nil {
		t.Fatalf("actual quote: %v", err)
	}
	conversion := convertFor(t, f, convertRequest("conv-act", actual, fx.KindActual, "txn-1", "100.00"))
	if conversion.VarianceJournalEntryID == "" {
		t.Fatal("expected variance journal to be posted")
	}
	if !balanceOf(t, f, f.gain.ID).Equal(dec("100.00")) {
		t.Fatalf("variance gain = %s, want 100", balanceOf(t, f, f.gain.ID))
	}
}

func TestActualConversionPostsRealizedLossVariance(t *testing.T) {
	f := newFxFixture(t)
	estimate, err := f.service.CreateQuote(context.Background(), quoteRequest("q-est", "130.00", "0"))
	if err != nil {
		t.Fatalf("estimate quote: %v", err)
	}
	convertFor(t, f, convertRequest("conv-est", estimate, fx.KindEstimate, "txn-1", "100.00"))
	actual, err := f.service.CreateQuote(context.Background(), quoteRequest("q-act", "129.00", "0"))
	if err != nil {
		t.Fatalf("actual quote: %v", err)
	}
	conversion := convertFor(t, f, convertRequest("conv-act", actual, fx.KindActual, "txn-1", "100.00"))
	if conversion.VarianceJournalEntryID == "" {
		t.Fatal("expected variance journal")
	}
	if !balanceOf(t, f, f.loss.ID).Equal(dec("100.00")) {
		t.Fatalf("variance loss = %s, want 100", balanceOf(t, f, f.loss.ID))
	}
	// the original estimate record is never overwritten
	if !balanceOf(t, f, f.kesCash.ID).Equal(dec("12900.00").Add(dec("13000.00")).Sub(dec("100.00"))) {
		t.Fatalf("kes cash reflects estimate + actual - loss = %s", balanceOf(t, f, f.kesCash.ID))
	}
}

func TestZeroVariancePostsNoJournal(t *testing.T) {
	f := newFxFixture(t)
	quote, err := f.service.CreateQuote(context.Background(), quoteRequest("q-1", "130.00", "0"))
	if err != nil {
		t.Fatalf("create quote: %v", err)
	}
	convertFor(t, f, convertRequest("conv-est", quote, fx.KindEstimate, "txn-1", "100.00"))
	conversion := convertFor(t, f, convertRequest("conv-act", quote, fx.KindActual, "txn-1", "100.00"))
	if conversion.VarianceJournalEntryID != "" {
		t.Fatal("zero variance must not post a journal")
	}
}

func TestExpiredQuoteIsRejected(t *testing.T) {
	f := newFxFixture(t)
	request := quoteRequest("q-1", "130.00", "0")
	request.QuotedAt = time.Now().UTC().Add(-2 * time.Hour)
	request.TTL = time.Hour
	quote, err := f.service.CreateQuote(context.Background(), request)
	if err != nil {
		t.Fatalf("create quote: %v", err)
	}
	conversion := convertRequest("conv-1", quote, fx.KindEstimate, "txn-1", "100.00")
	conversion.BaseSourceAccountID = f.usdCash.ID
	conversion.QuoteDestAccountID = f.kesCash.ID
	if _, err := f.service.Convert(context.Background(), conversion); !errors.Is(err, fx.ErrQuoteExpired) {
		t.Fatalf("err = %v, want quote expired", err)
	}
}

func TestQuoteIdempotencyAndConflict(t *testing.T) {
	f := newFxFixture(t)
	first, err := f.service.CreateQuote(context.Background(), quoteRequest("q-1", "130.00", "0"))
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	second, err := f.service.CreateQuote(context.Background(), quoteRequest("q-1", "130.00", "0"))
	if err != nil {
		t.Fatalf("replay: %v", err)
	}
	if second.ID != first.ID {
		t.Fatal("expected replay to return original quote")
	}
	if _, err := f.service.CreateQuote(context.Background(), quoteRequest("q-1", "131.00", "0")); !errors.Is(err, fx.ErrIdempotencyConflict) {
		t.Fatalf("err = %v, want conflict — same key different rate", err)
	}
}

func TestConversionReplayDoesNotMoveMoneyTwice(t *testing.T) {
	f := newFxFixture(t)
	quote, err := f.service.CreateQuote(context.Background(), quoteRequest("q-1", "130.00", "0"))
	if err != nil {
		t.Fatalf("create quote: %v", err)
	}
	request := convertRequest("conv-1", quote, fx.KindEstimate, "txn-1", "100.00")
	convertFor(t, f, request)
	replay := convertFor(t, f, request)
	if !balanceOf(t, f, f.usdCash.ID).Equal(dec("9900.00")) {
		t.Fatalf("usd cash = %s after replay, want 9900 — no double movement", balanceOf(t, f, f.usdCash.ID))
	}
	_ = replay
}
