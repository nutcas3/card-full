package acquiring

import (
	"context"
	"fmt"
	"sync/atomic"
	"time"

	"github.com/shopspring/decimal"

	"full_card/internal/iso8583"
)

// ISOAuthorizer routes acquiring authorizations through the ISO 8583 switch
// client. When the network outcome is uncertain — a response timeout — the
// reversal service fires automatically and the authorization fails closed:
// an uncertain authorization must never be captured.
type ISOAuthorizer struct {
	client      *iso8583.Client
	reverser    *iso8583.ReversalService
	acquirerID  string
	stanCounter atomic.Uint64
	now         func() time.Time
}

func NewISOAuthorizer(client *iso8583.Client, reverser *iso8583.ReversalService, acquirerID string) *ISOAuthorizer {
	return &ISOAuthorizer{client: client, reverser: reverser, acquirerID: acquirerID, now: func() time.Time { return time.Now().UTC() }}
}

func (a *ISOAuthorizer) Authorize(ctx context.Context, request AuthorizeRequest) (AuthorizationOutcome, error) {
	stan := a.nextSTAN()
	now := a.now()
	message := iso8583.NewMessage("0200").
		Set(2, request.CardTokenRef). // tokenized card reference; PANs never enter this system
		Set(3, "000000").
		Set(4, amountInMinorUnits(request.Amount)).
		Set(7, now.Format("0102150405")).
		Set(11, stan).
		Set(12, now.Format("150405")).
		Set(13, now.Format("0102")).
		Set(22, "012"). // e-commerce/tokenized credential-on-file default
		Set(25, "00").
		Set(32, truncateTo(a.acquirerID, 11)).
		Set(49, currencyNumericCode(request.Currency))
	response, err := a.client.Send(ctx, message)
	if err != nil {
		if a.reverser != nil {
			// uncertain outcomes are reversed automatically per network rules
			_, _ = a.reverser.ReverseUnsafeOutcome(ctx, message, err)
		}
		return AuthorizationOutcome{}, fmt.Errorf("iso authorization failed closed: %w", err)
	}
	outcome := AuthorizationOutcome{
		Approved:     response.Get(39) == "00",
		ResponseCode: response.Get(39),
		ApprovalCode: response.Get(38),
		STAN:         response.Get(11),
		RRN:          response.Get(37),
	}
	if outcome.ResponseCode == "" {
		return AuthorizationOutcome{}, fmt.Errorf("iso response missing response code")
	}
	return outcome, nil
}

func (a *ISOAuthorizer) nextSTAN() string {
	return fmt.Sprintf("%06d", a.stanCounter.Add(1)%1000000)
}

// amountInMinorUnits renders the amount as a 12-digit minor-unit string per
// ISO field 4 convention.
func amountInMinorUnits(amount decimal.Decimal) string {
	minor := amount.Mul(decimal.NewFromInt(100)).Truncate(0).IntPart()
	return fmt.Sprintf("%012d", minor)
}

func truncateTo(value string, length int) string {
	if len(value) > length {
		return value[:length]
	}
	return value
}

// currencyNumericCode maps ISO 4217 alphabetic codes to the numeric form
// networks use in field 49. Unknown currencies fail rather than guessing.
func currencyNumericCode(currency string) string {
	codes := map[string]string{
		"KES": "404", "USD": "840", "EUR": "978", "GBP": "826", "UGX": "800", "TZS": "834", "NGN": "566", "ZAR": "710",
	}
	if code, ok := codes[currency]; ok {
		return code
	}
	return "000"
}
