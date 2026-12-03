package iso8583_test

import (
	"testing"

	"full_card/internal/iso8583"
)

// FuzzDecode hammers the decoder with arbitrary bytes: it must never panic
// and must reject anything not strictly well-formed. ISO endpoints are
// network-exposed, so the decoder is a security boundary.
func FuzzDecode(f *testing.F) {
	profile := iso8583.DefaultProfile()
	valid := iso8583.NewMessage("0200").Set(11, "000123").Set(4, "000000010000")
	encoded, err := profile.Encode(valid)
	if err != nil {
		f.Fatalf("encode seed: %v", err)
	}
	f.Add(encoded)
	f.Add([]byte("0200"))
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, data []byte) {
		message, err := profile.Decode(data)
		if err != nil {
			return
		}
		// anything accepted must round-trip exactly
		reencoded, err := profile.Encode(message)
		if err != nil {
			t.Fatalf("decoded message fails re-encode: %v", err)
		}
		if string(reencoded) != string(data) {
			t.Fatalf("round-trip mismatch: accepted input does not re-encode identically")
		}
	})
}

func TestFuzzDecodeSeeds(t *testing.T) {
	profile := iso8583.DefaultProfile()
	if _, err := profile.Decode([]byte("0200")); err == nil {
		t.Fatal("bare MTI must be rejected")
	}
}
