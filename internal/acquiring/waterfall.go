package acquiring

import (
	"fmt"

	"github.com/shopspring/decimal"
)

// FeeWaterfall decomposes a captured gross amount into the merchant pricing
// components. The merchant discount fee bundles interchange and scheme costs;
// the acquirer markup is what remains of it. Net payable is what the merchant
// receives after fees and the rolling reserve holdback.
type FeeWaterfall struct {
	Gross           decimal.Decimal `json:"gross"`
	MDRFee          decimal.Decimal `json:"mdr_fee"`
	InterchangeCost decimal.Decimal `json:"interchange_cost"`
	SchemeCost      decimal.Decimal `json:"scheme_cost"`
	AcquirerMarkup  decimal.Decimal `json:"acquirer_markup"`
	GatewayFee      decimal.Decimal `json:"gateway_fee"`
	ReserveAmount   decimal.Decimal `json:"reserve_amount"`
	NetPayable      decimal.Decimal `json:"net_payable"`
}

func CalculateWaterfall(gross decimal.Decimal, schedule FeeSchedule, reserveRate decimal.Decimal, scale int32) (FeeWaterfall, error) {
	if !gross.IsPositive() {
		return FeeWaterfall{}, fmt.Errorf("%w: waterfall gross amount must be positive", ErrInvalidFeeSchedule)
	}
	if scale < 0 || scale > 18 {
		return FeeWaterfall{}, fmt.Errorf("%w: scale must be between 0 and 18", ErrInvalidFeeSchedule)
	}
	round := func(amount decimal.Decimal) decimal.Decimal {
		return amount.Round(scale)
	}

	mdrFee := round(gross.Mul(schedule.MDRRate).Add(schedule.FixedFee))
	interchange := round(gross.Mul(schedule.InterchangeRate))
	scheme := round(gross.Mul(schedule.SchemeRate))
	markup := mdrFee.Sub(interchange).Sub(scheme)
	if markup.IsNegative() {
		return FeeWaterfall{}, fmt.Errorf("%w: acquirer markup cannot be negative (mdr %s, interchange %s, scheme %s)", ErrInvalidFeeSchedule, mdrFee, interchange, scheme)
	}
	gateway := round(schedule.GatewayFixed)

	netBeforeReserve := gross.Sub(mdrFee).Sub(gateway)
	reserve := round(netBeforeReserve.Mul(reserveRate))
	if reserve.IsNegative() {
		reserve = decimal.Zero
	}
	net := netBeforeReserve.Sub(reserve)

	return FeeWaterfall{
		Gross:           gross,
		MDRFee:          mdrFee,
		InterchangeCost: interchange,
		SchemeCost:      scheme,
		AcquirerMarkup:  markup,
		GatewayFee:      gateway,
		ReserveAmount:   reserve,
		NetPayable:      net,
	}, nil
}
