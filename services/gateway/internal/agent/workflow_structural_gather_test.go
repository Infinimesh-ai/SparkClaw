package agent

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/storetest"
)

// structuralGatherTestProfile keeps a typed completion rule and only
// declares its node structurally judged, as the G4 Profiles do.
type structuralGatherTestProfile struct {
	gatherTestProfile
	completes bool
}

func (p structuralGatherTestProfile) Resolve(route app.RouteDecision, sourceTurnID string) (app.IntentEnvelope, app.WorkflowPlan, error) {
	intent, plan, err := p.gatherTestProfile.Resolve(route, sourceTurnID)
	plan.Nodes[0].Gather = nil
	plan.Nodes[0].MaxAttempts = 3
	scope := plan.Nodes[0].InitialScope
	plan.Nodes[0].Transitions = []app.ScopeTransition{{
		ID: "lookup_again", NextStage: "gather", Replace: &scope, MaxActivations: 2,
		On: app.TransitionPredicate{Assessments: []app.AssessmentStatus{app.AssessmentNeedsMoreEvidence}},
	}}
	return intent, plan, err
}

func (p structuralGatherTestProfile) Assess(_ *app.WorkflowState, outcome app.ToolOutcome) app.NodeAssessment {
	assessment := workflowprofile.BaseNodeAssessment(outcome)
	if outcome.Status == app.ToolCallStatusCompleted && p.completes {
		assessment.Status, assessment.ReasonCode = app.AssessmentComplete, "lookup_complete"
		assessment.SelectedRefs = []app.ResourceRef{{Kind: gatherTestRefKind, Ref: outcome.ToolCallID, Provenance: "tool"}}
		return assessment
	}
	assessment.Status, assessment.ReasonCode = app.AssessmentNeedsMoreEvidence, "lookup_incomplete"
	return assessment
}

func (structuralGatherTestProfile) StructuralGatherNodes() map[app.WorkflowNodeID][]string {
	return map[app.WorkflowNodeID][]string{"gather": {gatherTestCapability}, "absent": {gatherTestCapability}}
}

func structuralStepGoal(t *testing.T, goal, query string) string {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"type": "action", "tool": gatherTestTool, "arguments": map[string]any{"query": query}, "reason": "look it up"})
	if err != nil {
		t.Fatal(err)
	}
	return goal + "\nMOCK_STEP_RESPONSE: " + string(raw)
}

func TestStructuralGatherNodeCompletesAsBefore(t *testing.T) {
	h := newGatherTestHarness(t, structuralGatherTestProfile{gatherTestProfile: gatherTestProfile{finalization: workflowprofile.FinalizationModel}, completes: true}, nil)
	_, run := h.run(t, structuralStepGoal(t, "look up alpha", "alpha"))
	node, state := gatherTestNode(t, run)
	if node.Gather == nil || node.Gather.Judge != app.GatherJudgeStructural || strings.Join(node.Gather.Capabilities, ",") != gatherTestCapability {
		t.Fatalf("structural declaration was not applied: %#v", node.Gather)
	}
	if node.MaxAttempts != 3 || len(node.Gather.Caps) != 0 || run.Workflow.Plan.Budget != nil {
		t.Fatalf("a structural node must keep its attempts and budget: max_attempts=%d caps=%#v budget=%#v", node.MaxAttempts, node.Gather.Caps, run.Workflow.Plan.Budget)
	}
	if len(run.Workflow.Plan.Nodes) != 1 {
		t.Fatalf("a declaration for a node the plan lacks added a node: %#v", run.Workflow.Plan.Nodes)
	}
	if strings.Join(h.executions, ",") != "alpha" || run.Workflow.Status != app.WorkflowStatusSucceeded || state.Status != app.WorkflowNodeSucceeded {
		t.Fatalf("typed rule did not complete the node: executions=%#v workflow=%s node=%s", h.executions, run.Workflow.Status, state.Status)
	}
	if state.Gather == nil || state.Gather.Verdict == nil || state.Gather.Verdict.Status != app.GatherSufficient || state.Gather.Verdict.Reason != app.GatherReasonStructural || len(state.Gather.Calls) != 0 {
		t.Fatalf("structural completion must read as sufficient without counted calls: %#v", state.Gather)
	}
	if run.Workflow.Ledger == nil || len(run.Workflow.Ledger.Entries) != 1 {
		t.Fatalf("the read did not join the ledger: %#v", run.Workflow.Ledger)
	}
	if evidence, gap := workflowGatherEvidence(run.Workflow), workflowGatherGapStatement(run.Workflow, true); evidence != "" || gap != "" {
		t.Fatalf("a structural completion added coverage or a gap: evidence=%q gap=%q", evidence, gap)
	}
}

