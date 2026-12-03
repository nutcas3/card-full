package tax

import "full_card/internal/platformerrors"

// Sentinel meanings are part of the API contract: each registration
// declares the architectural kind and the stable machine code clients
// use for calls to action. Registered here because the package that
// owns the sentinel owns its meaning.
func init() {
	platformerrors.Register(ErrConflict, platformerrors.KindConflict, "conflict")
	platformerrors.Register(ErrIdempotencyConflict, platformerrors.KindConflict, "idempotency_conflict")
	platformerrors.Register(ErrInvalidAmount, platformerrors.KindInvalid, "invalid_amount")
	platformerrors.Register(ErrInvalidCalculation, platformerrors.KindInvalid, "invalid_calculation")
	platformerrors.Register(ErrInvalidContext, platformerrors.KindInvalid, "invalid_context")
	platformerrors.Register(ErrInvalidPackage, platformerrors.KindInvalid, "invalid_package")
	platformerrors.Register(ErrInvalidRule, platformerrors.KindInvalid, "invalid_rule")
	platformerrors.Register(ErrNoApplicableRule, platformerrors.KindInvalid, "no_applicable_rule")
	platformerrors.Register(ErrNotFound, platformerrors.KindNotFound, "not_found")
	platformerrors.Register(ErrNotImplemented, platformerrors.KindInvalid, "not_implemented")
}
