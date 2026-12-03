package acquiring

import "full_card/internal/platformerrors"

// Sentinel meanings are part of the API contract: each registration
// declares the architectural kind and the stable machine code clients
// use for calls to action. Registered here because the package that
// owns the sentinel owns its meaning.
func init() {
	platformerrors.Register(ErrIdempotencyConflict, platformerrors.KindConflict, "idempotency_conflict")
	platformerrors.Register(ErrInvalidCapture, platformerrors.KindInvalid, "invalid_capture")
	platformerrors.Register(ErrInvalidFeeSchedule, platformerrors.KindInvalid, "invalid_fee_schedule")
	platformerrors.Register(ErrInvalidMerchant, platformerrors.KindInvalid, "invalid_merchant")
	platformerrors.Register(ErrInvalidRefund, platformerrors.KindInvalid, "invalid_refund")
	platformerrors.Register(ErrInvalidRequest, platformerrors.KindInvalid, "invalid_request")
	platformerrors.Register(ErrInvalidReversal, platformerrors.KindInvalid, "invalid_reversal")
	platformerrors.Register(ErrMerchantConflict, platformerrors.KindConflict, "merchant_conflict")
	platformerrors.Register(ErrMerchantInactive, platformerrors.KindInvalid, "merchant_inactive")
	platformerrors.Register(ErrMerchantNotFound, platformerrors.KindNotFound, "merchant_not_found")
	platformerrors.Register(ErrTransactionNotFound, platformerrors.KindNotFound, "transaction_not_found")
}
