package approval

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
)

type fakeRuntime struct {
	executed  []string
	completed []string
	execErr   error
}

func (r *fakeRuntime) ExecuteApprovedToolCall(_ context.Context, approval app.Approval) (app.ToolCall, error) {
	if r.execErr != nil {
		return app.ToolCall{}, r.execErr
	}
	r.executed = append(r.executed, approval.ID)
	return app.ToolCall{ID: approval.ToolCallID, Status: app.ToolCallStatusCompletedAfterApproval}, nil
}

func (r *fakeRuntime) ResumeRunAfterApproval(context.Context, string, string) (agent.Result, bool, error) {
	return agent.Result{}, false, nil
}

func (r *fakeRuntime) CompleteRunIfApprovalsResolved(_ context.Context, runID string) error {
	r.completed = append(r.completed, runID)
	return nil
}

func inputForm() *app.ApprovalInputForm {
	return &app.ApprovalInputForm{SchemaVersion: 1, Entries: []app.ApprovalInputEntry{{
		ID: "entry_1", Label: "First",
		Fields: []app.ApprovalInputField{{Name: "unit", Label: "Unit", Type: app.ApprovalInputSelect, Required: true, Options: []app.ApprovalInputOption{{Value: "capsule", Label: "Capsules"}}}},
	}}}
}

var sequence int

type fixture struct {
	store   *store.MemoryStore
	runtime *fakeRuntime
	service *Service
}

func newFixture(t *testing.T) fixture {
	t.Helper()
	st := store.NewMemoryStore()
	runtime := &fakeRuntime{}
	return fixture{store: st, runtime: runtime, service: NewService(st, runtime)}
}

func (f fixture) pending(t *testing.T, mutate func(*app.Approval)) app.Approval {
	t.Helper()
	ctx := t.Context()
	session, err := f.store.CreateSession(ctx, "approval test")
	if err != nil {
		t.Fatal(err)
	}
	sequence++
	suffix := fmt.Sprintf("%d", sequence)
	run, err := f.store.SaveRun(ctx, app.AgentRun{ID: "run_" + suffix, SessionID: session.ID, State: "blocked", StartedAt: time.Now().UTC()})
	if err != nil {
		t.Fatal(err)
	}
	call, err := f.store.SaveToolCall(ctx, app.ToolCall{ID: "call_" + suffix, RunID: run.ID, SessionID: session.ID, Tool: "files.write", Status: app.ToolCallStatusApprovalPending})
	if err != nil {
		t.Fatal(err)
	}
	approval := app.Approval{ID: "approval_" + suffix, SessionID: session.ID, RunID: run.ID, ToolCallID: call.ID, Tool: "files.write", Status: app.ApprovalStatusPending}
	if mutate != nil {
		mutate(&approval)
	}
	saved, err := f.store.SaveApproval(ctx, approval)
	if err != nil {
		t.Fatal(err)
	}
	return saved
}