func TestStructuralGatherNodeRejectsRepeatedReads(t *testing.T) {
	h := newGatherTestHarness(t, structuralGatherTestProfile{gatherTestProfile: gatherTestProfile{finalization: workflowprofile.FinalizationModel}}, nil)
	_, run := h.run(t, structuralStepGoal(t, "look up alpha", "alpha"))
	_, state := gatherTestNode(t, run)
	if strings.Join(h.executions, ",") != "alpha" {
		t.Fatalf("a repeated identical read ran again: %#v", h.executions)
	}
	if state.Gather == nil || state.Gather.Duplicates < gatherMaxDuplicates {
		t.Fatalf("rejected repeats were not counted: %#v", state.Gather)
	}
	if state.Gather.Verdict != nil || state.Status == app.WorkflowNodeSucceeded || run.Workflow.Status == app.WorkflowStatusSucceeded {
		t.Fatalf("repeats must not complete a structural node: verdict=%#v node=%s workflow=%s", state.Gather.Verdict, state.Status, run.Workflow.Status)
	}
	rejected := 0
	for _, event := range storetest.MustListAudit(t, h.store, h.session.ID) {
		if event.Type == "workflow_gather.duplicate_rejected" {
			rejected++
		}
	}
	if rejected != state.Gather.Duplicates {
		t.Fatalf("audited rejections %d differ from counted %d", rejected, state.Gather.Duplicates)
	}
}

func TestValidateStructuralGatherRules(t *testing.T) {
	base := func() app.WorkflowNode {
		return app.WorkflowNode{ID: "n", Goal: app.NodeGoal{Completion: app.CompletionEvidence},
			InitialScope: app.CapabilityScope{Requirements: []app.CapabilityRequirement{{Name: "a.read"}, {Name: "a.write"}}},
			AllowedRisks: []app.RiskLevel{app.RiskRead, app.RiskReversible}, MaxAttempts: 1,
			Gather: &app.NodeGather{Judge: app.GatherJudgeStructural, Capabilities: []string{"a.read"}, OnExhausted: app.GatherExhaustedPartial}}
	}
	if err := validateNodeGather(base()); err != nil {
		t.Fatalf("a structural node keeps its own risks and attempts: %v", err)
	}
	for name, mutate := range map[string]func(*app.WorkflowNode){
		"floor": func(n *app.WorkflowNode) {
			n.Gather.Floor = []app.GatherFloor{{RefKind: "r", Min: 1, Capability: "a.read"}}
		},
		"caps":         func(n *app.WorkflowNode) { n.Gather.Caps = map[string]int{"a.read": 2} },
		"max actions":  func(n *app.WorkflowNode) { n.Gather.MaxActions = 2 },
		"round":        func(n *app.WorkflowNode) { n.Gather.Round = &app.GatherRound{Stage: "s"} },
		"frozen first": func(n *app.WorkflowNode) { n.Gather.FrozenFirst = true },
		"out of scope": func(n *app.WorkflowNode) { n.Gather.Capabilities = []string{"b.read"} },
		"duplicate":    func(n *app.WorkflowNode) { n.Gather.Capabilities = []string{"a.read", "a.read"} },
		"no evidence":  func(n *app.WorkflowNode) { n.Goal.Completion = app.CompletionDeterministic },
	} {
		node := base()
		mutate(&node)
		if err := validateNodeGather(node); err == nil {
			t.Fatalf("%s: invalid structural gather was accepted", name)
		}
	}
}

