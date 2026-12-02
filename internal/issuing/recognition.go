package issuing

import (
	"context"
	"fmt"
	"strings"

	"github.com/uptrace/bun"

	"full_card/internal/ledger"
	"full_card/internal/tax"
)

// FeeRecognitionRequest recognizes a fee or interchange amount with its statutory
// tax split. The journal mapping assumes tax-exclusive service amounts controlled
// by the active rule packages:
//
//	DEBIT  receivable: gross + collected taxes - withheld taxes
//	DEBIT  withheld-tax asset: per withheld line (tax credit due back to us)
//	CREDIT revenue: gross service amount
//	CREDIT collected-tax liability: per collected line (VAT payable, royalties)
type FeeRecognitionRequest struct {
	IdempotencyKey            string      `json:"idempotency_key"`
	TaxContext                tax.Context `json:"tax_context"`
	ReferenceType             string      `json:"reference_type,omitempty"`
	ReferenceID               string      `json:"reference_id,omitempty"`
	ReceivableAccountID       string      `json:"receivable_account_id"`
	RevenueAccountID          string      `json:"revenue_account_id"`
	CollectedTaxAccountID     string      `json:"collected_tax_account_id"`
	WithheldTaxAssetAccountID string      `json:"withheld_tax_asset_account_id"`
}

type FeeRecognitionResult struct {
	Calculation tax.Calculation       `json:"calculation"`
	Stored      tax.StoredCalculation `json:"stored"`
	Journal     ledger.JournalEntry   `json:"journal"`
}

type RecognitionService struct {
	db        *bun.DB
	ledger    ledger.Service
	taxEngine tax.Engine
	taxStore  *tax.SQLStore
}

func NewRecognitionService(db *bun.DB, ledgerService ledger.Service, taxEngine tax.Engine, taxStore *tax.SQLStore) *RecognitionService {
	return &RecognitionService{db: db, ledger: ledgerService, taxEngine: taxEngine, taxStore: taxStore}
}

func ValidateFeeRecognitionRequest(request FeeRecognitionRequest) error {
	if strings.TrimSpace(request.IdempotencyKey) == "" {
		return fmt.Errorf("%w: idempotency key is required", tax.ErrInvalidCalculation)
	}
	for _, accountID := range []string{request.ReceivableAccountID, request.RevenueAccountID, request.CollectedTaxAccountID, request.WithheldTaxAssetAccountID} {
		if strings.TrimSpace(accountID) == "" {
			return fmt.Errorf("%w: receivable, revenue, collected-tax, and withheld-tax asset accounts are all required", tax.ErrInvalidCalculation)
		}
	}
	return tax.ValidateContext(request.TaxContext)
}

func (s *RecognitionService) RecognizeFee(ctx context.Context, request FeeRecognitionRequest) (FeeRecognitionResult, error) {
	if err := ValidateFeeRecognitionRequest(request); err != nil {
		return FeeRecognitionResult{}, err
	}

	calculation, err := s.taxEngine.Calculate(ctx, request.TaxContext)
	if err != nil {
		return FeeRecognitionResult{}, fmt.Errorf("calculate fee tax: %w", err)
	}
	stored, err := s.taxStore.SaveCalculation(ctx, request.IdempotencyKey, request.TaxContext, calculation)
	if err != nil {
		return FeeRecognitionResult{}, err
	}

	postings, err := recognitionPostings(request, calculation)
	if err != nil {
		return FeeRecognitionResult{}, err
	}
	journal, err := s.ledger.PostJournal(ctx, ledger.JournalEntry{
		IdempotencyKey: "fee-recognition:" + request.IdempotencyKey,
		Type:           "FEE_RECOGNITION",
		ReferenceType:  request.ReferenceType,
		ReferenceID:    request.ReferenceID,
		OccurredAt:     request.TaxContext.OccurredAt,
		Metadata:       map[string]any{"tax_calculation_id": stored.ID},
	}, postings)
	if err != nil {
		return FeeRecognitionResult{}, fmt.Errorf("post fee recognition journal: %w", err)
	}
	return FeeRecognitionResult{Calculation: calculation, Stored: stored, Journal: journal}, nil
}

func recognitionPostings(request FeeRecognitionRequest, calculation tax.Calculation) ([]ledger.Posting, error) {
	asset := request.TaxContext.Currency
	gross := request.TaxContext.Amount
	collected := tax.CollectedTotal(calculation)
	withheld := tax.WithheldTotal(calculation)
	receivable := gross.Add(collected).Sub(withheld)

	postings := make([]ledger.Posting, 0, 4)
	sequence := int32(1)
	if receivable.IsPositive() {
		postings = append(postings, ledger.Posting{AccountID: request.ReceivableAccountID, AssetCode: asset, Amount: receivable, Direction: ledger.PostingDirectionDebit, Sequence: sequence})
		sequence++
	}
	if withheld.IsPositive() {
		postings = append(postings, ledger.Posting{AccountID: request.WithheldTaxAssetAccountID, AssetCode: asset, Amount: withheld, Direction: ledger.PostingDirectionDebit, Sequence: sequence})
		sequence++
	}
	postings = append(postings, ledger.Posting{AccountID: request.RevenueAccountID, AssetCode: asset, Amount: gross, Direction: ledger.PostingDirectionCredit, Sequence: sequence})
	sequence++
	if collected.IsPositive() {
		postings = append(postings, ledger.Posting{AccountID: request.CollectedTaxAccountID, AssetCode: asset, Amount: collected, Direction: ledger.PostingDirectionCredit, Sequence: sequence})
	}
	return postings, nil
}