func TestDecideApprovesAndSettles(t *testing.T) {
	f := newFixture(t)
	approval := f.pending(t, nil)
	outcome, err := f.service.Decide(t.Context(), Decision{ApprovalID: approval.ID, Status: app.ApprovalStatusApproved, Note: "ok"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if outcome.Approval.Status != app.ApprovalStatusApproved || outcome.Call == nil {
		t.Fatalf("outcome = %+v", outcome)
	}
	if len(f.runtime.executed) != 1 || len(f.runtime.completed) != 1 {
		t.Fatalf("executed=%v completed=%v", f.runtime.executed, f.runtime.completed)
	}
}

func TestDecideRejectMarksToolCall(t *testing.T) {
	f := newFixture(t)
	approval := f.pending(t, nil)
	outcome, err := f.service.Decide(t.Context(), Decision{ApprovalID: approval.ID, Status: app.ApprovalStatusRejected, RejectReason: "rejected from test"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if outcome.Call == nil || outcome.Call.Status != app.ToolCallStatusRejected || outcome.Call.Error != "rejected from test" {
		t.Fatalf("call = %+v", outcome.Call)
	}
	if len(f.runtime.executed) != 0 || len(f.runtime.completed) != 1 {
		t.Fatalf("executed=%v completed=%v", f.runtime.executed, f.runtime.completed)
	}
}

// Chat channels cannot show an input form, so approving a form-bound
// approval from them is refused instead of skipping the form (E1).
func TestDecideRefusesInputFormFromEntriesWithoutForms(t *testing.T) {
	f := newFixture(t)
	approval := f.pending(t, func(a *app.Approval) {
		a.InputForm = inputForm()
	})
	_, err := f.service.Decide(t.Context(), Decision{ApprovalID: approval.ID, Status: app.ApprovalStatusApproved}, nil)
	if !errors.Is(err, ErrInputRequired) {
		t.Fatalf("err = %v, want ErrInputRequired", err)
	}
	if len(f.runtime.executed) != 0 {
		t.Fatal("form-bound approval executed without inputs")
	}
	current, _ := f.service.Load(t.Context(), approval.ID)
	if current.Status != app.ApprovalStatusPending {
		t.Fatalf("status = %s, want pending", current.Status)
	}
	// Rejecting needs no inputs.
	if _, err := f.service.Decide(t.Context(), Decision{ApprovalID: approval.ID, Status: app.ApprovalStatusRejected}, nil); err != nil {
		t.Fatal(err)
	}
}

func TestCheckInputsValidatesSubmission(t *testing.T) {
	f := newFixture(t)
	approval := f.pending(t, func(a *app.Approval) {
		a.InputForm = inputForm()
	})
	good := app.ApprovalInputSubmission{Digest: approval.InputFormDigest, SchemaVersion: app.ApprovalInputSchemaVersion, Inputs: app.ApprovalInputValues{"entry_1": {"unit": "capsule"}}}
	for _, test := range []struct {
		name  string
		input app.ApprovalInputSubmission
		check func(error) bool
	}{
		{"valid", good, func(err error) bool { return err == nil }},
		{"stale digest", app.ApprovalInputSubmission{Digest: "old", SchemaVersion: good.SchemaVersion, Inputs: good.Inputs}, func(err error) bool { return errors.Is(err, ErrInputChanged) }},
		{"bad value", app.ApprovalInputSubmission{Digest: good.Digest, SchemaVersion: good.SchemaVersion, Inputs: app.ApprovalInputValues{"entry_1": {"unit": "invented"}}}, func(err error) bool {
			var invalid *InvalidInputError
			return errors.As(err, &invalid)
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			err := f.service.CheckInputs(approval, Decision{Status: app.ApprovalStatusApproved, Input: test.input, CanSubmitInputs: true})
			if !test.check(err) {
				t.Fatalf("err = %v", err)
			}
		})
	}
}

func TestDecideRefusesResolvedHappyAndOutOfScopeApprovals(t *testing.T) {
	f := newFixture(t)
	happy := f.pending(t, func(a *app.Approval) { a.Source = app.ApprovalSourceHappyTeamPlan })
	if _, err := f.service.Decide(t.Context(), Decision{ApprovalID: happy.ID, Status: app.ApprovalStatusApproved}, nil); !errors.Is(err, ErrResolveOnHost) {
		t.Fatalf("happy err = %v", err)
	}
	plain := f.pending(t, nil)
	if _, err := f.service.Decide(t.Context(), Decision{ApprovalID: plain.ID, Status: app.ApprovalStatusApproved}, func(app.Approval) bool { return false }); !errors.Is(err, ErrNotFound) {
		t.Fatalf("scope err = %v", err)
	}
	if _, err := f.service.Decide(t.Context(), Decision{ApprovalID: plain.ID, Status: app.ApprovalStatusRejected}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := f.service.Decide(t.Context(), Decision{ApprovalID: plain.ID, Status: app.ApprovalStatusApproved}, nil); !errors.Is(err, ErrAlreadyResolved) {
		t.Fatalf("resolved err = %v", err)
	}
	if _, err := f.service.Decide(t.Context(), Decision{ApprovalID: "missing", Status: app.ApprovalStatusApproved}, nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing err = %v", err)
	}
}

func TestDecideReportsExecutionFailure(t *testing.T) {
	f := newFixture(t)
	f.runtime.execErr = errors.New("tool broke")
	approval := f.pending(t, nil)
	_, err := f.service.Decide(t.Context(), Decision{ApprovalID: approval.ID, Status: app.ApprovalStatusApproved}, nil)
	var executionErr *ExecutionError
	if !errors.As(err, &executionErr) || executionErr.Cause.Error() != "tool broke" {
		t.Fatalf("err = %v", err)
	}
}

func TestCheckMCPOperationRefusesFinishedOperation(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	approval := f.pending(t, nil)
	run, _, _ := f.store.GetRun(ctx, approval.RunID)
	run.MessageContext = &app.MessageRunContext{MCP: &app.MCPInvocationRef{OperationID: "op_missing"}}
	if _, err := f.store.SaveRun(ctx, run); err != nil {
		t.Fatal(err)
	}
	if err := f.service.CheckMCPOperation(ctx, approval); !errors.Is(err, ErrMCPUnavailable) {
		t.Fatalf("err = %v, want ErrMCPUnavailable", err)
	}
}