// Every structural declaration reaches a node of a resolved plan, and
// declaring it changes neither the node's attempts nor the plan's budget.
func TestStructuralGatherDeclarationsReachTheirNodes(t *testing.T) {
	registry := defaultWorkflowProfileRegistry().WithCapacity(workflowCapacityFromConfig(agentTestConfig()))
	facts := map[string]string{"path": "a.docx", "url": "https://example.com", "document_format": "docx"}
	for _, key := range []string{
		app.EmailRouteFactProvider, app.EmailRouteFactAccount, app.EmailRouteFactAccountHint, app.EmailRouteFactSettingVersion,
		app.EmailRouteFactBrowserCredentialGeneration, app.EmailRouteFactProbeRevision, app.EmailRouteFactReadScriptRevision,
		app.EmailRouteFactSendScriptRevision, app.EmailRouteFactValidatedAt, app.EmailRouteFactInvocationID,
	} {
		facts[key] = "fixture"
	}
	declaring := 0
	for _, profile := range registry.sortedProfiles() {
		declared, ok := profile.(workflowStructuralGatherProfile)
		if !ok {
			continue
		}
		declaring++
		reached := map[app.WorkflowNodeID]bool{}
		for _, variant := range profile.RoutingSemantics().Variants {
			route := app.RouteDecision{Status: app.RouteMatched, CapabilityPath: []app.CapabilityID{profile.Capability()}, Facts: facts,
				Slots: app.RouteSlots{Operation: variant.Route.Operation, Query: "q", TargetRef: "a.docx", TargetKind: "workspace_path", Location: "Paris"}}
			_, plain, err := profile.Resolve(route, "turn")
			if err != nil {
				continue
			}
			_, plan, _ := profile.Resolve(route, "turn")
			freezeWorkflowStructuralGathers(profile, &plan)
			freezeWorkflowGatherCaps(&plain, registry.capacity)
			freezeWorkflowGatherCaps(&plan, registry.capacity)
			if fmt.Sprint(plain.Budget) != fmt.Sprint(plan.Budget) {
				t.Fatalf("%s/%s: declaring structural nodes changed the budget", profile.ID(), variant.Key)
			}
			for index, node := range plan.Nodes {
				if err := validateNodeGather(node); err != nil {
					t.Fatalf("%s/%s: %v", profile.ID(), variant.Key, err)
				}
				if node.MaxAttempts != plain.Nodes[index].MaxAttempts {
					t.Fatalf("%s/%s node %s: attempts changed %d -> %d", profile.ID(), variant.Key, node.ID, plain.Nodes[index].MaxAttempts, node.MaxAttempts)
				}
				capabilities, isDeclared := declared.StructuralGatherNodes()[node.ID]
				if !isDeclared || plain.Nodes[index].Gather != nil {
					continue
				}
				if node.Gather == nil || node.Gather.Judge != app.GatherJudgeStructural || strings.Join(node.Gather.Capabilities, ",") != strings.Join(capabilities, ",") {
					t.Fatalf("%s/%s node %s: declaration %v did not reach the node scope: %#v", profile.ID(), variant.Key, node.ID, capabilities, node.Gather)
				}
				reached[node.ID] = true
			}
		}
		for nodeID := range declared.StructuralGatherNodes() {
			if !reached[nodeID] {
				t.Fatalf("%s: declared node %s never appears in a resolved plan", profile.ID(), nodeID)
			}
		}
	}
	if declaring != 11 {
		t.Fatalf("expected the 11 Section 5.2 Profiles to declare structural nodes, got %d", declaring)
	}
}
