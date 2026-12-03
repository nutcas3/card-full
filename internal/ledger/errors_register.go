package ledger

import "full_card/internal/platformerrors"

// Sentinel meanings are part of the API contract: each registration
// declares the architectural kind and the stable machine code clients
// use for calls to action. Registered here because the package that
// owns the sentinel owns its meaning.
func init() {
	platformerrors.Register(ErrAccountNotActive, platformerrors.KindInvalid, "account_not_active")
	platformerrors.Register(ErrConflict, platformerrors.KindConflict, "conflict")
	platformerrors.Register(ErrIdempotencyConflict, platformerrors.KindConflict, "idempotency_conflict")
	platformerrors.Register(ErrInsufficientFunds, platformerrors.KindInvalid, "insufficient_funds")
	platformerrors.Register(ErrInvalidAccount, platformerrors.KindInvalid, "invalid_account")
	platformerrors.Register(ErrInvalidAmount, platformerrors.KindInvalid, "invalid_amount")
	platformerrors.Register(ErrInvalidAsset, platformerrors.KindInvalid, "invalid_asset")
	platformerrors.Register(ErrInvalidHold, platformerrors.KindInvalid, "invalid_hold")
	platformerrors.Register(ErrInvalidJournal, platformerrors.KindInvalid, "invalid_journal")
	platformerrors.Register(ErrInvalidPosting, platformerrors.KindInvalid, "invalid_posting")
	platformerrors.Register(ErrInvalidState, platformerrors.KindConflict, "invalid_state")
	platformerrors.Register(ErrJournalAlreadyReversed, platformerrors.KindConflict, "journal_already_reversed")
	platformerrors.Register(ErrNotFound, platformerrors.KindNotFound, "not_found")
	platformerrors.Register(ErrUnbalancedJournal, platformerrors.KindInvalid, "unbalanced_journal")
}
