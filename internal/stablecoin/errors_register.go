package stablecoin

import "full_card/internal/platformerrors"

// Sentinel meanings are part of the API contract: each registration
// declares the architectural kind and the stable machine code clients
// use for calls to action. Registered here because the package that
// owns the sentinel owns its meaning.
func init() {
	platformerrors.Register(ErrIdempotencyConflict, platformerrors.KindConflict, "idempotency_conflict")
	platformerrors.Register(ErrInvalidTransfer, platformerrors.KindInvalid, "invalid_transfer")
	platformerrors.Register(ErrInvalidTransition, platformerrors.KindConflict, "invalid_transition")
	platformerrors.Register(ErrNotFound, platformerrors.KindNotFound, "not_found")
	platformerrors.Register(ErrScreeningFailed, platformerrors.KindInvalid, "screening_failed")
}
