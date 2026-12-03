package events

import "full_card/internal/platformerrors"

// Sentinel meanings are part of the API contract: each registration
// declares the architectural kind and the stable machine code clients
// use for calls to action. Registered here because the package that
// owns the sentinel owns its meaning.
func init() {
	platformerrors.Register(ErrInvalidEvent, platformerrors.KindInvalid, "invalid_event")
	platformerrors.Register(ErrInvalidPayload, platformerrors.KindInvalid, "invalid_payload")
	platformerrors.Register(ErrInvalidState, platformerrors.KindConflict, "invalid_state")
	platformerrors.Register(ErrNoPublisher, platformerrors.KindInvalid, "no_publisher")
	platformerrors.Register(ErrNotFound, platformerrors.KindNotFound, "not_found")
}
