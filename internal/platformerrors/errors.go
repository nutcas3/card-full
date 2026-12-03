// Package platformerrors implements error handling as architecture: errors
// carry their classification and operation path structurally, so context
// survives the journey from persistence to presentation without prose
// stacking, and every layer interprets rather than merely passes along.
//
// The contract:
//
//   - Persistence and domain layers return sentinel errors; callers classify
//     with errors.Is/As, never string matching.
//   - Crossing a layer boundary, errors are shaped with E(): the operation
//     name joins a bounded path, the kind is inherited or deliberately
//     translated, and the client meaning travels with the error.
//   - The presentation layer alone decides status codes, client-safe
//     messages, and what gets logged. Internal detail never leaks.
//
// Instead of "internal server error: failed to create user: user creation
// process encountered an unexpected failure: failed to query user: record
// not found", the error reads:
//
//	orders.Create > persistence.CreateUserOrder: record not found
//
// — every operation exactly once, root cause at the end, classification
// intact.
package platformerrors

import (
	"errors"
	"fmt"
	"strings"
)

type Kind int

const (
	KindInternal Kind = iota
	KindNotFound
	KindInvalid  // validation failures — the request is wrong
	KindConflict // state conflicts — the request is fine but cannot apply now
	KindUnauthenticated
	KindForbidden
	KindRateLimited
	KindUnavailable // upstream/provider failure — retry may succeed
)

func (k Kind) String() string {
	switch k {
	case KindNotFound:
		return "not_found"
	case KindInvalid:
		return "invalid"
	case KindConflict:
		return "conflict"
	case KindUnauthenticated:
		return "unauthenticated"
	case KindForbidden:
		return "forbidden"
	case KindRateLimited:
		return "rate_limited"
	case KindUnavailable:
		return "unavailable"
	}
	return "internal"
}

// Error is the structured error crossing layer boundaries. Op names the
// operation that shaped it; Kind is its architectural classification; Err is
// the cause — ideally a package sentinel so errors.Is keeps working.
type Error struct {
	Op   string
	Kind Kind
	Err  error
}

func (e *Error) Error() string {
	path := Ops(e)
	if len(path) == 0 {
		return e.Err.Error()
	}
	return joinOps(path) + ": " + rootCause(e).Error()
}

func (e *Error) Unwrap() error { return e.Err }

// E shapes err at a boundary: the operation joins the path, the kind is
// inherited if err already carries one — otherwise the sentinel registry
// classifies it, falling back to internal. Use EKind when the layer
// deliberately translates meaning rather than inheriting it.
func E(op string, err error) error {
	if err == nil {
		return nil
	}
	kind := KindOf(err)
	return &Error{Op: op, Kind: kind, Err: err}
}

// EKind shapes err with an explicit kind: the layer taking responsibility
// for interpreting what the failure means to its callers.
func EKind(op string, kind Kind, err error) error {
	if err == nil {
		return nil
	}
	return &Error{Op: op, Kind: kind, Err: err}
}

// KindOf classifies any error: the nearest Error in the chain wins, then the
// sentinel registry, then internal. Classification never scans messages.
func KindOf(err error) Kind {
	if shaped, ok := errors.AsType[*Error](err); ok {
		return shaped.Kind
	}
	for sentinel, entry := range registry {
		if errors.Is(err, sentinel) {
			return entry.kind
		}
	}
	return KindInternal
}

// Ops returns the operation path from outermost to innermost. Bounded by
// construction: each layer contributes exactly one entry, so paths stay
// short enough to read in a log line.
func Ops(err error) []string {
	var path []string
	for current := err; current != nil; {
		shaped, ok := current.(*Error)
		if !ok {
			break
		}
		path = append(path, shaped.Op)
		current = shaped.Err
	}
	return path
}

func joinOps(path []string) string {
	var out strings.Builder
	for index, op := range path {
		if index > 0 {
			out.WriteString(" > ")
		}
		out.WriteString(op)
	}
	return out.String()
}

// rootCause walks to the deepest error — the sentinel or low-level failure
// everything else was shaped around.
func rootCause(err error) error {
	for {
		unwrapped := errors.Unwrap(err)
		if unwrapped == nil {
			return err
		}
		err = unwrapped
	}
}

var registry = map[error]registration{}

type registration struct {
	kind Kind
	code string
}

// Register associates a package sentinel with its architectural kind and a
// stable machine code for clients. Domain packages register in init(): the
// package that owns the sentinel owns its meaning. Codes are part of the API
// contract — frontend calls to action depend on their stability.
func Register(sentinel error, kind Kind, clientCode string) {
	registry[sentinel] = registration{kind: kind, code: clientCode}
}

// classify resolves the registry entry for err, searching the wrap chain.
func classify(err error) (registration, bool) {
	for sentinel, entry := range registry {
		if errors.Is(err, sentinel) {
			return entry, true
		}
	}
	return registration{}, false
}

// ClientCode resolves the stable machine code for an error: the registered
// sentinel code when one exists, otherwise the kind's generic code.
func ClientCode(err error) string {
	if entry, ok := classify(err); ok && entry.code != "" {
		return entry.code
	}
	return KindOf(err).String()
}

// LogValue renders the full diagnostic form for server-side logs: op path,
// classification, and complete cause chain. Everything the client must not
// see lives here.
func LogValue(err error) string {
	if err == nil {
		return ""
	}
	return fmt.Sprintf("kind=%s ops=%q cause=%q", KindOf(err), joinOps(Ops(err)), rootCause(err).Error())
}
