package ledger

import (
	"errors"
	"time"

	"github.com/shopspring/decimal"
)

type AssetType string

const (
	AssetTypeFiat   AssetType = "FIAT"
	AssetTypeCrypto AssetType = "CRYPTO"
)

type AccountClass string

const (
	AccountClassAsset     AccountClass = "ASSET"
	AccountClassLiability AccountClass = "LIABILITY"
	AccountClassEquity    AccountClass = "EQUITY"
	AccountClassRevenue   AccountClass = "REVENUE"
	AccountClassExpense   AccountClass = "EXPENSE"
	AccountClassSuspense  AccountClass = "SUSPENSE"
)

type NormalBalance string

const (
	NormalBalanceDebit  NormalBalance = "DEBIT"
	NormalBalanceCredit NormalBalance = "CREDIT"
)

type Asset struct {
	Code         string    `json:"code"`
	Type         AssetType `json:"type"`
	Scale        int32     `json:"scale"`
	Chain        string    `json:"chain,omitempty"`
	Network      string    `json:"network,omitempty"`
	TokenAddress string    `json:"token_address,omitempty"`
}

type Account struct {
	ID            string         `json:"id"`
	Class         AccountClass   `json:"class"`
	NormalBalance NormalBalance  `json:"normal_balance"`
	OwnerType     string         `json:"owner_type,omitempty"`
	OwnerID       string         `json:"owner_id,omitempty"`
	AssetCode     string         `json:"asset_code"`
	Status        string         `json:"status"`
	Metadata      map[string]any `json:"metadata,omitempty"`
}

type JournalStatus string

const (
	JournalStatusPending  JournalStatus = "PENDING"
	JournalStatusPosted   JournalStatus = "POSTED"
	JournalStatusReversed JournalStatus = "REVERSED"
)

type PostingDirection string

const (
	PostingDirectionDebit  PostingDirection = "DEBIT"
	PostingDirectionCredit PostingDirection = "CREDIT"
)

type JournalEntry struct {
	ID             string            `json:"id"`
	IdempotencyKey string            `json:"idempotency_key"`
	Type           string            `json:"type"`
	ReferenceType  string            `json:"reference_type,omitempty"`
	ReferenceID    string            `json:"reference_id,omitempty"`
	Status         JournalStatus     `json:"status"`
	OccurredAt     time.Time         `json:"occurred_at"`
	PostedAt       time.Time         `json:"posted_at,omitempty"`
	Metadata       map[string]string `json:"metadata,omitempty"`
}

type Posting struct {
	ID             string           `json:"id"`
	JournalEntryID string           `json:"journal_entry_id"`
	AccountID      string           `json:"account_id"`
	AssetCode      string           `json:"asset_code"`
	Amount         decimal.Decimal  `json:"amount"`
	Direction      PostingDirection `json:"direction"`
	Sequence       int32            `json:"sequence"`
}

var ErrUnbalancedJournal = errors.New("journal postings do not balance by asset")

func ValidateJournal(postings []Posting) error {
	if len(postings) < 2 {
		return ErrUnbalancedJournal
	}

	balances := make(map[string]decimal.Decimal)
	for _, posting := range postings {
		if posting.AssetCode == "" || !posting.Amount.IsPositive() {
			return ErrUnbalancedJournal
		}
		signed := posting.Amount
		if posting.Direction == PostingDirectionCredit {
			signed = signed.Neg()
		} else if posting.Direction != PostingDirectionDebit {
			return ErrUnbalancedJournal
		}
		balances[posting.AssetCode] = balances[posting.AssetCode].Add(signed)
	}

	for _, balance := range balances {
		if !balance.IsZero() {
			return ErrUnbalancedJournal
		}
	}
	return nil
}
