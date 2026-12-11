package agent

import (
	"strings"
	"testing"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolspec"
)

func iterationTestRun(repeat app.NodeRepeat, route app.RouteDecision) *app.AgentRun {
	node := app.WorkflowNode{
		ID: "items", InitialStage: "work",
		Goal:         app.NodeGoal{ObjectiveIDs: []string{"objective_1"}, Summary: "test", Completion: app.CompletionEvidence},
		InitialScope: app.CapabilityScope{Requirements: []app.CapabilityRequirement{{Name: "test.read"}}},
		ArgumentBindings: []app.ArgumentBinding{
			{Capability: "test.read", Argument: repeat.Argument, ResourceKind: "query", Source: app.ArgumentBindingRouteSlot, SourceKey: "target_ref"},
		},
		AllowedRisks: []app.RiskLevel{app.RiskRead}, MaxAttempts: 2, Repeat: &repeat,
	}
	plan := app.WorkflowPlan{SchemaVersion: 1, ProfileID: "test.iteration", ProfileRevision: 1, InitialNodeIDs: []app.WorkflowNodeID{"items"}, Nodes: []app.WorkflowNode{node}, Completion: app.CompletionEvidence}
	return &app.AgentRun{ID: "run", Workflow: newWorkflowState(route, app.ReturnRoute{}, app.IntentEnvelope{}, plan)}
}

func applyIterationOutcome(t *testing.T, run *app.AgentRun, id string, status app.AssessmentStatus, refs ...app.ResourceRef) bool {
	t.Helper()
	outcome := app.ToolOutcome{ID: "out_" + id, ToolCallID: "tc_" + id, NodeID: "items", Refs: refs}
	changed, err := applyWorkflowOutcome(run, outcome, app.NodeAssessment{OutcomeID: outcome.ID, NodeID: "items", Status: status, ReasonCode: string(status)})
	if err != nil {
		t.Fatalf("apply %s: %v", id, err)
	}
	return changed
}

func TestIterationFreezesRouteTargetsAndBindsCurrentItem(t *testing.T) {
	run := iterationTestRun(app.NodeRepeat{Source: app.NodeRepeatRouteTargets, Capability: "test.read", Argument: "location", MaxItems: 2},
		app.RouteDecision{Slots: app.RouteSlots{TargetRef: "北京", TargetRefs: []string{"北京", "上海", "广州"}}})
	state := run.Workflow.Nodes["items"]
	if state.Iteration == nil || len(state.Iteration.Items) != 2 || state.Iteration.Items[1].Value != "上海" {
		t.Fatalf("items should be frozen at activation and capped: %#v", state.Iteration)
	}
	node := run.Workflow.Plan.Nodes[0]
	binding := node.ArgumentBindings[0]
	if got := workflowBoundArgumentValues(binding, node, run.Workflow.Intent, run.Workflow.Route, state); len(got) != 1 || got[0] != "北京" {
		t.Fatalf("first item should be the only bound value, got %q", got)
	}
	if !workflowArgumentAllowed(binding, node, run.Workflow.Intent, run.Workflow.Route, state, map[string]any{"location": "北京"}) ||
		workflowArgumentAllowed(binding, node, run.Workflow.Intent, run.Workflow.Route, state, map[string]any{"location": "上海"}) {
		t.Fatal("only the current item may be passed")
	}
	revision := state.ScopeRevision
	if !applyIterationOutcome(t, run, "1", app.AssessmentComplete) {
		t.Fatal("completing the first item should restart the node for the next item")
	}
	state = run.Workflow.Nodes["items"]
	if state.Status != app.WorkflowNodeActive || state.Iteration.Current != 1 || state.ScopeRevision != revision+1 || state.Attempts != 0 {
		t.Fatalf("node should restart for item 2: %#v", state)
	}
	if got := workflowBoundArgumentValues(binding, node, run.Workflow.Intent, run.Workflow.Route, state); len(got) != 1 || got[0] != "上海" {
		t.Fatalf("second item should be bound next, got %q", got)
	}
	applyIterationOutcome(t, run, "2", app.AssessmentComplete)
	if run.Workflow.Status != app.WorkflowStatusSucceeded || run.Workflow.Nodes["items"].Status != app.WorkflowNodeSucceeded {
		t.Fatalf("coverage complete should finish the workflow: %#v", run.Workflow)
	}
	// A replayed outcome is not applied twice.
	if changed, err := applyWorkflowOutcome(run, app.ToolOutcome{ID: "out_2", NodeID: "items"}, app.NodeAssessment{Status: app.AssessmentComplete}); err == nil && changed {
		t.Fatal("replayed outcome changed state")
	}
}

