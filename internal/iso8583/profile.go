// Package iso8583 implements a configurable ISO 8583 switch boundary:
// field specifications, bitmap codecs, persistent client/server transports,
// MTI routing, reversal generation for uncertain responses, and a
// deterministic network simulator. PANs are never logged or persisted —
// only masked forms appear in metadata.
package iso8583

import (
	"errors"
	"fmt"
)

var (
	ErrInvalidMessage = errors.New("iso8583: invalid message")
	ErrUnknownField   = errors.New("iso8583: unknown field")
	ErrMalformed      = errors.New("iso8583: malformed message")
	ErrTimeout        = errors.New("iso8583: response timeout")
)

type LengthEncoding int

const (
	// LengthFixed means the field always carries exactly Length bytes.
	LengthFixed LengthEncoding = iota
	// LengthLLVAR means a 2-digit ASCII decimal length prefix.
	LengthLLVAR
	// LengthLLLVAR means a 3-digit ASCII decimal length prefix.
	LengthLLLVAR
)

type FieldEncoding int

const (
	EncodingASCII FieldEncoding = iota
	EncodingBCD
	EncodingBinary
)

// FieldSpec describes one ISO 8583 data element.
type FieldSpec struct {
	Encoding FieldEncoding
	Length   LengthEncoding
	MaxBytes int
}

// Profile is the network-specific codec configuration. Networks differ in
// field encodings and presence conventions, so the profile is explicit
// configuration rather than hardcoded behavior.
type Profile struct {
	Name   string
	Fields map[int]FieldSpec
}

// DefaultProfile returns a common ASCII-oriented profile covering the fields
// this switch processes. Production deployments supply network-certified
// profiles through configuration.
func DefaultProfile() Profile {
	fixed := func(n int) FieldSpec { return FieldSpec{Encoding: EncodingASCII, Length: LengthFixed, MaxBytes: n} }
	llvar := func(n int) FieldSpec { return FieldSpec{Encoding: EncodingASCII, Length: LengthLLVAR, MaxBytes: n} }
	lllvar := func(n int) FieldSpec { return FieldSpec{Encoding: EncodingASCII, Length: LengthLLLVAR, MaxBytes: n} }
	return Profile{
		Name: "default-ascii",
		Fields: map[int]FieldSpec{
			2:   llvar(19),   // PAN
			3:   fixed(6),    // processing code
			4:   fixed(12),   // amount, transaction
			7:   fixed(10),   // transmission date time
			11:  fixed(6),    // STAN
			12:  fixed(6),    // local time
			13:  fixed(4),    // local date
			14:  fixed(4),    // expiration
			18:  fixed(4),    // merchant type (MCC)
			22:  fixed(3),    // POS entry mode
			25:  fixed(2),    // POS condition code
			32:  llvar(11),   // acquirer institution id
			37:  fixed(12),   // retrieval reference number
			38:  fixed(6),    // authorization id response
			39:  fixed(2),    // response code
			41:  fixed(8),    // terminal id
			42:  fixed(15),   // card acceptor id
			43:  fixed(40),   // card acceptor name/location
			49:  fixed(3),    // currency code
			70:  fixed(3),    // network management information code
			90:  fixed(42),   // original data elements
			102: llvar(28),   // account identification 1
			104: lllvar(100), // transaction description
		},
	}
}

func (p Profile) spec(field int) (FieldSpec, error) {
	spec, ok := p.Fields[field]
	if !ok {
		return FieldSpec{}, fmt.Errorf("%w: field %d has no specification in profile %s", ErrUnknownField, field, p.Name)
	}
	return spec, nil
}
