// Package idempotency is the shared idempotent-receipt primitive behind the
// Gateway's operation ledgers (docs/store.md, "Idempotent receipts").
//
// A ledger records the outcome of a command under a key together with an
// identity of the request (a digest, fingerprint or the fields that make two
// requests the same). Repeating the key with the same request replays the
// stored outcome; reusing the key for a different request is a conflict; a
// key with no receipt runs the command and records its outcome. When the
// write of a receipt has an unknown outcome, the writer reads the key back
// and accepts the stored receipt only if it is the one it tried to write.
//
// The package holds the decision and the reconciliation only. Each ledger
// keeps its own storage, keys, errors and receipt type, so adopting the
// primitive changes no table and no observable result.
package idempotency

import (
	"context"
	"errors"
)

// Decision is what an idempotent command does with the receipt stored under
// its key.
type Decision int

const (
	// Execute: no receipt exists; run the command and record its outcome.
	Execute Decision = iota
	// Replay: the receipt records the same request; return its outcome.
	Replay
	// Conflict: the key was used for a different request.
	Conflict
)

// Decide returns the decision for a key. found reports whether a receipt is
// stored under the key; sameRequest whether that receipt records the request
// now being made. sameRequest is ignored when found is false.
func Decide(found, sameRequest bool) Decision {
	switch {
	case !found:
		return Execute
	case sameRequest:
		return Replay
	default:
		return Conflict
	}
}

// Reconciliation resolves a receipt write whose outcome is unknown.
type Reconciliation[T any] struct {
	// Unknown reports whether a write error leaves the outcome unknown. Any
	// other error is final and returned unchanged.
	Unknown func(error) bool
	// Read reads back what is stored under the key the write used.
	Read func(context.Context) (T, bool, error)
	// Matches reports whether the stored receipt is the one being written.
	Matches func(stored T) bool
}

// Reconcile returns candidate when writeErr is nil. When writeErr leaves the
// outcome unknown, it reads the key back: a stored receipt that matches is
// returned with a nil error; a failed read joins both errors; otherwise, and
// for every other error, the zero value and writeErr are returned.
func Reconcile[T any](ctx context.Context, r Reconciliation[T], candidate T, writeErr error) (T, error) {
	var zero T
	if writeErr == nil {
		return candidate, nil
	}
	if r.Unknown == nil || !r.Unknown(writeErr) {
		return zero, writeErr
	}
	stored, found, err := r.Read(ctx)
	if err != nil {
		return zero, errors.Join(writeErr, err)
	}
	if found && r.Matches(stored) {
		return stored, nil
	}
	return zero, writeErr
}
