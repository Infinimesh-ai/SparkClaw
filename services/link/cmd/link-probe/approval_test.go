package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/Chiiz0/SparkClaw/services/link/contract"
)

type fakeRequester struct {
	approvals []contract.Approval
	resolved  []contract.ApprovalResolveParams
	lists     []contract.ApprovalListParams
}

func (f *fakeRequester) Request(_ context.Context, op string, params, out any) error {
	switch op {
	case contract.OpApprovalList:
		f.lists = append(f.lists, params.(contract.ApprovalListParams))
		*out.(*contract.ApprovalListResult) = contract.ApprovalListResult{Approvals: f.approvals}
	case contract.OpApprovalResolve:
		p := params.(contract.ApprovalResolveParams)
		f.resolved = append(f.resolved, p)
		status := map[string]string{approvalApprove: "approved", approvalReject: "rejected"}[p.Decision]
		raw, _ := json.Marshal(contract.ApprovalResolveResult{Approval: contract.Approval{ID: p.ApprovalID, Status: status}})
		return json.Unmarshal(raw, out)
	}
	return nil
}

func TestApprovalPendingReturnsByDefaultMode(t *testing.T) {
	c := &fakeRequester{approvals: []contract.Approval{
		{ID: "apr_1", RunID: "run_1", Title: "Edit notes.md", ToolName: "files.edit", Risk: "medium"},
		{ID: "apr_other", RunID: "run_other", Title: "Another run"},
	}}
	var out strings.Builder
	stop, err := approvalPending(t.Context(), c, approvalReturn, "s_1", "run_1", map[string]bool{}, &out)
	if err != nil || !stop {
		t.Fatalf("return mode should stop following the run: stop=%v err=%v", stop, err)
	}
	if len(c.lists) != 1 || c.lists[0].SessionID != "s_1" || !c.lists[0].Pending {
		t.Fatalf("pending approvals of the conversation should be listed once: %#v", c.lists)
	}
	if len(c.resolved) != 0 {
		t.Fatalf("return mode decided an approval: %#v", c.resolved)
	}
	text := out.String()
	if !strings.Contains(text, "approval pending apr_1: Edit notes.md (tool files.edit, risk medium)") || strings.Contains(text, "apr_other") {
		t.Fatalf("only this run's approval should be printed:\n%s", text)
	}
	if !strings.Contains(text, "run run_1 waits for approval") {
		t.Fatalf("the operator should be told why chat returned:\n%s", text)
	}
}

func TestApprovalPendingDecidesAndKeepsFollowing(t *testing.T) {
	for _, mode := range []string{approvalApprove, approvalReject} {
		c := &fakeRequester{approvals: []contract.Approval{{ID: "apr_1", RunID: "run_1", Title: "Edit notes.md"}}}
		var out strings.Builder
		seen := map[string]bool{}
		stop, err := approvalPending(t.Context(), c, mode, "s_1", "run_1", seen, &out)
		if err != nil || stop {
			t.Fatalf("%s mode should keep following the run: stop=%v err=%v", mode, stop, err)
		}
		if len(c.resolved) != 1 || c.resolved[0].ApprovalID != "apr_1" || c.resolved[0].Decision != mode || c.resolved[0].IdempotencyKey == "" {
			t.Fatalf("%s mode should decide the approval once with an idempotency key: %#v", mode, c.resolved)
		}
		// The backend may report approval_pending again before the decision lands.
		if _, err := approvalPending(t.Context(), c, mode, "s_1", "run_1", seen, &out); err != nil || len(c.resolved) != 1 {
			t.Fatalf("%s mode decided the same approval twice: %#v err=%v", mode, c.resolved, err)
		}
	}
}

func TestApprovalPendingWaitPrintsOnceAndKeepsFollowing(t *testing.T) {
	c := &fakeRequester{approvals: []contract.Approval{{ID: "apr_1", Title: "Edit notes.md"}}}
	var out strings.Builder
	seen := map[string]bool{}
	for range 2 {
		stop, err := approvalPending(t.Context(), c, approvalWait, "s_1", "run_1", seen, &out)
		if err != nil || stop {
			t.Fatalf("wait mode should keep following the run: stop=%v err=%v", stop, err)
		}
	}
	if strings.Count(out.String(), "approval pending apr_1") != 1 || len(c.resolved) != 0 {
		t.Fatalf("wait mode should print the approval once and decide nothing:\n%s", out.String())
	}
}

func TestApprovalModes(t *testing.T) {
	for _, mode := range []string{approvalReturn, approvalWait, approvalApprove, approvalReject} {
		if !validApprovalMode(mode) {
			t.Errorf("%q should be a valid -approval value", mode)
		}
	}
	if validApprovalMode("") || validApprovalMode("yes") {
		t.Error("unknown -approval values should be refused")
	}
}
