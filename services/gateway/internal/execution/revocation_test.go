package execution

import (
	"errors"
	"testing"
)

func TestClientRevocationBlocksNewHostAdmissionButRetainsOriginalQuery(t *testing.T) {
	s, b := workbenchFixture(t)
	lease, _, err := s.BeginWorkbench(t.Context(), b)
	if err != nil {
		t.Fatal(err)
	}
	if err := lease.Finish("approval_pending", "message"); err != nil {
		t.Fatal(err)
	}
	if err := s.RevokeWorkbenchClient(b.ClientID); err != nil {
		t.Fatal(err)
	}
	if lease, status, err := s.BeginWorkbench(t.Context(), b); err != nil || lease != nil || status.State != "unknown" {
		t.Fatal("revocation lost original host query", status, err)
	}
	if lease, err := s.ContinueWorkbench(t.Context(), b); !errors.Is(err, ErrContinuationClosed) || lease != nil {
		t.Fatal("revoked host continuation admitted", err)
	}
	b.RequestID = newUUID()
	if lease, _, err := s.BeginWorkbench(t.Context(), b); !errors.Is(err, ErrExpired) || lease != nil {
		t.Fatal("revoked host admitted new request", err)
	}
	b.ClientID = "unrelated-client"
	lease, _, err = s.BeginWorkbench(t.Context(), b)
	if err != nil || lease == nil {
		t.Fatal("revocation affected another host client", err)
	}
	if err := lease.Finish("completed", "message"); err != nil {
		t.Fatal(err)
	}
}
