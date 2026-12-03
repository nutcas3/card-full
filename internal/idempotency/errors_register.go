package idempotency

import "full_card/internal/platformerrors"

// Sentinel meanings are part of the API contract: each registration
// declares the architectural kind and the stable machine code clients
// use for calls to action. Registered here because the package that
// owns the sentinel owns its meaning.
func init() {
	platformerrors.Register(ErrFailed, platformerrors.KindInvalid, "failed")
	platformerrors.Register(ErrInProgress, platformerrors.KindConflict, "in_progress")
	platformerrors.Register(ErrInvalidRecord, platformerrors.KindInvalid, "invalid_record")
	platformerrors.Register(ErrInvalidState, platformerrors.KindConflict, "invalid_state")
	platformerrors.Register(ErrNotFound, platformerrors.KindNotFound, "not_found")
	platformerrors.Register(ErrRequestConflict, platformerrors.KindConflict, "request_conflict")
}
