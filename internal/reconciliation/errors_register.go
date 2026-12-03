package reconciliation

import "full_card/internal/platformerrors"

// Sentinel meanings are part of the API contract: each registration
// declares the architectural kind and the stable machine code clients
// use for calls to action. Registered here because the package that
// owns the sentinel owns its meaning.
func init() {
	platformerrors.Register(ErrBreakResolved, platformerrors.KindConflict, "break_resolved")
	platformerrors.Register(ErrIdempotencyConflict, platformerrors.KindConflict, "idempotency_conflict")
	platformerrors.Register(ErrInvalidRequest, platformerrors.KindInvalid, "invalid_request")
	platformerrors.Register(ErrNotFound, platformerrors.KindNotFound, "not_found")
}
