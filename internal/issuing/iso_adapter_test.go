package issuing_test

import (
	"context"
	"net"
	"testing"
	"time"

	"full_card/internal/iso8583"
	"full_card/internal/issuing"
)

func startInboundSwitch(t *testing.T, f decisionFixture) (*iso8583.Client, func()) {
	t.Helper()
	profile := iso8583.DefaultProfile()
	handler := issuing.NewISOInboundHandler(f.decisions, f.programs)
	server := iso8583.NewServer(profile, handler.Handle)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	go func() { _ = server.Serve(ctx, listener) }()
	client := iso8583.NewClient(profile, listener.Addr().String(), 2*time.Second)
	return client, func() {
		_ = client.Close()
		cancel()
	}
}

func inboundAuth(stan, token, minorAmount string) *iso8583.Message {
	return iso8583.NewMessage("0200").
		Set(2, token).
		Set(3, "000000").
		Set(4, minorAmount).
		Set(7, "0702120000").
		Set(11, stan).
		Set(12, "120000").
		Set(13, "0702").
		Set(18, "5411").
		Set(22, "012").
		Set(25, "00").
		Set(37, "RRN"+stan+"000").
		Set(49, "404")
}

func TestInboundAuthorizationApprovesAndHolds(t *testing.T) {
	f := newDecisionFixture(t, approvedControls(), "1000.00")
	client, cleanup := startInboundSwitch(t, f)
	defer cleanup()
	// 100.00 KES in minor units
	response, err := client.Send(context.Background(), inboundAuth("000010", "tok_test_1", "000000010000"))
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	if response.MTI != "0210" {
		t.Fatalf("mti = %s, want 0210", response.MTI)
	}
	if response.Get(39) != "00" {
		t.Fatalf("response code = %s, want approved", response.Get(39))
	}
	if response.Get(38) == "" {
		t.Fatal("approval must carry authorization id")
	}
	available, err := f.ledger.AvailableBalance(context.Background(), f.account.ID)
	if err != nil {
		t.Fatalf("available: %v", err)
	}
	if available.String() != "900" {
		t.Fatalf("available = %s, want 900 — hold placed through the ISO path", available)
	}
}

func TestInboundUnknownCardIsDeclined14(t *testing.T) {
	f := newDecisionFixture(t, approvedControls(), "1000.00")
	client, cleanup := startInboundSwitch(t, f)
	defer cleanup()
	response, err := client.Send(context.Background(), inboundAuth("000011", "tok_unknown", "000000010000"))
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	if response.Get(39) != "14" {
		t.Fatalf("response code = %s, want 14 no card on file", response.Get(39))
	}
}

func TestInboundReversalReleasesHold(t *testing.T) {
	f := newDecisionFixture(t, approvedControls(), "1000.00")
	client, cleanup := startInboundSwitch(t, f)
	defer cleanup()
	original := inboundAuth("000012", "tok_test_1", "000000010000")
	response, err := client.Send(context.Background(), original)
	if err != nil {
		t.Fatalf("send auth: %v", err)
	}
	if response.Get(39) != "00" {
		t.Fatalf("auth response = %s", response.Get(39))
	}
	reversal := iso8583.ReversalFor(original, false)
	ack, err := client.Send(context.Background(), reversal)
	if err != nil {
		t.Fatalf("send reversal: %v", err)
	}
	if ack.MTI != "0410" || ack.Get(39) != "00" {
		t.Fatalf("reversal ack = %s/%s", ack.MTI, ack.Get(39))
	}
	available, err := f.ledger.AvailableBalance(context.Background(), f.account.ID)
	if err != nil {
		t.Fatalf("available: %v", err)
	}
	if available.String() != "1000" {
		t.Fatalf("available = %s, want 1000 — reversal released the hold", available)
	}
}
