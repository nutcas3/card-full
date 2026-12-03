package issuing

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/shopspring/decimal"

	"full_card/internal/iso8583"
)

// ISOInboundHandler adapts inbound network authorization traffic to the
// issuing decision service. Field mapping: PAN token reference (2), amount
// in minor units (4), transmission time (7), STAN (11), MCC (18), POS entry
// mode determining channel (22), RRN (37), currency (49). Reversals arrive
// as 0400/0420 and release the original authorization hold.
type ISOInboundHandler struct {
	decisions *DecisionService
	store     *SQLStore
}

func NewISOInboundHandler(decisions *DecisionService, store *SQLStore) *ISOInboundHandler {
	return &ISOInboundHandler{decisions: decisions, store: store}
}

func (h *ISOInboundHandler) Handle(ctx context.Context, request *iso8583.Message) (*iso8583.Message, error) {
	switch request.MTI {
	case "0200":
		return h.authorize(ctx, request)
	case "0400", "0420":
		return h.reverse(ctx, request)
	case "0800":
		return iso8583.NewMessage("0810").Set(11, request.Get(11)).Set(70, request.Get(70)).Set(39, "00"), nil
	}
	return nil, fmt.Errorf("unsupported inbound MTI %s", request.MTI)
}

func (h *ISOInboundHandler) authorize(ctx context.Context, request *iso8583.Message) (*iso8583.Message, error) {
	card, err := h.store.GetCardByTokenRef(ctx, request.Get(2))
	response := iso8583.ResponseFor(request, "05")
	if err != nil {
		response.Set(39, "14") // no card on file
		return response, nil
	}
	amount, err := minorUnitsToDecimal(request.Get(4))
	if err != nil {
		response.Set(39, "30") // format error
		return response, nil
	}
	decision, err := h.decisions.Authorize(ctx, AuthorizationRequest{
		CardID:         card.ID,
		IdempotencyKey: "iso-inbound:" + request.Get(11) + ":" + request.Get(37),
		Amount:         amount,
		Currency:       numericCurrencyAlpha(request.Get(49)),
		MCC:            request.Get(18),
		Channel:        channelFromPOSEntryMode(request.Get(22)),
		STAN:           request.Get(11),
		RRN:            request.Get(37),
		OccurredAt:     time.Now().UTC(),
	})
	if err != nil {
		response.Set(39, "96") // system malfunction — never approve on internal error
		return response, nil
	}
	response.Set(39, decision.ResponseCode)
	if decision.ResponseCode == "00" {
		response.Set(38, decision.ID[:6])
	}
	return response, nil
}

func (h *ISOInboundHandler) reverse(ctx context.Context, request *iso8583.Message) (*iso8583.Message, error) {
	response := iso8583.NewMessage("0410").Set(11, request.Get(11)).Set(39, "00")
	card, err := h.store.GetCardByTokenRef(ctx, request.Get(2))
	if err != nil {
		return response, nil // acknowledge regardless: never leave the network retrying forever
	}
	if err := h.decisions.ReverseByNetworkReference(ctx, card.ID, request.Get(11), request.Get(37)); err != nil && !errors.Is(err, ErrNotFound) {
		response.Set(39, "00") // still acknowledge — the reversal is recorded for investigation
	}
	return response, nil
}

func minorUnitsToDecimal(minor string) (decimal.Decimal, error) {
	if len(minor) != 12 {
		return decimal.Zero, fmt.Errorf("amount field must be 12 digits")
	}
	value, err := decimal.NewFromString(minor)
	if err != nil {
		return decimal.Zero, err
	}
	return value.Div(decimal.NewFromInt(100)), nil
}

func numericCurrencyAlpha(numeric string) string {
	codes := map[string]string{
		"404": "KES", "840": "USD", "978": "EUR", "826": "GBP", "800": "UGX", "834": "TZS", "566": "NGN", "710": "ZAR",
	}
	if alpha, ok := codes[numeric]; ok {
		return alpha
	}
	return numeric
}

func channelFromPOSEntryMode(mode string) Channel {
	if len(mode) >= 2 && mode[:2] == "01" {
		return ChannelEcommerce
	}
	return ChannelPOS
}
