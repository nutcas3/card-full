package iso8583

import "full_card/internal/platformerrors"

// Sentinel meanings are part of the API contract: each registration
// declares the architectural kind and the stable machine code clients
// use for calls to action. Registered here because the package that
// owns the sentinel owns its meaning.
func init() {
	platformerrors.Register(ErrInvalidMessage, platformerrors.KindInvalid, "invalid_message")
	platformerrors.Register(ErrMalformed, platformerrors.KindInvalid, "malformed")
	platformerrors.Register(ErrTimeout, platformerrors.KindUnavailable, "timeout")
	platformerrors.Register(ErrUnknownField, platformerrors.KindInvalid, "unknown_field")
}
