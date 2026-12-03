package stablecoin

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/shopspring/decimal"
)

// Simulator is a deterministic StablecoinProvider for tests and local
// development. Behavior controls: addresses containing "SANCTIONED" fail
// screening, amounts containing rejections fail at submission, and each
// Status poll advances confirmations by one so finality is reached after
// requiredConfirmations polls.
type Simulator struct {
	mu        sync.Mutex
	transfers map[string]*simulatedTransfer
	rate      decimal.Decimal
	fee       decimal.Decimal
	counter   int
}

type simulatedTransfer struct {
	reference     string
	chainHash     string
	confirmations int
	failed        bool
	failureReason string
	returned      bool
}

func NewSimulator() *Simulator {
	return &Simulator{
		transfers: map[string]*simulatedTransfer{},
		rate:      decimal.NewFromInt(1),
		fee:       decimal.NewFromFloat(0.5),
	}
}

func (s *Simulator) Quote(_ context.Context, req ConversionQuoteRequest) (ConversionQuote, error) {
	if !req.Amount.IsPositive() {
		return ConversionQuote{}, fmt.Errorf("quote amount must be positive")
	}
	s.mu.Lock()
	s.counter++
	reference := fmt.Sprintf("QUOTE-%06d", s.counter)
	s.mu.Unlock()
	return ConversionQuote{
		ProviderReference: reference,
		Rate:              s.rate,
		Fee:               s.fee,
		ExpiresAt:         time.Now().UTC().Add(5 * time.Minute),
	}, nil
}

func (s *Simulator) Transfer(_ context.Context, req TreasuryTransferRequest) (ProviderTransfer, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if req.IdempotencyKey == "" {
		return ProviderTransfer{}, fmt.Errorf("idempotency key required")
	}
	for _, transfer := range s.transfers {
		if strings.HasPrefix(transfer.reference, "TRF") && transfer.reference == req.IdempotencyKey {
			return ProviderTransfer{ProviderReference: transfer.reference, Accepted: true}, nil
		}
	}
	if strings.Contains(req.DestinationAddress, "REJECT") || strings.Contains(req.SourceAddress, "REJECT") {
		return ProviderTransfer{Accepted: false, FailureReason: "address rejected by provider compliance"}, nil
	}
	s.counter++
	reference := fmt.Sprintf("TRF-%06d", s.counter)
	s.transfers[reference] = &simulatedTransfer{
		reference: reference,
		chainHash: fmt.Sprintf("0x%x", sha256Sum(reference)),
	}
	return ProviderTransfer{ProviderReference: reference, Accepted: true}, nil
}

func (s *Simulator) Status(_ context.Context, providerReference string) (ProviderTransferStatus, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	transfer, ok := s.transfers[providerReference]
	if !ok {
		return ProviderTransferStatus{}, fmt.Errorf("unknown provider reference %s", providerReference)
	}
	if transfer.failed {
		return ProviderTransferStatus{ProviderReference: providerReference, Failed: true, FailureReason: transfer.failureReason}, nil
	}
	if transfer.returned {
		return ProviderTransferStatus{ProviderReference: providerReference, Returned: true, FailureReason: "transfer returned by network"}, nil
	}
	transfer.confirmations++
	return ProviderTransferStatus{
		ProviderReference:    providerReference,
		ChainTransactionHash: transfer.chainHash,
		Confirmations:        transfer.confirmations,
		Confirmed:            false,
	}, nil
}

func (s *Simulator) Screen(_ context.Context, address WalletAddress) (ScreeningResult, error) {
	if address.Address == "" {
		return ScreeningResult{}, fmt.Errorf("address required")
	}
	if strings.Contains(address.Address, "SANCTIONED") {
		return ScreeningResult{Passed: false, RiskLevel: "HIGH", Detail: "address matches sanctions screening list", ScreenedAt: time.Now().UTC()}, nil
	}
	return ScreeningResult{Passed: true, RiskLevel: "LOW", ScreenedAt: time.Now().UTC()}, nil
}

// FailTransfer forces a submitted transfer into failure for tests.
func (s *Simulator) FailTransfer(providerReference, reason string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if transfer, ok := s.transfers[providerReference]; ok {
		transfer.failed = true
		transfer.failureReason = reason
	}
}

// ReturnTransfer forces a submitted transfer into returned state for tests.
func (s *Simulator) ReturnTransfer(providerReference string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if transfer, ok := s.transfers[providerReference]; ok {
		transfer.returned = true
	}
}

func sha256Sum(value string) [32]byte {
	sum := [32]byte{}
	for index := range sum {
		if index < len(value) {
			sum[index] = value[index]
		} else {
			sum[index] = byte(len(value) + index)
		}
	}
	return sum
}
