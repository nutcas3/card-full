package fx

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	"github.com/shopspring/decimal"
	"github.com/uptrace/bun"

	"full_card/internal/ledger"
)

// Accounts configures the ledger accounts conversion journals post against.
// Counterparty accounts are per-asset house conversion positions; variance
// accounts capture realized gain/loss in the quote asset — the platform
// settlement currency. Converting into a different quote asset requires
// variance accounts denominated in that asset.
type Accounts struct {
	CounterpartyAccounts  map[string]string
	VarianceGainAccountID string
	VarianceLossAccountID string
}

type Service struct {
	db       *bun.DB
	ledger   ledger.Service
	accounts Accounts
}

func NewService(db *bun.DB, ledgerService ledger.Service, accounts Accounts) *Service {
	return &Service{db: db, ledger: ledgerService, accounts: accounts}
}

type CreateQuoteRequest struct {
	IdempotencyKey string          `json:"idempotency_key"`
	BaseAsset      string          `json:"base_asset"`
	QuoteAsset     string          `json:"quote_asset"`
	MidRate        decimal.Decimal `json:"mid_rate"`
	SpreadRate     decimal.Decimal `json:"spread_rate"`
	Source         string          `json:"source"`
	QuotedAt       time.Time       `json:"quoted_at"`
	TTL            time.Duration   `json:"ttl_seconds"`
}

func hashQuoteRequest(request CreateQuoteRequest) string {
	sum := sha256.Sum256([]byte(strings.Join([]string{
		"fx-quote", request.IdempotencyKey, request.BaseAsset, request.QuoteAsset,
		request.MidRate.String(), request.SpreadRate.String(), request.Source,
	}, "|")))
	return hex.EncodeToString(sum[:])
}

// CreateQuote records a versioned rate quote. The effective rate applies the
// spread against the base seller: effective = mid × (1 − spread).
func (s *Service) CreateQuote(ctx context.Context, request CreateQuoteRequest) (Quote, error) {
	if request.IdempotencyKey == "" || request.BaseAsset == "" || request.QuoteAsset == "" || !request.MidRate.IsPositive() || request.Source == "" {
		return Quote{}, fmt.Errorf("%w: key, assets, positive mid rate and source are required", ErrInvalidQuote)
	}
	if request.BaseAsset == request.QuoteAsset {
		return Quote{}, fmt.Errorf("%w: base and quote asset must differ", ErrInvalidQuote)
	}
	if request.SpreadRate.IsNegative() || request.SpreadRate.GreaterThanOrEqual(decimal.NewFromInt(1)) {
		return Quote{}, fmt.Errorf("%w: spread must be in [0, 1)", ErrInvalidQuote)
	}
	if request.TTL <= 0 {
		return Quote{}, fmt.Errorf("%w: ttl must be positive", ErrInvalidQuote)
	}
	requestHash := hashQuoteRequest(request)
	if existing, err := s.quoteByKey(ctx, request.IdempotencyKey); err == nil {
		if existing.RequestHash != requestHash {
			return Quote{}, fmt.Errorf("%w: quote key %s reused with different rate content", ErrIdempotencyConflict, request.IdempotencyKey)
		}
		return existing, nil
	}
	quotedAt := request.QuotedAt
	if quotedAt.IsZero() {
		quotedAt = time.Now().UTC()
	}
	effective := request.MidRate.Mul(decimal.NewFromInt(1).Sub(request.SpreadRate))
	var quote Quote
	err := s.db.QueryRowContext(ctx, `
		INSERT INTO fx_quotes (idempotency_key, base_asset, quote_asset, mid_rate, spread_rate, effective_rate, source, quoted_at, expires_at, request_hash)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		RETURNING id::text, created_at`,
		request.IdempotencyKey, request.BaseAsset, request.QuoteAsset, request.MidRate, request.SpreadRate,
		effective, request.Source, quotedAt.UTC(), quotedAt.UTC().Add(request.TTL), requestHash).Scan(&quote.ID, &quote.CreatedAt)
	if err != nil {
		if strings.Contains(err.Error(), "duplicate key") {
			if existing, lookupErr := s.quoteByKey(ctx, request.IdempotencyKey); lookupErr == nil && existing.RequestHash == requestHash {
				return existing, nil
			}
			return Quote{}, fmt.Errorf("%w: quote key %s reused", ErrIdempotencyConflict, request.IdempotencyKey)
		}
		return Quote{}, fmt.Errorf("create quote: %w", err)
	}
	return s.quoteByKey(ctx, request.IdempotencyKey)
}

