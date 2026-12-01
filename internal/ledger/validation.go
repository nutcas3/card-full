package ledger

import (
	"errors"
	"fmt"
	"strings"

	"github.com/shopspring/decimal"
)

var (
	ErrInvalidAsset      = errors.New("invalid asset")
	ErrInvalidAccount    = errors.New("invalid account")
	ErrInvalidJournal    = errors.New("invalid journal entry")
	ErrInvalidPosting    = errors.New("invalid posting")
	ErrInvalidHold       = errors.New("invalid ledger hold")
	ErrInvalidAmount     = errors.New("invalid amount")
	ErrUnbalancedJournal = errors.New("journal postings do not balance by asset")
)

func ValidateAsset(asset Asset) error {
	if strings.TrimSpace(asset.Code) == "" {
		return fmt.Errorf("%w: code is required", ErrInvalidAsset)
	}
	if asset.Type != AssetTypeFiat && asset.Type != AssetTypeCrypto {
		return fmt.Errorf("%w: unsupported type %q", ErrInvalidAsset, asset.Type)
	}
	if asset.Scale < 0 || asset.Scale > 18 {
		return fmt.Errorf("%w: scale must be between 0 and 18", ErrInvalidAsset)
	}
	if asset.Type == AssetTypeFiat && (asset.Chain != "" || asset.Network != "" || asset.TokenAddress != "") {
		return fmt.Errorf("%w: fiat assets cannot have chain metadata", ErrInvalidAsset)
	}
	return nil
}

func ValidateAccount(account Account) error {
	if account.Class == "" {
		return fmt.Errorf("%w: class is required", ErrInvalidAccount)
	}
	switch account.Class {
	case AccountClassAsset, AccountClassLiability, AccountClassEquity, AccountClassRevenue, AccountClassExpense, AccountClassSuspense:
	default:
		return fmt.Errorf("%w: unsupported class %q", ErrInvalidAccount, account.Class)
	}
	if account.NormalBalance != NormalBalanceDebit && account.NormalBalance != NormalBalanceCredit {
		return fmt.Errorf("%w: unsupported normal balance %q", ErrInvalidAccount, account.NormalBalance)
	}
	if strings.TrimSpace(account.AssetCode) == "" {
		return fmt.Errorf("%w: asset code is required", ErrInvalidAccount)
	}
	if account.Status == "" {
		return nil
	}
	switch account.Status {
	case AccountStatusActive, AccountStatusFrozen, AccountStatusClosed:
		return nil
	default:
		return fmt.Errorf("%w: unsupported status %q", ErrInvalidAccount, account.Status)
	}
}

func ValidateJournalEntry(entry JournalEntry) error {
	if strings.TrimSpace(entry.IdempotencyKey) == "" {
		return fmt.Errorf("%w: idempotency key is required", ErrInvalidJournal)
	}
	if strings.TrimSpace(entry.Type) == "" {
		return fmt.Errorf("%w: type is required", ErrInvalidJournal)
	}
	if entry.OccurredAt.IsZero() {
		return fmt.Errorf("%w: occurred_at is required", ErrInvalidJournal)
	}
	if entry.Status != "" && entry.Status != JournalStatusPosted && entry.Status != JournalStatusPending && entry.Status != JournalStatusReversed {
		return fmt.Errorf("%w: unsupported status %q", ErrInvalidJournal, entry.Status)
	}
	return nil
}

func ValidateJournal(postings []Posting) error {
	if len(postings) < 2 {
		return fmt.Errorf("%w: at least two postings are required", ErrUnbalancedJournal)
	}

	balances := make(map[string]decimal.Decimal)
	sequences := make(map[int32]struct{}, len(postings))
	for _, posting := range postings {
		if strings.TrimSpace(posting.AccountID) == "" {
			return fmt.Errorf("%w: account id is required", ErrInvalidPosting)
		}
		if strings.TrimSpace(posting.AssetCode) == "" {
			return fmt.Errorf("%w: asset code is required", ErrInvalidPosting)
		}
		if !posting.Amount.IsPositive() {
			return fmt.Errorf("%w: amount must be positive", ErrInvalidAmount)
		}
		if posting.Sequence <= 0 {
			return fmt.Errorf("%w: sequence must be positive", ErrInvalidPosting)
		}
		if _, exists := sequences[posting.Sequence]; exists {
			return fmt.Errorf("%w: duplicate sequence %d", ErrInvalidPosting, posting.Sequence)
		}
		sequences[posting.Sequence] = struct{}{}

		signed := posting.Amount
		if posting.Direction == PostingDirectionCredit {
			signed = signed.Neg()
		} else if posting.Direction != PostingDirectionDebit {
			return fmt.Errorf("%w: unsupported direction %q", ErrInvalidPosting, posting.Direction)
		}
		balances[posting.AssetCode] = balances[posting.AssetCode].Add(signed)
	}

	for asset, balance := range balances {
		if !balance.IsZero() {
			return fmt.Errorf("%w: asset %s is unbalanced by %s", ErrUnbalancedJournal, asset, balance)
		}
	}
	return nil
}

func ValidateAmountScale(amount decimal.Decimal, scale int32) error {
	if !amount.IsPositive() {
		return fmt.Errorf("%w: amount must be positive", ErrInvalidAmount)
	}
	if scale < 0 || scale > 18 {
		return fmt.Errorf("%w: asset scale must be between 0 and 18", ErrInvalidAmount)
	}
	if !amount.Equal(amount.Truncate(scale)) {
		return fmt.Errorf("%w: amount %s exceeds asset scale %d", ErrInvalidAmount, amount, scale)
	}
	return nil
}

func ValidateHold(hold Hold) error {
	if strings.TrimSpace(hold.AccountID) == "" {
		return fmt.Errorf("%w: account id is required", ErrInvalidHold)
	}
	if strings.TrimSpace(hold.AssetCode) == "" {
		return fmt.Errorf("%w: asset code is required", ErrInvalidHold)
	}
	if strings.TrimSpace(hold.IdempotencyKey) == "" {
		return fmt.Errorf("%w: idempotency key is required", ErrInvalidHold)
	}
	if err := ValidateAmountScale(hold.Amount, 18); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidHold, err)
	}
	switch hold.Status {
	case "", HoldStatusActive, HoldStatusCaptured, HoldStatusReleased, HoldStatusExpired:
		return nil
	default:
		return fmt.Errorf("%w: unsupported status %q", ErrInvalidHold, hold.Status)
	}
}
