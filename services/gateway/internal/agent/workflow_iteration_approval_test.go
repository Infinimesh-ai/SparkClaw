package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

// A mutating iteration asks for one owner approval that lists every frozen
// item; after approval the remaining items run without new approvals and a
// finished item is never executed again.
func TestIterationWholeListApprovalResumesWithoutReplay(t *testing.T) {
	runtime, st, session, closeRuntime := newWorkflowE2ERuntime(t, nil)
	defer closeRuntime()
	items := []string{"a.txt", "b.txt", "c.txt"}
	for _, name := range items {
		if err := os.WriteFile(filepath.Join(session.WorkspaceRoot, name), []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
	}
	definition := mustToolDefinition(t, runtime, "file.delete")
	capabilityName := definition.Capabilities[0].Name
	repeat := app.NodeRepeat{Source: app.NodeRepeatRouteTargets, Capability: capabilityName, Argument: "path", MaxItems: 5}
	plan := app.WorkflowPlan{
		SchemaVersion: 1, ProfileID: "test.iteration_mutation", ProfileRevision: 1, InitialNodeIDs: []app.WorkflowNodeID{"delete"}, Completion: app.CompletionEvidence,
		Nodes: []app.WorkflowNode{{
			ID: "delete", InitialStage: "delete",
			Goal:             app.NodeGoal{ObjectiveIDs: []string{"objective_1"}, Summary: "delete each file", Completion: app.CompletionEvidence},
			InitialScope:     app.CapabilityScope{Requirements: []app.CapabilityRequirement{{Name: capabilityName}}},
			ArgumentBindings: []app.ArgumentBinding{{Capability: capabilityName, Argument: "path", ResourceKind: "path", Source: app.ArgumentBindingRouteSlot, SourceKey: "target_ref"}},
			AllowedRisks:     []app.RiskLevel{app.RiskDangerous}, MaxAttempts: 1, Repeat: &repeat,
		}},
	}
	route := app.RouteDecision{Slots: app.RouteSlots{TargetRef: items[0], TargetRefs: items}}
	run := app.AgentRun{ID: app.NewID("run"), SessionID: session.ID, State: "executing", StartedAt: time.Now().UTC(), Workflow: newWorkflowState(route, app.ReturnRoute{}, app.IntentEnvelope{}, plan)}
	entry := directoryEntryID(definition, definition.Capabilities[0])
	materialize := func() {
		t.Helper()
		stored, _ := testGetRun(st, run.ID)
		if stored.Workflow != nil {
			run = stored
		}
		state := run.Workflow.Nodes["delete"]
		state.SelectedEntries = []app.ToolDirectoryEntryID{entry}
		run.Workflow.Nodes["delete"] = state
		saved, err := runtime.saveRun(t.Context(), run)
		if err != nil {
			t.Fatal(err)
		}
		run = saved
	}
	call := func() (app.ToolCall, *app.Approval) {
		t.Helper()
		materialize()
		state := run.Workflow.Nodes["delete"]
		result, approval, _, err := runtime.runToolPlan(t.Context(), session.ID, run.ID, toolPlan{
			Name: "file.delete", Args: map[string]any{}, WorkflowID: plan.ProfileID, WorkflowNodeID: "delete", ScopeRevision: state.ScopeRevision, Capability: capabilityName,
		})
		if err != nil {
			t.Fatal(err)
		}
		return result, approval
	}
	apply := func(result app.ToolCall) {
		t.Helper()
		stored, _ := testGetRun(st, run.ID)
		outcome, err := adaptWorkflowOutcome(definition, result)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := applyWorkflowOutcome(&stored, outcome, workflowprofile.TerminalGenericAssessment(outcome, "deleted", "delete_failed")); err != nil {
			t.Fatal(err)
		}
		saved, err := runtime.saveRun(t.Context(), stored)
		if err != nil {
			t.Fatal(err)
		}
		run = saved
	}

	first, approval := call()
	if approval == nil || first.Status != app.ToolCallStatusApprovalPending || first.Arguments["path"] != "a.txt" {
		t.Fatalf("the first item should wait for approval: %#v %#v", first, approval)
	}
	if !strings.Contains(approval.Summary, "此确认覆盖以下 3 项，依次执行：a.txt；b.txt；c.txt。") {
		t.Fatalf("approval should list the whole frozen list: %q", approval.Summary)
	}
	approved, err := st.ResolveApproval(t.Context(), approval.ID, app.ApprovalStatusApproved, "owner approved the whole list")
	if err != nil {
		t.Fatal(err)
	}
	executed, err := runtime.ExecuteApprovedToolCall(t.Context(), approved)
	if err != nil || !workflowprofile.ToolCallCompleted(executed) {
		t.Fatalf("approved first item: %#v %v", executed, err)
	}
	apply(executed)

	for _, want := range items[1:] {
		next, extra := call()
		if extra != nil || !workflowprofile.ToolCallCompleted(next) || next.Arguments["path"] != want {
			t.Fatalf("%s should run under the whole-list approval: %#v %#v", want, next, extra)
		}
		apply(next)
	}
	if run.Workflow.Status != app.WorkflowStatusSucceeded {
		t.Fatalf("all items done should finish: %#v", run.Workflow.Status)
	}
	paths := map[string]int{}
	for _, stored := range testListToolCalls(st, session.ID) {
		if stored.RunID == run.ID {
			paths[workflowprofile.StringValue(stored.Arguments["path"])]++
		}
	}
	for _, name := range items {
		if paths[name] != 1 {
			t.Fatalf("each item must execute exactly once: %#v", paths)
		}
		if _, err := os.Stat(filepath.Join(session.WorkspaceRoot, name)); !os.IsNotExist(err) {
			t.Fatalf("%s should be moved to trash: %v", name, err)
		}
	}
	approvals, _ := st.ListApprovals(t.Context(), "")
	count := 0
	for _, stored := range approvals {
		if stored.RunID == run.ID {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("one approval should cover the list, got %d", count)
	}
}