func TestIterationRetriesThenMarksItemFailedAndContinues(t *testing.T) {
	run := iterationTestRun(app.NodeRepeat{Source: app.NodeRepeatRouteTargets, Capability: "test.read", Argument: "location", MaxItems: 3, MaxItemRetries: 1},
		app.RouteDecision{Slots: app.RouteSlots{TargetRef: "a", TargetRefs: []string{"a", "b"}}})
	applyIterationOutcome(t, run, "1", app.AssessmentBlocked)
	it := run.Workflow.Nodes["items"].Iteration
	if it.Current != 0 || it.Items[0].Status != app.IterationItemPending || it.Items[0].Attempts != 1 {
		t.Fatalf("first failure should retry the same item: %#v", it)
	}
	applyIterationOutcome(t, run, "2", app.AssessmentBlocked)
	if it.Items[0].Status != app.IterationItemFailed || it.Current != 1 {
		t.Fatalf("second failure should fail the item and move on: %#v", it)
	}
	applyIterationOutcome(t, run, "3", app.AssessmentComplete)
	if run.Workflow.Status != app.WorkflowStatusSucceeded {
		t.Fatalf("one succeeded item finishes the node: %#v", run.Workflow.Status)
	}
	evidence := workflowIterationEvidence(run.Workflow)
	if !strings.Contains(evidence, "items_total=2 succeeded=1 failed=1 pending=0") || !strings.Contains(evidence, "failed_items=a") {
		t.Fatalf("coverage evidence is wrong: %s", evidence)
	}
	if workflowIterationFailureNotice(run.Workflow, true) != "以下项目没有完成：a。其余结果见上。" {
		t.Fatalf("failure notice: %q", workflowIterationFailureNotice(run.Workflow, true))
	}
}

func TestIterationAllItemsFailedBlocksWorkflow(t *testing.T) {
	run := iterationTestRun(app.NodeRepeat{Source: app.NodeRepeatRouteTargets, Capability: "test.read", Argument: "location", MaxItems: 3},
		app.RouteDecision{Slots: app.RouteSlots{TargetRef: "a", TargetRefs: []string{"a", "b"}}})
	applyIterationOutcome(t, run, "1", app.AssessmentBlocked)
	applyIterationOutcome(t, run, "2", app.AssessmentBlocked)
	if run.Workflow.Status != app.WorkflowStatusBlocked || run.Workflow.Nodes["items"].Status != app.WorkflowNodeBlocked {
		t.Fatalf("no succeeded item should block: %#v", run.Workflow.Status)
	}
}

func TestIterationPagesByPersistedCursorAndAggregates(t *testing.T) {
	run := iterationTestRun(app.NodeRepeat{
		Source: app.NodeRepeatResultCursor, Capability: "test.read", Argument: "cursor", MaxItems: 5,
		Aggregates: []app.NodeRepeatAggregate{{Name: "matched", RefKind: "page_metrics", Attribute: "count", Op: app.NodeRepeatAggregateSum}},
	}, app.RouteDecision{})
	page := func(cursor, count string) []app.ResourceRef {
		refs := []app.ResourceRef{{Kind: "page_metrics", Ref: "m" + count + cursor, Provenance: "tc", Attributes: map[string]string{"count": count}}}
		if cursor != "" {
			refs = append(refs, app.ResourceRef{Kind: workflowprofile.PageCursorRefKind, Ref: cursor, Provenance: "tc", Attributes: map[string]string{"search": "alice", "cursor": "ignored"}})
		}
		return refs
	}
	if _, ok := workflowIterationDirectArguments(run.Workflow); ok {
		t.Fatal("the first page is chosen by the model step, not run directly")
	}
	digest := run.Workflow.Nodes["items"].Iteration.ItemsDigest
	applyIterationOutcome(t, run, "1", app.AssessmentComplete, page("c2", "10")...)
	it := run.Workflow.Nodes["items"].Iteration
	if len(it.Items) != 2 || it.Items[1].Value != "c2" || it.ItemsDigest == digest {
		t.Fatalf("the persisted cursor should add the next page and change the list digest: %#v", it)
	}
	args, ok := workflowIterationDirectArguments(run.Workflow)
	if !ok || args["cursor"] != "c2" || args["search"] != "alice" {
		t.Fatalf("later pages reuse the first page arguments with the bound cursor: %#v", args)
	}
	applyIterationOutcome(t, run, "2", app.AssessmentComplete, page("c3", "10")...)
	applyIterationOutcome(t, run, "3", app.AssessmentComplete, page("", "7")...)
	if run.Workflow.Status != app.WorkflowStatusSucceeded {
		t.Fatalf("last page without cursor finishes: %#v", run.Workflow.Status)
	}
	if got := run.Workflow.Nodes["items"].Iteration.Aggregates["matched"]; got != 27 {
		t.Fatalf("runtime sum = %v, want 27", got)
	}
	evidence := workflowIterationEvidence(run.Workflow)
	if !strings.Contains(evidence, "pages_total=3 succeeded=3") || !strings.Contains(evidence, "matched=27") {
		t.Fatalf("evidence: %s", evidence)
	}
}

