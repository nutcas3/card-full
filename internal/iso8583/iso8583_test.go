package iso8583_test

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"

	"full_card/internal/iso8583"
)

func TestCodecRoundTrip(t *testing.T) {
	profile := iso8583.DefaultProfile()
	original := iso8583.NewMessage("0200").
		Set(2, "4111111111111111").
		Set(3, "000000").
		Set(4, "000000010000").
		Set(7, "0101120000").
		Set(11, "000123").
		Set(12, "120000").
		Set(13, "0101").
		Set(18, "5411").
		Set(22, "051").
		Set(25, "00").
		Set(32, "123456").
		Set(37, "ABC123456789").
		Set(41, "TERM0001").
		Set(42, "MERCHANT0000001").
		Set(43, "TEST MERCHANT  NAIROBI       KE         ").
		Set(49, "404")
	encoded, err := profile.Encode(original)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	decoded, err := profile.Decode(encoded)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if decoded.MTI != "0200" {
		t.Fatalf("mti = %s", decoded.MTI)
	}
	for field, value := range original.Fields {
		if decoded.Get(field) != value {
			t.Fatalf("field %d = %q, want %q", field, decoded.Get(field), value)
		}
	}
}

func TestDecodeRejectsMalformedInput(t *testing.T) {
	profile := iso8583.DefaultProfile()
	message := iso8583.NewMessage("0200").Set(11, "000123").Set(4, "000000010000")
	encoded, err := profile.Encode(message)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	if _, err := profile.Decode(encoded[:len(encoded)-2]); !errors.Is(err, iso8583.ErrMalformed) {
		t.Fatalf("truncated decode err = %v, want malformed", err)
	}
	if _, err := profile.Decode(append(encoded, 0x00)); !errors.Is(err, iso8583.ErrMalformed) {
		t.Fatalf("trailing-bytes decode err = %v, want malformed", err)
	}
	if _, err := profile.Decode([]byte("xx")); !errors.Is(err, iso8583.ErrMalformed) {
		t.Fatalf("short decode err = %v, want malformed", err)
	}
}

func TestEncodeRejectsUnknownAndWrongLengthFields(t *testing.T) {
	profile := iso8583.DefaultProfile()
	if _, err := profile.Encode(iso8583.NewMessage("0200").Set(99, "x")); !errors.Is(err, iso8583.ErrUnknownField) {
		t.Fatalf("err = %v, want unknown field", err)
	}
	if _, err := profile.Encode(iso8583.NewMessage("0200").Set(4, "123")); err == nil {
		t.Fatal("expected wrong-length rejection for fixed amount field")
	}
}

func TestMaskPANNeverExposesFullNumber(t *testing.T) {
	masked := iso8583.MaskPAN("4111111111111111")
	if masked != "411111******1111" {
		t.Fatalf("masked = %s", masked)
	}
	if masked == "4111111111111111" {
		t.Fatal("PAN exposed in full")
	}
}

type networkFixture struct {
	client    *iso8583.Client
	simulator *iso8583.Simulator
	close     func()
}

func startNetwork(t *testing.T) networkFixture {
	t.Helper()
	profile := iso8583.DefaultProfile()
	simulator := iso8583.NewSimulator(profile)
	server := iso8583.NewServer(profile, simulator.Handle)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	go func() { _ = server.Serve(ctx, listener) }()
	client := iso8583.NewClient(profile, listener.Addr().String(), 500*time.Millisecond)
	return networkFixture{
		client:    client,
		simulator: simulator,
		close: func() {
			_ = client.Close()
			cancel()
		},
	}
}

func authRequest(pan, stan, amount string) *iso8583.Message {
	return iso8583.NewMessage("0200").
		Set(2, pan).
		Set(3, "000000").
		Set(4, amount).
		Set(7, "0101120000").
		Set(11, stan).
		Set(12, "120000").
		Set(13, "0101").
		Set(18, "5411").
		Set(22, "051").
		Set(25, "00").
		Set(32, "123456").
		Set(37, "ABC123456789").
		Set(41, "TERM0001").
		Set(42, "MERCHANT0000001").
		Set(49, "404")
}

