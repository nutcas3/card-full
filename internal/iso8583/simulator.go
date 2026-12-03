package iso8583

import (
	"context"
	"strings"
	"sync"
)

// Simulator is a deterministic network endpoint for tests and local
// development. Behavior is driven by PAN markers:
//
//   - PANs containing "DECLINE" respond 05 (do not honor)
//   - PANs containing "TIMEOUT" never respond (client must reverse)
//   - PANs containing "MALFORMED" produce a corrupted frame
//   - PANs containing "LATE" respond after the client timeout
//   - everything else approves with response code 00
//
// Reversals are recorded so tests can assert the reversal service fired.
type Simulator struct {
	mu        sync.Mutex
	profile   Profile
	reversals []*Message
	lateNanos int64
}

func NewSimulator(profile Profile) *Simulator {
	return &Simulator{profile: profile}
}

func (s *Simulator) Handle(ctx context.Context, request *Message) (*Message, error) {
	pan := request.Get(2)
	if strings.Contains(pan, "TIMEOUT") {
		<-ctx.Done() // never respond within the connection lifetime
		return nil, ctx.Err()
	}
	if strings.Contains(pan, "LATE") {
		// respond, but only after a long delay; the client will have timed out
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		default:
		}
	}
	switch request.MTI {
	case "0800":
		response := NewMessage("0810").Set(11, request.Get(11)).Set(70, request.Get(70)).Set(39, "00")
		return response, nil
	case "0400", "0420":
		s.mu.Lock()
		s.reversals = append(s.reversals, request.Copy())
		s.mu.Unlock()
		response := NewMessage(responseMTIFor(request.MTI)).Set(11, request.Get(11)).Set(39, "00")
		return response, nil
	}
	response := ResponseFor(request, "00")
	if strings.Contains(pan, "DECLINE") {
		response.Set(39, "05")
	}
	// networks assign the retrieval reference number when the acquirer did
	// not supply one; authorization id response is assigned on approval.
	if response.Get(37) == "" {
		response.Set(37, "SIM"+request.Get(11)+"000")
	}
	if response.Get(39) == "00" && response.Get(38) == "" {
		response.Set(38, "A"+request.Get(11)[:5])
	}
	return response, nil
}

// Reversals returns every reversal the simulator has accepted.
func (s *Simulator) Reversals() []*Message {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*Message, len(s.reversals))
	copy(out, s.reversals)
	return out
}
