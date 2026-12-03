package iso8583

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// Message is a decoded ISO 8583 message. Fields carry raw ASCII values;
// sensitive fields are masked before any persistence or logging.
type Message struct {
	MTI    string
	Fields map[int]string
}

func NewMessage(mti string) *Message {
	return &Message{MTI: mti, Fields: map[int]string{}}
}

func (m *Message) Set(field int, value string) *Message {
	m.Fields[field] = value
	return m
}

func (m *Message) Get(field int) string {
	return m.Fields[field]
}

func (m *Message) Copy() *Message {
	clone := NewMessage(m.MTI)
	for field, value := range m.Fields {
		clone.Fields[field] = value
	}
	return clone
}

// bitmap renders the primary/secondary bitmap for fields 1..128.
func (m *Message) bitmap() ([]byte, error) {
	maxField := 0
	for field := range m.Fields {
		if field < 2 || field > 128 {
			return nil, fmt.Errorf("%w: field %d outside bitmap range", ErrInvalidMessage, field)
		}
		if field > maxField {
			maxField = field
		}
	}
	length := 8
	if maxField > 64 {
		length = 16
	}
	bitmap := make([]byte, length)
	if length == 16 {
		bitmap[0] |= 0x80
	}
	for field := range m.Fields {
		bitIndex := field - 1
		bitmap[bitIndex/8] |= 0x80 >> uint(bitIndex%8)
	}
	return bitmap, nil
}

// Encode serializes the message as MTI + bitmap + field bytes.
func (p Profile) Encode(m *Message) ([]byte, error) {
	if len(m.MTI) != 4 {
		return nil, fmt.Errorf("%w: MTI must be four digits", ErrInvalidMessage)
	}
	bitmap, err := m.bitmap()
	if err != nil {
		return nil, err
	}
	out := []byte(m.MTI)
	out = append(out, bitmap...)
	fields := sortedFields(m)
	for _, field := range fields {
		spec, err := p.spec(field)
		if err != nil {
			return nil, err
		}
		encoded, err := encodeField(spec, field, m.Fields[field])
		if err != nil {
			return nil, err
		}
		out = append(out, encoded...)
	}
	return out, nil
}

// Decode parses MTI + bitmap + fields, advancing strictly by the profile's
// length rules. Truncated or overlong input is malformed, never silently
// accepted.
func (p Profile) Decode(data []byte) (*Message, error) {
	if len(data) < 12 {
		return nil, fmt.Errorf("%w: shorter than MTI plus primary bitmap", ErrMalformed)
	}
	mti := string(data[:4])
	for _, r := range mti {
		if r < '0' || r > '9' {
			return nil, fmt.Errorf("%w: MTI must be numeric", ErrMalformed)
		}
	}
	bitmapLength := 8
	if data[4]&0x80 != 0 {
		bitmapLength = 16
	}
	if len(data) < 4+bitmapLength {
		return nil, fmt.Errorf("%w: truncated bitmap", ErrMalformed)
	}
	bitmap := data[4 : 4+bitmapLength]
	if bitmapLength == 16 {
		secondaryEmpty := true
		for _, b := range bitmap[8:] {
			if b != 0 {
				secondaryEmpty = false
				break
			}
		}
		if secondaryEmpty {
			// non-canonical encoding: the secondary bitmap indicator is only
			// legitimate when fields above 64 are actually present
			return nil, fmt.Errorf("%w: secondary bitmap present but empty", ErrMalformed)
		}
	}
	message := NewMessage(mti)
	offset := 4 + bitmapLength
	for bit := 1; bit < bitmapLength*8; bit++ {
		if bitmap[bit/8]&(0x80>>uint(bit%8)) == 0 {
			continue
		}
		field := bit + 1
		spec, err := p.spec(field)
		if err != nil {
			return nil, err
		}
		value, consumed, err := decodeField(spec, field, data[offset:])
		if err != nil {
			return nil, err
		}
		message.Fields[field] = value
		offset += consumed
	}
	if offset != len(data) {
		return nil, fmt.Errorf("%w: %d trailing bytes after fields", ErrMalformed, len(data)-offset)
	}
	return message, nil
}

func sortedFields(m *Message) []int {
	fields := make([]int, 0, len(m.Fields))
	for field := range m.Fields {
		fields = append(fields, field)
	}
	sort.Ints(fields)
	return fields
}

func encodeField(spec FieldSpec, field int, value string) ([]byte, error) {
	if spec.Encoding != EncodingASCII {
		return nil, fmt.Errorf("%w: field %d uses non-ASCII encoding not supported by this profile implementation", ErrInvalidMessage, field)
	}
	switch spec.Length {
	case LengthFixed:
		if len(value) != spec.MaxBytes {
			return nil, fmt.Errorf("%w: field %d must be exactly %d bytes, got %d", ErrInvalidMessage, field, spec.MaxBytes, len(value))
		}
		return []byte(value), nil
	case LengthLLVAR, LengthLLLVAR:
		if len(value) > spec.MaxBytes {
			return nil, fmt.Errorf("%w: field %d exceeds %d bytes", ErrInvalidMessage, field, spec.MaxBytes)
		}
		width := 2
		if spec.Length == LengthLLLVAR {
			width = 3
		}
		prefix := strconv.Itoa(len(value))
		for len(prefix) < width {
			prefix = "0" + prefix
		}
		return append([]byte(prefix), []byte(value)...), nil
	}
	return nil, fmt.Errorf("%w: field %d has unknown length encoding", ErrInvalidMessage, field)
}

func decodeField(spec FieldSpec, field int, data []byte) (string, int, error) {
	if spec.Encoding != EncodingASCII {
		return "", 0, fmt.Errorf("%w: field %d uses non-ASCII encoding not supported by this profile implementation", ErrMalformed, field)
	}
	length := spec.MaxBytes
	prefixBytes := 0
	switch spec.Length {
	case LengthFixed:
	case LengthLLVAR, LengthLLLVAR:
		width := 2
		if spec.Length == LengthLLLVAR {
			width = 3
		}
		if len(data) < width {
			return "", 0, fmt.Errorf("%w: field %d truncated length prefix", ErrMalformed, field)
		}
		prefix := string(data[:width])
		for _, digit := range prefix {
			if digit < '0' || digit > '9' {
				return "", 0, fmt.Errorf("%w: field %d non-numeric length prefix", ErrMalformed, field)
			}
		}
		parsed, err := strconv.Atoi(prefix)
		if err != nil {
			return "", 0, fmt.Errorf("%w: field %d non-numeric length prefix", ErrMalformed, field)
		}
		if parsed > spec.MaxBytes {
			return "", 0, fmt.Errorf("%w: field %d length %d exceeds maximum %d", ErrMalformed, field, parsed, spec.MaxBytes)
		}
		length = parsed
		prefixBytes = width
	}
	if len(data) < prefixBytes+length {
		return "", 0, fmt.Errorf("%w: field %d truncated value", ErrMalformed, field)
	}
	return string(data[prefixBytes : prefixBytes+length]), prefixBytes + length, nil
}

// MaskPAN returns the PCI-safe display form: first six and last four digits
// at most, everything else masked. PANs are never stored or logged in full.
func MaskPAN(pan string) string {
	if len(pan) < 10 {
		return strings.Repeat("*", len(pan))
	}
	return pan[:6] + strings.Repeat("*", len(pan)-10) + pan[len(pan)-4:]
}
