package switching

import (
	"context"
	"errors"
	"time"
)

type MessageType string

const (
	MessageTypeAuthorizationRequest  MessageType = "0100"
	MessageTypeAuthorizationResponse MessageType = "0110"
	MessageTypeFinancialRequest      MessageType = "0200"
	MessageTypeFinancialResponse     MessageType = "0210"
	MessageTypeReversalRequest       MessageType = "0400"
	MessageTypeReversalResponse      MessageType = "0410"
	MessageTypeNetworkRequest        MessageType = "0800"
	MessageTypeNetworkResponse       MessageType = "0810"
)

type NetworkFields struct {
	MTI          MessageType `json:"mti"`
	STAN         string      `json:"stan"`
	RRN          string      `json:"rrn"`
	Amount       string      `json:"amount"`
	CurrencyCode string      `json:"currency_code"`
	TerminalID   string      `json:"terminal_id"`
	MerchantID   string      `json:"merchant_id"`
	ResponseCode string      `json:"response_code,omitempty"`
	AuthID       string      `json:"auth_id,omitempty"`
	POSEntryMode string      `json:"pos_entry_mode,omitempty"`
	EMVDataHex   string      `json:"emv_data_hex,omitempty"`
}

type Profile struct {
	Name        string            `json:"name"`
	Version     string            `json:"version"`
	LengthBytes int               `json:"length_bytes"`
	Fields      map[string]string `json:"fields"`
}

type NetworkAdapter interface {
	SendAuthorization(ctx context.Context, fields NetworkFields) (NetworkFields, error)
	SendReversal(ctx context.Context, fields NetworkFields) (NetworkFields, error)
	Close(ctx context.Context) error
}

type Endpoint struct {
	Name           string        `json:"name"`
	Address        string        `json:"address"`
	UseTLS         bool          `json:"use_tls"`
	Timeout        time.Duration `json:"timeout"`
	ProfileName    string        `json:"profile_name"`
	PublicTestOnly bool          `json:"public_test_only"`
}

var ErrNotImplemented = errors.New("network adapter is not implemented yet")

type StarterAdapter struct{}

func (StarterAdapter) SendAuthorization(_ context.Context, fields NetworkFields) (NetworkFields, error) {
	return fields, ErrNotImplemented
}
func (StarterAdapter) SendReversal(_ context.Context, fields NetworkFields) (NetworkFields, error) {
	return fields, ErrNotImplemented
}
func (StarterAdapter) Close(context.Context) error { return nil }