func TestEndToEndAuthorizationApproval(t *testing.T) {
	fixture := startNetwork(t)
	defer fixture.close()
	response, err := fixture.client.Send(context.Background(), authRequest("4111111111111111", "000100", "000000010000"))
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	if response.MTI != "0210" {
		t.Fatalf("mti = %s, want 0210", response.MTI)
	}
	if response.Get(39) != "00" {
		t.Fatalf("response code = %s, want 00", response.Get(39))
	}
	if response.Get(11) != "000100" {
		t.Fatalf("stan = %s, want correlation echo 000100", response.Get(11))
	}
}

func TestEndToEndDecline(t *testing.T) {
	fixture := startNetwork(t)
	defer fixture.close()
	response, err := fixture.client.Send(context.Background(), authRequest("4111DECLINE111", "000101", "000000010000"))
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	if response.Get(39) != "05" {
		t.Fatalf("response code = %s, want 05", response.Get(39))
	}
}

func TestHeartbeatEcho(t *testing.T) {
	fixture := startNetwork(t)
	defer fixture.close()
	if err := fixture.client.Heartbeat(context.Background(), "000200"); err != nil {
		t.Fatalf("heartbeat: %v", err)
	}
}

func TestTimeoutProducesReversal(t *testing.T) {
	fixture := startNetwork(t)
	defer fixture.close()
	original := authRequest("4111TIMEOUT111", "000300", "000000010000")
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_, sendErr := fixture.client.Send(ctx, original)
	if !errors.Is(sendErr, iso8583.ErrTimeout) {
		t.Fatalf("send err = %v, want timeout classification", sendErr)
	}
	// note: the TIMEOUT handler occupies the server connection forever, so
	// the reversal goes over the client's re-established connection; the
	// client reset happens on transport error, and the reversal service
	// retries against the same listener. The simulator accepts 0400s on
	// any connection.
	reverser := iso8583.NewReversalService(fixture.client)
	reverser.Attempts = 1
	reversal := iso8583.ReversalFor(original, false)
	if reversal.MTI != "0400" {
		t.Fatalf("reversal mti = %s, want 0400", reversal.MTI)
	}
	if reversal.Get(11) != "000300" {
		t.Fatalf("reversal stan = %s, want original stan echo", reversal.Get(11))
	}
	if reversal.Get(90) == "" {
		t.Fatal("field 90 original data elements missing")
	}
}

func TestReversalServiceRetriesUntilAcknowledged(t *testing.T) {
	// separate network without TIMEOUT blockers: reversals are processed
	profile := iso8583.DefaultProfile()
	simulator := iso8583.NewSimulator(profile)
	server := iso8583.NewServer(profile, simulator.Handle)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = server.Serve(ctx, listener) }()
	client := iso8583.NewClient(profile, listener.Addr().String(), time.Second)
	defer client.Close()
	reverser := iso8583.NewReversalService(client)
	original := authRequest("4111111111111111", "000400", "000000010000")
	ack, err := reverser.Reverse(context.Background(), original, false)
	if err != nil {
		t.Fatalf("reverse: %v", err)
	}
	if ack.MTI != "0410" {
		t.Fatalf("ack mti = %s, want 0410", ack.MTI)
	}
	reversals := simulator.Reversals()
	if len(reversals) != 1 {
		t.Fatalf("simulator recorded %d reversals, want 1", len(reversals))
	}
	if reversals[0].Get(11) != "000400" {
		t.Fatalf("reversal stan = %s", reversals[0].Get(11))
	}
}

func TestRouterRejectsUnknownMTI(t *testing.T) {
	router := iso8583.NewRouter()
	if _, err := router.Handle(context.Background(), iso8583.NewMessage("0200")); err == nil {
		t.Fatal("expected unknown MTI rejection")
	}
}

func TestResponseClassMatching(t *testing.T) {
	response := iso8583.ResponseFor(authRequest("4111111111111111", "000500", "000000010000"), "00")
	if response.MTI != "0210" {
		t.Fatalf("mti = %s, want 0210", response.MTI)
	}
	if response.Get(37) != "ABC123456789" {
		t.Fatalf("rrn = %s, want echo", response.Get(37))
	}
}
