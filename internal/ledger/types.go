package ledger

import (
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

type AccountStatus string

const (
	AccountStatusActive AccountStatus = "ACTIVE"
	AccountStatusFrozen AccountStatus = "FROZEN"
	AccountStatusClosed AccountStatus = "CLOSED"
)

type Asset struct {
	Code         string    `json:"code"`
	Type         AssetType `json:"type"`
	Scale        int32     `json:"scale"`
	Chain        string    `json:"chain,omitempty"`
	Network      string    `json:"network,omitempty"`
	TokenAddress string    `json:"token_address,omitempty"`
	CreatedAt    time.Time `json:"created_at,omitempty"`
}

type Account struct {
	ID            string         `json:"id"`
	Class         AccountClass   `json:"class"`
	NormalBalance NormalBalance  `json:"normal_balance"`
	OwnerType     string         `json:"owner_type,omitempty"`
	OwnerID       string         `json:"owner_id,omitempty"`
	AssetCode     string         `json:"asset_code"`
	Status        AccountStatus  `json:"status"`
	Metadata      map[string]any `json:"metadata,omitempty"`
	CreatedAt     time.Time      `json:"created_at,omitempty"`
	UpdatedAt     time.Time      `json:"updated_at,omitempty"`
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
	ID                     string         `json:"id"`
	IdempotencyKey         string         `json:"idempotency_key"`
	Type                   string         `json:"type"`
	ReferenceType          string         `json:"reference_type,omitempty"`
	ReferenceID            string         `json:"reference_id,omitempty"`
	Status                 JournalStatus  `json:"status"`
	OccurredAt             time.Time      `json:"occurred_at"`
	PostedAt               time.Time      `json:"posted_at,omitempty"`
	ReversesJournalEntryID string         `json:"reverses_journal_entry_id,omitempty"`
	ReversalReason         string         `json:"reversal_reason,omitempty"`
	RequestHash            string         `json:"request_hash,omitempty"`
	Metadata               map[string]any `json:"metadata,omitempty"`
	CreatedAt              time.Time      `json:"created_at,omitempty"`
}

type Posting struct {
	ID             string           `json:"id"`
	JournalEntryID string           `json:"journal_entry_id"`
	AccountID      string           `json:"account_id"`
	AssetCode      string           `json:"asset_code"`
	Amount         decimal.Decimal  `json:"amount"`
	Direction      PostingDirection `json:"direction"`
	Sequence       int32            `json:"sequence"`
	CreatedAt      time.Time        `json:"created_at,omitempty"`
}

type HoldStatus string

const (
	HoldStatusActive   HoldStatus = "ACTIVE"
	HoldStatusCaptured HoldStatus = "CAPTURED"
	HoldStatusReleased HoldStatus = "RELEASED"
	HoldStatusExpired  HoldStatus = "EXPIRED"
)

type Hold struct {
	ID                     string          `json:"id"`
	AccountID              string          `json:"account_id"`
	AssetCode              string          `json:"asset_code"`
	Amount                 decimal.Decimal `json:"amount"`
	CapturedAmount         decimal.Decimal `json:"captured_amount"`
	Status                 HoldStatus      `json:"status"`
	ReferenceType          string          `json:"reference_type,omitempty"`
	ReferenceID            string          `json:"reference_id,omitempty"`
	IdempotencyKey         string          `json:"idempotency_key"`
	ExpiresAt              *time.Time      `json:"expires_at,omitempty"`
	CapturedJournalEntryID string          `json:"captured_journal_entry_id,omitempty"`
	ReleaseJournalEntryID  string          `json:"release_journal_entry_id,omitempty"`
	RequestHash            string          `json:"request_hash,omitempty"`
	Metadata               map[string]any  `json:"metadata,omitempty"`
	CreatedAt              time.Time       `json:"created_at,omitempty"`
	UpdatedAt              time.Time       `json:"updated_at,omitempty"`
	ReleasedAt             *time.Time      `json:"released_at,omitempty"`
}

type CaptureHoldRequest struct {
	HoldID                string          `json:"hold_id"`
	Amount                decimal.Decimal `json:"amount"`
	CounterpartyAccountID string          `json:"counterparty_account_id"`
	Entry                 JournalEntry    `json:"entry"`
	ReleaseRemainder      bool            `json:"release_remainder,omitempty"`
}

type CaptureResult struct {
	Hold    Hold         `json:"hold"`
	Journal JournalEntry `json:"journal"`
}
