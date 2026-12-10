package idempotency

import (
	"context"
	"errors"
	"testing"
)

func TestDecide(t *testing.T) {
	for _, tc := range []struct {
		found, same bool
		want        Decision
	}{
		{false, false, Execute},
		{false, true, Execute},
		{true, true, Replay},
		{true, false, Conflict},
	} {
		if got := Decide(tc.found, tc.same); got != tc.want {
			t.Errorf("Decide(%v, %v) = %v, want %v", tc.found, tc.same, got, tc.want)
		}
	}
}

func TestReconcile(t *testing.T) {
	unknown := errors.New("unknown outcome")
	final := errors.New("rejected")
	readFailure := errors.New("read failed")
	reconciliation := func(stored string, found bool, readErr error) Reconciliation[string] {
		return Reconciliation[string]{
			Unknown: func(err error) bool { return errors.Is(err, unknown) },
			Read:    func(context.Context) (string, bool, error) { return stored, found, readErr },
			Matches: func(value string) bool { return value == "candidate" },
		}
	}
	ctx := t.Context()
	if got, err := Reconcile(ctx, reconciliation("", false, nil), "candidate", nil); err != nil || got != "candidate" {
		t.Fatalf("successful write = %q, %v", got, err)
	}
	if got, err := Reconcile(ctx, reconciliation("candidate", true, nil), "candidate", final); !errors.Is(err, final) || got != "" {
		t.Fatalf("final error = %q, %v", got, err)
	}
	if got, err := Reconcile(ctx, reconciliation("candidate", true, nil), "candidate", unknown); err != nil || got != "candidate" {
		t.Fatalf("matching receipt = %q, %v", got, err)
	}
	if got, err := Reconcile(ctx, reconciliation("other", true, nil), "candidate", unknown); !errors.Is(err, unknown) || got != "" {
		t.Fatalf("different receipt = %q, %v", got, err)
	}
	if got, err := Reconcile(ctx, reconciliation("", false, nil), "candidate", unknown); !errors.Is(err, unknown) || got != "" {
		t.Fatalf("missing receipt = %q, %v", got, err)
	}
	if got, err := Reconcile(ctx, reconciliation("", false, readFailure), "candidate", unknown); !errors.Is(err, unknown) || !errors.Is(err, readFailure) || got != "" {
		t.Fatalf("failed read = %q, %v", got, err)
	}
	if got, err := Reconcile(ctx, Reconciliation[string]{}, "candidate", unknown); !errors.Is(err, unknown) || got != "" {
		t.Fatalf("no unknown classifier = %q, %v", got, err)
	}
}