type ConvertRequest struct {
	IdempotencyKey      string          `json:"idempotency_key"`
	QuoteID             string          `json:"quote_id"`
	Kind                ConversionKind  `json:"kind"`
	ReferenceType       string          `json:"reference_type"`
	ReferenceID         string          `json:"reference_id"`
	BaseAmount          decimal.Decimal `json:"base_amount"`
	BaseSourceAccountID string          `json:"base_source_account_id"`
	QuoteDestAccountID  string          `json:"quote_destination_account_id"`
	OccurredAt          time.Time       `json:"occurred_at"`
}

// Convert applies a quote and posts the conversion journal: the base asset
// leaves the source account to the house conversion position, and the quote
// asset arrives at the destination from the house position — each asset leg
// balanced independently. When the conversion is the ACTUAL leg of a
// reference that already has an ESTIMATE, the realized variance posts as its
// own journal: the estimate is never overwritten.
func (s *Service) Convert(ctx context.Context, request ConvertRequest) (Conversion, error) {
	if request.IdempotencyKey == "" || request.QuoteID == "" || request.ReferenceType == "" || request.ReferenceID == "" || !request.BaseAmount.IsPositive() {
		return Conversion{}, fmt.Errorf("%w: key, quote, reference and positive base amount are required", ErrInvalidConversion)
	}
	if request.Kind != KindEstimate && request.Kind != KindActual {
		return Conversion{}, fmt.Errorf("%w: kind must be ESTIMATE or ACTUAL", ErrInvalidConversion)
	}
	if request.BaseSourceAccountID == "" || request.QuoteDestAccountID == "" {
		return Conversion{}, fmt.Errorf("%w: base source and quote destination accounts are required", ErrInvalidConversion)
	}
	if existing, err := s.conversionByKey(ctx, request.IdempotencyKey); err == nil {
		return existing, nil
	}
	quote, err := s.quoteByID(ctx, request.QuoteID)
	if err != nil {
		return Conversion{}, err
	}
	at := request.OccurredAt
	if at.IsZero() {
		at = time.Now().UTC()
	}
	if at.After(quote.ExpiresAt) {
		return Conversion{}, fmt.Errorf("%w: quote %s expired at %s", ErrQuoteExpired, quote.ID, quote.ExpiresAt.Format(time.RFC3339))
	}
	baseAsset, err := s.ledger.GetAsset(ctx, quote.BaseAsset)
	if err != nil {
		return Conversion{}, err
	}
	quoteAsset, err := s.ledger.GetAsset(ctx, quote.QuoteAsset)
	if err != nil {
		return Conversion{}, err
	}
	baseAmount := request.BaseAmount.Round(baseAsset.Scale)
	quoteAmount := baseAmount.Mul(quote.EffectiveRate).Round(quoteAsset.Scale)
	if !quoteAmount.IsPositive() {
		return Conversion{}, fmt.Errorf("%w: conversion rounds to zero quote amount", ErrInvalidConversion)
	}
	baseCounterparty, ok := s.accounts.CounterpartyAccounts[quote.BaseAsset]
	if !ok {
		return Conversion{}, fmt.Errorf("%w: no counterparty account for %s", ErrInvalidConversion, quote.BaseAsset)
	}
	quoteCounterparty, ok := s.accounts.CounterpartyAccounts[quote.QuoteAsset]
	if !ok {
		return Conversion{}, fmt.Errorf("%w: no counterparty account for %s", ErrInvalidConversion, quote.QuoteAsset)
	}
	journal, err := s.ledger.PostJournal(ctx, ledger.JournalEntry{
		IdempotencyKey: "fx-convert:" + request.IdempotencyKey,
		Type:           "FX_CONVERSION",
		ReferenceType:  request.ReferenceType,
		ReferenceID:    request.ReferenceID,
		Status:         ledger.JournalStatusPosted,
		OccurredAt:     at.UTC(),
		Metadata:       map[string]any{"quote_id": quote.ID, "kind": string(request.Kind), "effective_rate": quote.EffectiveRate.String()},
	}, []ledger.Posting{
		{AccountID: baseCounterparty, AssetCode: quote.BaseAsset, Direction: ledger.PostingDirectionDebit, Amount: baseAmount, Sequence: 1},
		{AccountID: request.BaseSourceAccountID, AssetCode: quote.BaseAsset, Direction: ledger.PostingDirectionCredit, Amount: baseAmount, Sequence: 2},
		{AccountID: request.QuoteDestAccountID, AssetCode: quote.QuoteAsset, Direction: ledger.PostingDirectionDebit, Amount: quoteAmount, Sequence: 3},
		{AccountID: quoteCounterparty, AssetCode: quote.QuoteAsset, Direction: ledger.PostingDirectionCredit, Amount: quoteAmount, Sequence: 4},
	})
	if err != nil {
		return Conversion{}, fmt.Errorf("post conversion journal: %w", err)
	}
	conversion := Conversion{
		IdempotencyKey: request.IdempotencyKey,
		QuoteID:        quote.ID,
		Kind:           request.Kind,
		ReferenceType:  request.ReferenceType,
		ReferenceID:    request.ReferenceID,
		BaseAmount:     baseAmount,
		QuoteAmount:    quoteAmount,
		JournalEntryID: journal.ID,
	}
	err = s.db.QueryRowContext(ctx, `
		INSERT INTO fx_conversions (idempotency_key, quote_id, kind, reference_type, reference_id, base_amount, quote_amount, journal_entry_id)
		VALUES (?, ?::uuid, ?, ?, ?, ?, ?, ?::uuid)
		RETURNING id::text, created_at`,
		conversion.IdempotencyKey, conversion.QuoteID, string(conversion.Kind), conversion.ReferenceType, conversion.ReferenceID,
		conversion.BaseAmount, conversion.QuoteAmount, journal.ID).Scan(&conversion.ID, &conversion.CreatedAt)
	if err != nil {
		if strings.Contains(err.Error(), "duplicate key") {
			return s.conversionByKey(ctx, request.IdempotencyKey)
		}
		return Conversion{}, fmt.Errorf("persist conversion: %w", err)
	}
	if request.Kind == KindActual {
		if err := s.postVariance(ctx, conversion, quote, request, at); err != nil {
			return Conversion{}, err
		}
	}
	return s.conversionByKey(ctx, request.IdempotencyKey)
}

