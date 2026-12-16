package agent

import (
	"strings"
	"testing"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/goal"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/storetest"
)

// askAboutGoal sends a main-chat request that names neither of two goals.
func askAboutGoal(t *testing.T, source app.MessageSourceContext) (Runtime, *fakeGoalBackend, goal.Doc, Result) {
	t.Helper()
	runtime, backend, session, _ := newGoalRuntime(t)
	g, _ := goal.NewGoal(goal.NewGoalInput{OwnerID: app.DefaultOwnerID, Kind: goal.KindPlan, Category: goal.CategorySport, Request: "跑步计划"}, time.Now())
	g.State = goal.StateActive
	running, err := backend.MemoryStore.ApplyGoalChange(t.Context(), app.DefaultOwnerID, goal.Change{Create: true, Goal: g})
	if err != nil {
		t.Fatal(err)
	}
	const request = "最近怎么样"
	route := runtime.MatchedRoute(app.CapabilityGoalManage, "test")
	route.Slots = app.RouteSlots{Operation: app.RouteOperationRead, Query: request}
	started := time.Now().UTC()
	storetest.MustAddMessage(t, backend.MemoryStore, app.Message{SessionID: session.ID, Role: "user", Content: request, CreatedAt: started})
	run := app.AgentRun{ID: app.NewID("run"), SessionID: session.ID, State: "running", StartedAt: started, MessageContext: &app.MessageRunContext{
		OwnerID: app.DefaultOwnerID, Authorization: app.MessageAuthorization{PrincipalID: app.DefaultOwnerID}, Source: source, Route: route,
	}}
	testSaveRun(backend.MemoryStore, run)
	result, err := runtime.runGoalFromMainChat(t.Context(), run, route, request, app.DefaultOwnerID, app.ReturnRoute{Mode: app.ReturnToSource}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return runtime, backend, running, result
}

func TestAmbiguousGoalIsChosenInAFormAndTheRunContinues(t *testing.T) {
	runtime, backend, running, asked := askAboutGoal(t, app.MessageSourceContext{Kind: app.MessageSourceWeb})
	if asked.Run.State != "approval_pending" || len(asked.Approvals) != 1 || len(asked.Approvals[0].InputForm.Entries[0].Fields[0].Options) != 2 ||
		asked.WorkflowResult.Status != app.WorkflowResultWaiting {
		t.Fatalf("no goal form: %+v", asked.Run)
	}
	result := answerOwnerForm(t, runtime, backend.MemoryStore, asked.Run, asked.Approvals[0], app.ApprovalInputValues{"goal": {"target": running.Goal.ID}})
	if result.Run.ID != asked.Run.ID || result.Run.State != "completed" || result.RouteDecision.Slots.TargetRef != running.Goal.ID || result.Message.Content == "" {
		t.Fatalf("run=%+v route=%+v", result.Run, result.RouteDecision)
	}
	if _, resumed, err := runtime.ResumeRunAfterApproval(t.Context(), asked.Run.SessionID, asked.Run.ID); err != nil || resumed {
		t.Fatalf("resumed twice: %v %v", resumed, err)
	}
}

func TestGoalEndedWhileAskingIsNotChanged(t *testing.T) {
	runtime, backend, running, asked := askAboutGoal(t, app.MessageSourceContext{Kind: app.MessageSourceWeb})
	if err := UpdateGoal(t.Context(), backend, app.DefaultOwnerID, running.Goal.ID, func(doc goal.Doc) (goal.Change, error) {
		change := goal.Base(doc, time.Now())
		change.Goal.State = goal.StateDone
		return change, nil
	}); err != nil {
		t.Fatal(err)
	}
	result := answerOwnerForm(t, runtime, backend.MemoryStore, asked.Run, asked.Approvals[0], app.ApprovalInputValues{"goal": {"target": running.Goal.ID}})
	if result.Run.State != "blocked" || !strings.Contains(result.Message.Content, "已经结束") {
		t.Fatalf("run=%+v", result.Run)
	}
}

func TestRejectedGoalChoiceEndsTheRun(t *testing.T) {
	runtime, backend, _, asked := askAboutGoal(t, app.MessageSourceContext{Kind: app.MessageSourceWeb})
	if _, err := backend.MemoryStore.ResolveApproval(t.Context(), asked.Approvals[0].ID, app.ApprovalStatusRejected, ""); err != nil {
		t.Fatal(err)
	}
	if err := runtime.CompleteRunIfApprovalsResolved(t.Context(), asked.Run.ID); err != nil {
		t.Fatal(err)
	}
	if stored, _ := testGetRun(backend.MemoryStore, asked.Run.ID); stored.State != "blocked" {
		t.Fatalf("state=%s", stored.State)
	}
}

func TestAmbiguousGoalStaysTextWithoutForms(t *testing.T) {
	for _, source := range []app.MessageSourceContext{{Kind: app.MessageSourceWeb, NoInputForms: true}, {Kind: app.MessageSourceThirdPartyDevice}} {
		_, _, _, result := askAboutGoal(t, source)
		if result.Run.State != "clarification_required" || len(result.Approvals) != 0 || !strings.Contains(result.Message.Content, "请带上目标名称再说一次") {
			t.Fatalf("%+v: %+v", source, result.Run)
		}
	}
}
