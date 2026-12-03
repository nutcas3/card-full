package iso8583

import (
	"context"
	"fmt"
)

// Router dispatches inbound messages by MTI to registered handlers. Unknown
// MTIs are rejected with no response rather than misrouted — silent
// acceptance would produce irreconcilable network state.
type Router struct {
	handlers map[string]Handler
}

func NewRouter() *Router {
	return &Router{handlers: map[string]Handler{}}
}

func (r *Router) Register(mti string, handler Handler) {
	r.handlers[mti] = handler
}

func (r *Router) Handle(ctx context.Context, request *Message) (*Message, error) {
	handler, ok := r.handlers[request.MTI]
	if !ok {
		return nil, fmt.Errorf("%w: no handler registered for MTI %s", ErrInvalidMessage, request.MTI)
	}
	return handler(ctx, request)
}

// ResponseFor builds the x3xx response class mirroring correlation fields.
func ResponseFor(request *Message, responseCode string) *Message {
	response := NewMessage(responseMTIFor(request.MTI))
	for _, field := range []int{3, 4, 7, 11, 12, 13, 18, 32, 37, 41, 42, 49} {
		if value := request.Get(field); value != "" {
			response.Set(field, value)
		}
	}
	response.Set(39, responseCode)
	return response
}

func responseMTIFor(mti string) string {
	if len(mti) != 4 {
		return mti
	}
	return mti[:2] + string(mti[2]+1) + string(mti[3])
}

// ReversalFor builds a 0400/0420 reversal mirroring the original request.
// Field 90 carries original data elements (MTI + STAN + transmission
// datetime + acquirer id) so the receiver can locate the transaction being
// reversed. 0400 is used when no response ever arrived; 0420 when a
// response arrived but could not be trusted (late, malformed, undecodable).
func ReversalFor(original *Message, advice bool) *Message {
	mti := "0400"
	if advice {
		mti = "0420"
	}
	reversal := NewMessage(mti)
	for _, field := range []int{2, 3, 4, 7, 11, 12, 13, 18, 22, 25, 32, 37, 41, 42, 49} {
		if value := original.Get(field); value != "" {
			reversal.Set(field, value)
		}
	}
	originalData := original.MTI + original.Get(11) + original.Get(7) + padLeft(original.Get(32), 11) + "00000000000"
	if len(originalData) > 42 {
		originalData = originalData[:42]
	}
	reversal.Set(90, padRight(originalData, 42))
	return reversal
}

func padLeft(value string, width int) string {
	for len(value) < width {
		value = "0" + value
	}
	return value
}

func padRight(value string, width int) string {
	for len(value) < width {
		value = value + "0"
	}
	return value
}
