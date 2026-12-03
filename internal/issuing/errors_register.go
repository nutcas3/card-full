package issuing

import "full_card/internal/platformerrors"

// Sentinel meanings are part of the API contract: each registration
// declares the architectural kind and the stable machine code clients
// use for calls to action. Registered here because the package that
// owns the sentinel owns its meaning.
func init() {
	platformerrors.Register(ErrConflict, platformerrors.KindConflict, "conflict")
	platformerrors.Register(ErrCrossCurrencyUnsupported, platformerrors.KindInvalid, "cross_currency_unsupported")
	platformerrors.Register(ErrIdempotencyConflict, platformerrors.KindConflict, "idempotency_conflict")
	platformerrors.Register(ErrInvalidAuthorization, platformerrors.KindInvalid, "invalid_authorization")
	platformerrors.Register(ErrInvalidAuthorizationState, platformerrors.KindInvalid, "invalid_authorization_state")
	platformerrors.Register(ErrInvalidCard, platformerrors.KindInvalid, "invalid_card")
	platformerrors.Register(ErrInvalidControls, platformerrors.KindInvalid, "invalid_controls")
	platformerrors.Register(ErrInvalidProgram, platformerrors.KindInvalid, "invalid_program")
	platformerrors.Register(ErrInvalidTransition, platformerrors.KindConflict, "invalid_transition")
	platformerrors.Register(ErrNotFound, platformerrors.KindNotFound, "not_found")
}