func TestIterationCursorStopsAtMaxItems(t *testing.T) {
	run := iterationTestRun(app.NodeRepeat{Source: app.NodeRepeatResultCursor, Capability: "test.read", Argument: "cursor", MaxItems: 2}, app.RouteDecision{})
	cursor := func(value string) app.ResourceRef {
		return app.ResourceRef{Kind: workflowprofile.PageCursorRefKind, Ref: value, Provenance: "tc"}
	}
	applyIterationOutcome(t, run, "1", app.AssessmentComplete, cursor("c2"))
	applyIterationOutcome(t, run, "2", app.AssessmentComplete, cursor("c3"))
	if run.Workflow.Status != app.WorkflowStatusSucceeded || len(run.Workflow.Nodes["items"].Iteration.Items) != 2 {
		t.Fatalf("paging must stop at max items: %#v", run.Workflow.Nodes["items"].Iteration)
	}
	if !strings.Contains(workflowIterationEvidence(run.Workflow), "truncated_at_max_items=true") {
		t.Fatal("truncation must be reported to synthesis")
	}
}

func TestIterationApprovalCoversOnlyTheFrozenList(t *testing.T) {
	run := iterationTestRun(app.NodeRepeat{Source: app.NodeRepeatRouteTargets, Capability: "test.read", Argument: "location", MaxItems: 3},
		app.RouteDecision{Slots: app.RouteSlots{TargetRef: "a", TargetRefs: []string{"a", "b", "c"}}})
	if summary := workflowIterationApprovalSummary(run.Workflow, "items"); summary != "此确认覆盖以下 3 项，依次执行：a；b；c。" {
		t.Fatalf("approval summary should list every item: %q", summary)
	}
	state := run.Workflow.Nodes["items"]
	state.Iteration.Approval = &app.IterationApproval{ApprovalID: "ap_1", Tool: "test.tool", ItemsDigest: state.Iteration.ItemsDigest}
	approved := func(id string) bool { return id == "ap_1" }
	if !workflowIterationApprovalCovers(run.Workflow, "items", "test.tool", approved) {
		t.Fatal("approved grant should cover the frozen list")
	}
	if workflowIterationApprovalCovers(run.Workflow, "items", "other.tool", approved) ||
		workflowIterationApprovalCovers(run.Workflow, "items", "test.tool", func(string) bool { return false }) {
		t.Fatal("grant must match tool and approved status")
	}
	state.Iteration.Items = append(state.Iteration.Items, app.IterationItem{Value: "d", Status: app.IterationItemPending})
	state.Iteration.ItemsDigest = workflowIterationItemsDigest(state.Iteration.Items)
	if workflowIterationApprovalCovers(run.Workflow, "items", "test.tool", approved) {
		t.Fatal("a changed list needs a new approval")
	}
}

func TestIterationStageLimitScalesWithItems(t *testing.T) {
	run := iterationTestRun(app.NodeRepeat{Source: app.NodeRepeatRouteTargets, Capability: "test.read", Argument: "location", MaxItems: 5, MaxItemRetries: 1}, app.RouteDecision{})
	if got := workflowStageLimitForState(run.Workflow); got != 2*5*2 {
		t.Fatalf("stage limit = %d", got)
	}
	run.Workflow.Plan.Budget = &app.WorkflowBudget{MaxStages: 7}
	if got := workflowStageLimitForState(run.Workflow); got != 7 {
		t.Fatalf("profile budget should cap stages, got %d", got)
	}
}

func TestIterationDirectPageInvokesOnlyTheRepeatedTool(t *testing.T) {
	state := &app.WorkflowState{
		Plan: app.WorkflowPlan{Nodes: []app.WorkflowNode{{
			ID: "email_list", Repeat: &app.NodeRepeat{Source: app.NodeRepeatResultCursor, Capability: app.ToolCapabilityEmailList, Argument: "cursor"},
		}}},
		ActiveNodeIDs: []app.WorkflowNodeID{"email_list"},
	}
	visible := []app.ToolDefinition{
		{Name: toolspec.EmailList, Capabilities: []app.CapabilityDescriptor{{Name: app.ToolCapabilityEmailList}}},
		{Name: "observation.read", Capabilities: []app.CapabilityDescriptor{{Name: app.ToolCapabilityObservationRead}}},
	}
	tools := workflowIterationTools(state, visible)
	if len(tools) != 1 || tools[0].Name != toolspec.EmailList {
		t.Fatalf("a runtime-driven page must invoke only the repeated tool: %#v", tools)
	}
}