// postVariance compares the actual conversion with the estimate recorded for
// the same reference and posts the realized difference. Gain: the actual
// yielded more quote asset than estimated — debit destination, credit
// variance gain. Loss is the mirror. Zero variance posts nothing.
func (s *Service) postVariance(ctx context.Context, actual Conversion, quote Quote, request ConvertRequest, at time.Time) error {
	var estimatedAmount decimal.Decimal
	err := s.db.QueryRowContext(ctx, `
		SELECT quote_amount FROM fx_conversions
		WHERE reference_type = ? AND reference_id = ? AND kind = 'ESTIMATE'
		ORDER BY created_at DESC LIMIT 1`, actual.ReferenceType, actual.ReferenceID).Scan(&estimatedAmount)
	if err == sql.ErrNoRows {
		return nil
	}
	if err != nil {
		return fmt.Errorf("load estimate for variance: %w", err)
	}
	variance := actual.QuoteAmount.Sub(estimatedAmount)
	if variance.IsZero() {
		return nil
	}
	if s.accounts.VarianceGainAccountID == "" || s.accounts.VarianceLossAccountID == "" {
		return fmt.Errorf("%w: variance of %s realized but no variance accounts configured", ErrInvalidConversion, variance)
	}
	var postings []ledger.Posting
	if variance.IsPositive() {
		postings = []ledger.Posting{
			{AccountID: request.QuoteDestAccountID, AssetCode: quote.QuoteAsset, Direction: ledger.PostingDirectionDebit, Amount: variance, Sequence: 1},
			{AccountID: s.accounts.VarianceGainAccountID, AssetCode: quote.QuoteAsset, Direction: ledger.PostingDirectionCredit, Amount: variance, Sequence: 2},
		}
	} else {
		postings = []ledger.Posting{
			{AccountID: s.accounts.VarianceLossAccountID, AssetCode: quote.QuoteAsset, Direction: ledger.PostingDirectionDebit, Amount: variance.Abs(), Sequence: 1},
			{AccountID: request.QuoteDestAccountID, AssetCode: quote.QuoteAsset, Direction: ledger.PostingDirectionCredit, Amount: variance.Abs(), Sequence: 2},
		}
	}
	journal, err := s.ledger.PostJournal(ctx, ledger.JournalEntry{
		IdempotencyKey: "fx-variance:" + actual.IdempotencyKey,
		Type:           "FX_REALIZED_VARIANCE",
		ReferenceType:  actual.ReferenceType,
		ReferenceID:    actual.ReferenceID,
		Status:         ledger.JournalStatusPosted,
		OccurredAt:     at.UTC(),
		Metadata:       map[string]any{"estimated": estimatedAmount.String(), "actual": actual.QuoteAmount.String()},
	}, postings)
	if err != nil {
		return fmt.Errorf("post variance journal: %w", err)
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE fx_conversions SET variance_journal_entry_id = ?::uuid WHERE id = ?::uuid`, journal.ID, actual.ID); err != nil {
		return fmt.Errorf("link variance journal: %w", err)
	}
	return nil
}

func (s *Service) quoteByKey(ctx context.Context, key string) (Quote, error) {
	quote, err := scanQuote(s.db.QueryRowContext(ctx, `SELECT `+quoteColumns+` FROM fx_quotes WHERE idempotency_key = ?`, key))
	if err == sql.ErrNoRows {
		return Quote{}, fmt.Errorf("%w: quote key %s", ErrNotFound, key)
	}
	return quote, err
}

func (s *Service) quoteByID(ctx context.Context, id string) (Quote, error) {
	quote, err := scanQuote(s.db.QueryRowContext(ctx, `SELECT `+quoteColumns+` FROM fx_quotes WHERE id = ?::uuid`, id))
	if err == sql.ErrNoRows {
		return Quote{}, fmt.Errorf("%w: quote %s", ErrNotFound, id)
	}
	return quote, err
}

func (s *Service) conversionByKey(ctx context.Context, key string) (Conversion, error) {
	conversion, err := scanConversion(s.db.QueryRowContext(ctx, `SELECT `+conversionColumns+` FROM fx_conversions WHERE idempotency_key = ?`, key))
	if err == sql.ErrNoRows {
		return Conversion{}, fmt.Errorf("%w: conversion key %s", ErrNotFound, key)
	}
	return conversion, err
}

const quoteColumns = `id::text, idempotency_key, base_asset, quote_asset, mid_rate, spread_rate, effective_rate, source, quoted_at, expires_at, request_hash, created_at`
const conversionColumns = `id::text, idempotency_key, quote_id::text, kind, reference_type, reference_id, base_amount, quote_amount, COALESCE(journal_entry_id::text, ''), COALESCE(variance_journal_entry_id::text, ''), created_at`

func scanQuote(row interface{ Scan(...any) error }) (Quote, error) {
	var quote Quote
	if err := row.Scan(
		&quote.ID, &quote.IdempotencyKey, &quote.BaseAsset, &quote.QuoteAsset, &quote.MidRate, &quote.SpreadRate,
		&quote.EffectiveRate, &quote.Source, &quote.QuotedAt, &quote.ExpiresAt, &quote.RequestHash, &quote.CreatedAt,
	); err != nil {
		return Quote{}, err
	}
	return quote, nil
}

func scanConversion(row interface{ Scan(...any) error }) (Conversion, error) {
	var conversion Conversion
	var kind string
	if err := row.Scan(
		&conversion.ID, &conversion.IdempotencyKey, &conversion.QuoteID, &kind, &conversion.ReferenceType,
		&conversion.ReferenceID, &conversion.BaseAmount, &conversion.QuoteAmount,
		&conversion.JournalEntryID, &conversion.VarianceJournalEntryID, &conversion.CreatedAt,
	); err != nil {
		return Conversion{}, err
	}
	conversion.Kind = ConversionKind(kind)
	return conversion, nil
}
