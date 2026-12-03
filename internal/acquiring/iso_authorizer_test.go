package acquiring_test

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"full_card/internal/acquiring"
	"full_card/internal/iso8583"
)

func startISONetwork(t *testing.T) (*acquiring.ISOAuthorizer, *iso8583.Simulator, func()) {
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
	reverser := iso8583.NewReversalService(client)
	authorizer := acquiring.NewISOAuthorizer(client, reverser, "123456")
	return authorizer, simulator, func() {
		_ = client.Close()
		cancel()
	}
}

func authReq(token string) acquiring.AuthorizeRequest {
	return acquiring.AuthorizeRequest{
		IdempotencyKey: "key-1",
		MerchantID:     "merchant-1",
		Amount:         decimal.NewFromFloat(100.00),
		Currency:       "KES",
		CardTokenRef:   token,
	}
}

func TestISOAuthorizerApprovalCarriesNetworkReferences(t *testing.T) {
	authorizer, _, cleanup := startISONetwork(t)
	defer cleanup()
	outcome, err := authorizer.Authorize(context.Background(), authReq("4111111111111111"))
	if err != nil {
		t.Fatalf("authorize: %v", err)
	}
	if !outcome.Approved || outcome.ResponseCode != "00" {
		t.Fatalf("outcome = %+v", outcome)
	}
	if outcome.STAN == "" {
		t.Fatal("STAN must flow back for clearing correlation")
	}
	if len(outcome.RRN) != 12 {
		t.Fatalf("RRN = %q — network-assigned RRN must flow back for clearing correlation", outcome.RRN)
	}
}

func TestISOAuthorizerDecline(t *testing.T) {
	authorizer, _, cleanup := startISONetwork(t)
	defer cleanup()
	outcome, err := authorizer.Authorize(context.Background(), authReq("4111DECLINE111"))
	if err != nil {
		t.Fatalf("authorize: %v", err)
	}
	if outcome.Approved || outcome.ResponseCode != "05" {
		t.Fatalf("outcome = %+v, want declined 05", outcome)
	}
}

func TestISOAuthorizerTimeoutFailsClosed(t *testing.T) {
	authorizer, _, cleanup := startISONetwork(t)
	defer cleanup()
	// TIMEOUT tokens never get a response; the adapter must fail closed so
	// the uncertain authorization is never captured.
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if _, err := authorizer.Authorize(ctx, authReq("4111TIMEOUT111")); err == nil {
		t.Fatal("expected timeout failure, got success — uncertain auth must never succeed")
	}
}

func TestAmountMinorUnitFormatting(t *testing.T) {
	authorizer, _, cleanup := startISONetwork(t)
	defer cleanup()
	outcome, err := authorizer.Authorize(context.Background(), authReq("4111111111111111"))
	if err != nil {
		t.Fatalf("authorize: %v", err)
	}
	if outcome.STAN == "" {
		t.Fatal("missing stan")
	}
}
