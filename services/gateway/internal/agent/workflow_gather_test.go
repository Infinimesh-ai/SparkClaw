package agent

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/capability"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/modelrouter"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/policy"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/storetest"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub"
)

const (
	gatherTestWorkflow   app.WorkflowID = "test.gather"
	gatherTestCapability                = "test.lookup"
	gatherTestTool                      = "fixture.lookup"
	gatherTestRefKind                   = "lookup_result"
)

// gatherTestProfile declares one model-judged gathering node over a single
// read-only lookup capability. It changes nothing but the node declaration,
// as a G1+ Profile would.
type gatherTestProfile struct {
	finalization workflowprofile.FinalizationMode
	maxActions   int
	onExhausted  app.GatherExhaustion
}

func (gatherTestProfile) ID() app.WorkflowID           { return gatherTestWorkflow }
func (gatherTestProfile) Revision() int                { return 1 }
func (gatherTestProfile) Capability() app.CapabilityID { return app.CapabilityID(gatherTestWorkflow) }
func (gatherTestProfile) RoutingSemantics() workflowRoutingSemantics {
	return workflowRoutingSemantics{Variants: []workflowRoutingVariant{{
		Key: "read", ClarifyLabel: workflowClarifyLabel{ZH: "查询资料", EN: "Look something up"}, Route: workflowRouteTemplate{Operation: app.RouteOperationRead},
		EmbedTexts: []string{"look this up"}, TreeDescription: "Look facts up in the test index.",
	}}}
}
func (p gatherTestProfile) Finalization() workflowprofile.FinalizationMode { return p.finalization }
func (p gatherTestProfile) Resolve(route app.RouteDecision, sourceTurnID string) (app.IntentEnvelope, app.WorkflowPlan, error) {
	intent := workflowprofile.SingleObjectiveIntent(sourceTurnID, app.IntentDomainWeb, app.IntentOperation("read"), app.TargetRef{Kind: app.TargetKindNone}, app.DataScopePublic)
	nodeID := app.WorkflowNodeID("gather")
	onExhausted := p.onExhausted
	if onExhausted == "" {
		onExhausted = app.GatherExhaustedPartial
	}
	return intent, app.WorkflowPlan{SchemaVersion: 1, ProfileID: p.ID(), ProfileRevision: 1, InitialNodeIDs: []app.WorkflowNodeID{nodeID}, Completion: app.CompletionEvidence,
		Nodes: []app.WorkflowNode{{ID: nodeID, InitialStage: "gather",
			Goal:         app.NodeGoal{ObjectiveIDs: []string{"objective_1"}, Summary: "gather", Completion: app.CompletionEvidence},
			InitialScope: app.CapabilityScope{Requirements: []app.CapabilityRequirement{{Name: gatherTestCapability}}},
			AllowedRisks: []app.RiskLevel{app.RiskRead}, MaxAttempts: 1,
			Gather: &app.NodeGather{Judge: app.GatherJudgeModel, Capabilities: []string{gatherTestCapability},
				Floor: []app.GatherFloor{{RefKind: gatherTestRefKind, Min: 1, Capability: gatherTestCapability}}, MaxActions: p.maxActions, OnExhausted: onExhausted},
		}}}, nil
}
func (gatherTestProfile) Prepare(*app.WorkflowState) (workflowprofile.Preparation, error) {
	return workflowprofile.Preparation{}, nil
}
func (gatherTestProfile) Assess(_ *app.WorkflowState, outcome app.ToolOutcome) app.NodeAssessment {
	assessment := workflowprofile.BaseNodeAssessment(outcome)
	if outcome.Status != app.ToolCallStatusCompleted {
		assessment.Status, assessment.ReasonCode = app.AssessmentNeedsMoreEvidence, "lookup_failed"
		return assessment
	}
	// The structural rule alone would complete the node after one result;
	// the model judge keeps it open.
	assessment.Status = app.AssessmentComplete
	assessment.SelectedRefs = []app.ResourceRef{{Kind: gatherTestRefKind, Ref: outcome.ToolCallID, Provenance: "tool"}}
	return assessment
}
func (gatherTestProfile) StageContext(state *app.WorkflowState) workflowprofile.StageContext {
	return workflowprofile.StageContextForState(state, "lookup", "lookup_results", "public", "autonomous",
		"workflow_stage: gather. Look up what the request needs in the test index.")
}
func (gatherTestProfile) TransitionInstruction(app.ToolOutcome, app.NodeAssessment) string {
	return ""
}

type gatherTestHarness struct {
	runtime    Runtime
	store      *store.MemoryStore
	session    app.Session
	executions []string
}

func newGatherTestHarness(t *testing.T, profile workflowprofile.Profile, failing map[string]bool) *gatherTestHarness {
	t.Helper()
	cfg := agentTestConfig()
	cfg.Model.Fast.ContextTokens = 262144
	cfg.Model.Deep.ContextTokens = 262144
	st := store.NewMemoryStore()
	hub := toolhub.New(cfg, st)
	t.Cleanup(func() { _ = hub.Close() })
	harness := &gatherTestHarness{store: st, session: storetest.MustCreateSession(t, st, "Gather Workflow")}
	definition := app.ToolDefinition{
		Name: gatherTestTool, Description: "Look facts up in the test index.",
		InputSchema: map[string]any{"type": "object", "properties": map[string]any{
			"query": map[string]any{"type": "string"},
		}, "required": []any{"query"}, "additionalProperties": false},
		Risk: app.RiskRead, Idempotent: true, TimeoutMS: 1000, Sandbox: "remote", Audit: "always",
		Capabilities:   []app.CapabilityDescriptor{{Name: gatherTestCapability}},
		OutcomeAdapter: app.OutcomeAdapterGeneric,
		Directory:      app.ToolDirectoryMetadata{Summary: "Test index lookup.", WhenToUse: "Use in gather tests.", Effects: []app.ToolEffect{app.ToolEffectExternalRead}},
	}
	err := hub.ReplaceDynamicTools("fixture.gather", []toolhub.DynamicToolRegistration{{Definition: definition, RemoteName: "lookup",
		Execute: func(_ context.Context, args map[string]any, _, _ string) (toolhub.Result, error) {
			query, _ := args["query"].(string)
			harness.executions = append(harness.executions, query)
			if failing[query] {
				return toolhub.Result{}, errors.New("index unavailable")
			}
			return toolhub.Result{Output: map[string]any{"query": query, "facts": []any{"fact about " + query}}}, nil
		}}})
	if err != nil {
		t.Fatal(err)
	}
	workflow := app.WorkflowContractRef{ID: gatherTestWorkflow, Revision: 1}
	catalog, err := capability.NewCatalog("gather-test", []capability.Node{
		{ID: capability.RootID, Kind: capability.NodeBranch, Description: "root"},
		{ID: "test", ParentID: capability.RootID, Kind: capability.NodeBranch, Description: "test"},
		{ID: app.CapabilityID(gatherTestWorkflow), ParentID: "test", Kind: capability.NodeLeaf, Description: "lookup", Workflow: &workflow,
			Route: &capability.RouteContract{Operations: []app.RouteOperation{app.RouteOperationRead}, RequireQuery: true}},
	})
	if err != nil {
		t.Fatal(err)
	}
	runtime := NewRuntime(st, hub, policy.New(cfg), modelrouter.New(cfg), nil)
	runtime.capabilities = catalog
	runtime.profiles = newWorkflowProfileRegistry(profile).WithCapacity(workflowCapacityFromConfig(cfg))
	harness.runtime = runtime
	return harness
}

func (h *gatherTestHarness) run(t *testing.T, goal string) (workflowprofile.StageResult, app.AgentRun) {
	t.Helper()
	path, err := h.runtime.capabilities.PathTo(app.CapabilityID(gatherTestWorkflow))
	if err != nil {
		t.Fatal(err)
	}
	route := app.RouteDecision{SchemaVersion: app.RouteDecisionSchemaVersion, Status: app.RouteMatched, CatalogRevision: h.runtime.capabilities.Revision(),
		CapabilityPath: path, Confidence: 1, Slots: app.RouteSlots{Operation: app.RouteOperationRead, Query: goal}}
	run := app.AgentRun{ID: app.NewID("run"), SessionID: h.session.ID, StartedAt: time.Now().UTC()}
	dispatch, err := h.runtime.dispatchMatchedWorkflow(t.Context(), run, route, app.ReturnRoute{Mode: app.ReturnToSource}, app.NewID("turn"))
	if err != nil {
		t.Fatal(err)
	}
	execution := h.runtime.runWorkflow(t.Context(), h.session.ID, dispatch.Run, goal, dispatch.Profile, dispatch.Context, dispatch.Tools)
	stored, ok, err := h.runtime.store.GetRun(t.Context(), dispatch.Run.ID)
	if err != nil || !ok {
		t.Fatalf("load gather run: ok=%v err=%v", ok, err)
	}
	return execution, stored
}

func gatherTestNode(t *testing.T, run app.AgentRun) (app.WorkflowNode, app.WorkflowNodeState) {
	t.Helper()
	if run.Workflow == nil {
		t.Fatal("run has no workflow state")
	}
	node, ok := workflowprofile.PlanNode(run.Workflow.Plan, "gather")
	if !ok {
		t.Fatal("gather node missing from plan")
	}
	return node, run.Workflow.Nodes["gather"]
}

func gatherScriptGoal(goal string, steps ...string) string {
	return goal + "\nMOCK_GATHER_SCRIPT: " + strings.Join(steps, "; ")
}

func TestGatherLoopRunsSeveralCallsUntilJudgedSufficient(t *testing.T) {
	h := newGatherTestHarness(t, gatherTestProfile{finalization: workflowprofile.FinalizationModel, maxActions: 4}, nil)
	execution, run := h.run(t, gatherScriptGoal("look up alpha and beta",
		`call fixture.lookup {"query":"alpha"}`, `call fixture.lookup {"query":"beta"}`, "final sufficient"))
	node, state := gatherTestNode(t, run)
	if node.Gather.Caps[gatherTestCapability] != 4 || node.MaxAttempts < 4 {
		t.Fatalf("caps were not frozen from capacity: caps=%#v max_attempts=%d", node.Gather.Caps, node.MaxAttempts)
	}
	if strings.Join(h.executions, ",") != "alpha,beta" {
		t.Fatalf("the loop did not run both lookups: %#v", h.executions)
	}
	if run.Workflow.Status != app.WorkflowStatusSucceeded || state.Status != app.WorkflowNodeSucceeded {
		t.Fatalf("judged-sufficient node did not complete: workflow=%s node=%s", run.Workflow.Status, state.Status)
	}
	if state.Gather == nil || state.Gather.Verdict == nil || state.Gather.Verdict.Status != app.GatherSufficient || state.Gather.Calls[gatherTestCapability] != 2 {
		t.Fatalf("verdict or call count missing: %#v", state.Gather)
	}
	if run.Workflow.Ledger == nil || len(run.Workflow.Ledger.Entries) != 2 || run.Workflow.Ledger.Generation != 0 {
		t.Fatalf("ledger did not record the two reads: %#v", run.Workflow.Ledger)
	}
	if len(state.OutcomeRefs) != 2 {
		t.Fatalf("both results must stay as node evidence: %#v", state.OutcomeRefs)
	}
	if strings.TrimSpace(execution.FinalAnswer) == "" || strings.Contains(execution.FinalAnswer, "不完整") {
		t.Fatalf("sufficient run must answer without a gap statement: %q", execution.FinalAnswer)
	}
	if gap := workflowGatherGapStatement(run.Workflow, true); gap != "" {
		t.Fatalf("sufficient verdict produced a gap statement: %q", gap)
	}
}

func TestGatherLoopUnavailableWithoutEvidenceBlocks(t *testing.T) {
	h := newGatherTestHarness(t, gatherTestProfile{finalization: workflowprofile.FinalizationModel, maxActions: 4}, nil)
	_, run := h.run(t, gatherScriptGoal("find Li Lei's phone number", "final unavailable Li Lei's phone number"))
	_, state := gatherTestNode(t, run)
	if len(h.executions) != 0 {
		t.Fatalf("unavailable verdict ran a lookup: %#v", h.executions)
	}
	if run.Workflow.Status != app.WorkflowStatusBlocked || state.Status != app.WorkflowNodeBlocked {
		t.Fatalf("unavailable with no evidence must block: workflow=%s node=%s", run.Workflow.Status, state.Status)
	}
	if state.Gather == nil || state.Gather.Verdict == nil || strings.Join(state.Gather.Verdict.Missing, "") != "Li Lei's phone number" {
		t.Fatalf("verdict was not recorded: %#v", state.Gather)
	}
}

func TestGatherLoopRejectsRepeatedCallsAndEndsPartial(t *testing.T) {
	h := newGatherTestHarness(t, gatherTestProfile{finalization: workflowprofile.FinalizationModel, maxActions: 4}, nil)
	execution, run := h.run(t, gatherScriptGoal("look up alpha",
		`call fixture.lookup {"query":"alpha"}`, `call fixture.lookup {"query":" alpha "}`, `call fixture.lookup {"query":"alpha"}`, "final sufficient"))
	_, state := gatherTestNode(t, run)
	if strings.Join(h.executions, ",") != "alpha" {
		t.Fatalf("a repeated identical read ran again: %#v", h.executions)
	}
	if state.Gather == nil || state.Gather.Duplicates != gatherMaxDuplicates || state.Gather.Calls[gatherTestCapability] != 1 {
		t.Fatalf("duplicates were not counted outside the call budget: %#v", state.Gather)
	}
	verdict := state.Gather.Verdict
	if run.Workflow.Status != app.WorkflowStatusSucceeded || verdict == nil || verdict.Status != app.GatherPartial || verdict.Reason != app.GatherReasonDuplicates {
		t.Fatalf("two rejected duplicates must end the node as partial: workflow=%s verdict=%#v", run.Workflow.Status, verdict)
	}
	if !strings.Contains(execution.FinalAnswer, "partial evidence") {
		t.Fatalf("final synthesis did not receive the partial gather coverage: %q", execution.FinalAnswer)
	}
	rejected := 0
	for _, event := range storetest.MustListAudit(t, h.store, h.session.ID) {
		if event.Type == "workflow_gather.duplicate_rejected" {
			rejected++
		}
	}
	if rejected != gatherMaxDuplicates {
		t.Fatalf("duplicate rejections were not audited: %d", rejected)
	}
}

func TestGatherLoopExhaustedCapsFinalizeAsPartialWithGapStatement(t *testing.T) {
	h := newGatherTestHarness(t, gatherTestProfile{finalization: workflowprofile.FinalizationGrounded, maxActions: 2}, nil)
	execution, run := h.run(t, gatherScriptGoal("查一下 alpha、beta 和 gamma",
		`call fixture.lookup {"query":"alpha"}`, `call fixture.lookup {"query":"beta"}`, `call fixture.lookup {"query":"gamma"}`, "final sufficient"))
	_, state := gatherTestNode(t, run)
	if strings.Join(h.executions, ",") != "alpha,beta" {
		t.Fatalf("calls ran past the frozen cap: %#v", h.executions)
	}
	verdict := state.Gather.Verdict
	if run.Workflow.Status != app.WorkflowStatusSucceeded || verdict == nil || verdict.Status != app.GatherPartial || verdict.Reason != app.GatherReasonExhausted {
		t.Fatalf("exhausted caps must keep the evidence and finalize as partial: workflow=%s verdict=%#v", run.Workflow.Status, verdict)
	}
	if !strings.Contains(execution.GatherGap, "以上结果不完整：已达到本次取证上限") || strings.Contains(execution.FinalAnswer, "以上结果不完整") {
		t.Fatalf("typed finalization must carry the gap statement apart from the answer: answer=%q gap=%q", execution.FinalAnswer, execution.GatherGap)
	}
	if got := appendWorkflowGatherGap("渲染结果", execution.GatherGap); got != "渲染结果\n\n"+execution.GatherGap || appendWorkflowGatherGap(got, execution.GatherGap) != got {
		t.Fatalf("gap statement was not appended once after the rendered answer: %q", got)
	}
}

func TestGatherLoopExhaustedCapsBlockWhenDeclared(t *testing.T) {
	h := newGatherTestHarness(t, gatherTestProfile{finalization: workflowprofile.FinalizationModel, maxActions: 1, onExhausted: app.GatherExhaustedBlock}, nil)
	_, run := h.run(t, gatherScriptGoal("look up alpha and beta",
		`call fixture.lookup {"query":"alpha"}`, `call fixture.lookup {"query":"beta"}`))
	if len(h.executions) != 1 || run.Workflow.Status != app.WorkflowStatusBlocked {
		t.Fatalf("OnExhausted=block must block after the cap: executions=%#v workflow=%s", h.executions, run.Workflow.Status)
	}
}

func TestGatherLoopRetriesFailedCallOnce(t *testing.T) {
	h := newGatherTestHarness(t, gatherTestProfile{finalization: workflowprofile.FinalizationModel, maxActions: 4}, map[string]bool{"alpha": true})
	_, run := h.run(t, gatherScriptGoal("look up alpha",
		`call fixture.lookup {"query":"alpha"}`, `call fixture.lookup {"query":"alpha"}`, `call fixture.lookup {"query":"alpha"}`,
		`call fixture.lookup {"query":"beta"}`, "final partial alpha"))
	if strings.Join(h.executions, ",") != "alpha,alpha,beta" {
		t.Fatalf("a failed call must be retried exactly once: %#v", h.executions)
	}
	_, state := gatherTestNode(t, run)
	if state.Gather == nil || state.Gather.Duplicates != 1 || state.Gather.Verdict == nil || state.Gather.Verdict.Status != app.GatherPartial {
		t.Fatalf("third identical failed call must be a duplicate: %#v", state.Gather)
	}
}

func TestGatherLoopResumeKeepsLedgerAndCaps(t *testing.T) {
	h := newGatherTestHarness(t, gatherTestProfile{finalization: workflowprofile.FinalizationModel, maxActions: 4}, nil)
	_, run := h.run(t, gatherScriptGoal("look up alpha", `call fixture.lookup {"query":"alpha"}`, "final sufficient"))
	raw := fmt.Sprintf("%#v", run.Workflow.Ledger)
	stored, ok, err := h.store.GetRun(t.Context(), run.ID)
	if err != nil || !ok || fmt.Sprintf("%#v", stored.Workflow.Ledger) != raw {
		t.Fatalf("ledger did not persist with the run: %v", err)
	}
	if workflowPlanDigest(stored.Workflow.Plan) != stored.Workflow.PlanDigest {
		t.Fatal("frozen caps must be part of the digested plan")
	}
}

func TestValidateNodeGatherRules(t *testing.T) {
	base := func() app.WorkflowNode {
		return app.WorkflowNode{ID: "n", Goal: app.NodeGoal{Completion: app.CompletionEvidence},
			InitialScope: app.CapabilityScope{Requirements: []app.CapabilityRequirement{{Name: "c"}}},
			AllowedRisks: []app.RiskLevel{app.RiskRead}, MaxAttempts: 3,
			Gather: &app.NodeGather{Judge: app.GatherJudgeModel, Capabilities: []string{"c"}, Floor: []app.GatherFloor{{RefKind: "r", Min: 1, Capability: "c"}},
				Caps: map[string]int{"c": 3}, OnExhausted: app.GatherExhaustedPartial}}
	}
	if err := validateNodeGather(base()); err != nil {
		t.Fatalf("valid gather node rejected: %v", err)
	}
	cases := map[string]func(*app.WorkflowNode){
		"non-read risk":    func(n *app.WorkflowNode) { n.AllowedRisks = []app.RiskLevel{app.RiskRead, app.RiskDraft} },
		"no floor":         func(n *app.WorkflowNode) { n.Gather.Floor = nil },
		"floor capability": func(n *app.WorkflowNode) { n.Gather.Floor[0].Capability = "other" },
		"outside scope": func(n *app.WorkflowNode) {
			n.Gather.Capabilities = []string{"other"}
			n.Gather.Caps = map[string]int{"other": 1}
		},
		"cap above ceiling":   func(n *app.WorkflowNode) { n.Gather.Caps["c"] = app.GatherMaxActionsCeiling + 1 },
		"no frozen cap":       func(n *app.WorkflowNode) { n.Gather.Caps = nil },
		"attempts below caps": func(n *app.WorkflowNode) { n.MaxAttempts = 2 },
		"max actions ceiling": func(n *app.WorkflowNode) { n.Gather.MaxActions = app.GatherMaxActionsCeiling + 1 },
		"unknown judge":       func(n *app.WorkflowNode) { n.Gather.Judge = "vote" },
		"unknown exhaustion":  func(n *app.WorkflowNode) { n.Gather.OnExhausted = "retry" },
		"completion":          func(n *app.WorkflowNode) { n.Goal.Completion = app.CompletionModelAnswer },
		"floor alternative":   func(n *app.WorkflowNode) { n.Gather.Floor[0].Alternatives = []string{"other"} },
		"round without stage": func(n *app.WorkflowNode) {
			n.Gather.Round = &app.GatherRound{Scope: n.InitialScope}
		},
		"round with structural judge": func(n *app.WorkflowNode) {
			n.Gather.Judge = app.GatherJudgeStructural
			n.Gather.Round = &app.GatherRound{Stage: "s", Scope: n.InitialScope}
		},
		"round with frozen first": func(n *app.WorkflowNode) {
			n.Gather.FrozenFirst = true
			n.Gather.Round = &app.GatherRound{Stage: "s", Scope: n.InitialScope}
		},
	}
	for name, mutate := range cases {
		node := base()
		mutate(&node)
		if err := validateNodeGather(node); err == nil {
			t.Fatalf("%s: invalid gather node accepted", name)
		}
	}
	structural := base()
	structural.Gather.Judge, structural.Gather.Floor, structural.Gather.Caps = app.GatherJudgeStructural, nil, nil
	if err := validateNodeGather(structural); err != nil {
		t.Fatalf("a structural judge needs no floor or caps: %v", err)
	}
	// A capability reached only through a transition or the round scope is
	// inside the loop.
	later := base()
	later.InitialScope = app.CapabilityScope{Requirements: []app.CapabilityRequirement{{Name: "outline"}}}
	later.Transitions = []app.ScopeTransition{{ID: "t", Replace: &app.CapabilityScope{Requirements: []app.CapabilityRequirement{{Name: "c"}}}, MaxActivations: 1}}
	later.Gather.Round = &app.GatherRound{Stage: "s", Scope: app.CapabilityScope{Requirements: []app.CapabilityRequirement{{Name: "c"}}}}
	if err := validateNodeGather(later); err != nil {
		t.Fatalf("a capability of a later scope should be accepted: %v", err)
	}
}

func TestGatherRoundAssessmentReturnsToTheJudge(t *testing.T) {
	scope := app.CapabilityScope{Requirements: []app.CapabilityRequirement{{Name: "c"}}}
	node := app.WorkflowNode{ID: "n", InitialStage: "first", Gather: &app.NodeGather{Judge: app.GatherJudgeModel, Round: &app.GatherRound{Stage: "round", Scope: scope}}}
	state := &app.WorkflowState{Plan: app.WorkflowPlan{Nodes: []app.WorkflowNode{node}}}
	outcome := app.ToolOutcome{ID: "o", NodeID: "n"}
	inside := gatherAssessment(nil, state, outcome, app.NodeAssessment{Status: app.AssessmentNeedsMoreEvidence, ReasonCode: "profile_transition"})
	if inside.ReasonCode != "profile_transition" {
		t.Fatalf("inside a round the Profile's transitions apply: %#v", inside)
	}
	end := gatherAssessment(nil, state, outcome, app.NodeAssessment{Status: app.AssessmentComplete, ReasonCode: "read"})
	if end.Status != app.AssessmentNeedsMoreEvidence || end.ReasonCode != gatherRoundCompleteReason {
		t.Fatalf("a round's completion should return to the judge: %#v", end)
	}
	if proved := gatherAssessment(roundSufficientProfile{}, state, outcome, app.NodeAssessment{Status: app.AssessmentComplete}); proved.Status != app.AssessmentComplete {
		t.Fatalf("a round the Profile proves sufficient ends the node: %#v", proved)
	}
	nodeState := app.WorkflowNodeState{Stage: "deeper", CurrentScope: app.CapabilityScope{}}
	applyGatherRoundComplete(node, &nodeState)
	if nodeState.Stage != "round" || len(nodeState.CurrentScope.Requirements) != 1 || nodeState.Gather.Rounds != 1 || nodeState.ScopeRevision != 1 {
		t.Fatalf("the next round should start at the round stage: %#v", nodeState)
	}
}

type roundSufficientProfile struct{ workflowprofile.Profile }

func (roundSufficientProfile) GatherRoundSufficient(*app.WorkflowState, app.ToolOutcome) bool {
	return true
}

func TestRepeatedGatherNodeJudgesEachItem(t *testing.T) {
	node := app.WorkflowNode{ID: "n", InitialStage: "read", MaxAttempts: 4,
		Repeat: &app.NodeRepeat{Source: app.NodeRepeatRouteTargets, Capability: "c", Argument: "path", MaxItems: 4},
		Gather: &app.NodeGather{Judge: app.GatherJudgeModel, Capabilities: []string{"c"}, Floor: []app.GatherFloor{{RefKind: "r", Min: 1, Capability: "c"}}, Caps: map[string]int{"c": 2}, OnExhausted: app.GatherExhaustedPartial}}
	plan := app.WorkflowPlan{Nodes: []app.WorkflowNode{node}}
	run := app.AgentRun{Workflow: &app.WorkflowState{Plan: plan, PlanDigest: workflowPlanDigest(plan), Status: app.WorkflowStatusRunning, ActiveNodeIDs: []app.WorkflowNodeID{"n"},
		Nodes: map[app.WorkflowNodeID]app.WorkflowNodeState{"n": {Status: app.WorkflowNodeActive, Stage: "read",
			OutcomeRefs: []app.ResourceRef{{Kind: "r", Ref: "a"}},
			Gather:      &app.NodeGatherState{Calls: map[string]int{"c": 2}},
			Iteration:   &app.NodeIterationState{Items: []app.IterationItem{{Value: "a", Status: app.IterationItemPending}, {Value: "b", Status: app.IterationItemPending}}}}}}}
	if err := completeGatherNode(&run, "n", app.GatherVerdict{Status: app.GatherPartial, Missing: []string{"page 3"}, Reason: app.GatherReasonJudged}); err != nil {
		t.Fatal(err)
	}
	state := run.Workflow.Nodes["n"]
	if state.Status != app.WorkflowNodeActive || state.Iteration.Current != 1 || state.Iteration.Items[0].Status != app.IterationItemSucceeded {
		t.Fatalf("a verdict should end the item, not the node: %#v", state)
	}
	if len(state.Gather.Past) != 1 || state.Gather.Past[0].Item != "a" || state.Gather.Past[0].Calls != 2 || state.Gather.Calls != nil || state.Gather.Verdict != nil {
		t.Fatalf("the next item should gather under fresh caps: %#v", state.Gather)
	}
	// The second item has no evidence: unavailable fails it without a retry.
	if err := completeGatherNode(&run, "n", app.GatherVerdict{Status: app.GatherUnavailable, Reason: app.GatherReasonJudged}); err != nil {
		t.Fatal(err)
	}
	state = run.Workflow.Nodes["n"]
	if state.Iteration.Items[1].Status != app.IterationItemFailed || state.Status != app.WorkflowNodeSucceeded || run.Workflow.Status != app.WorkflowStatusSucceeded {
		t.Fatalf("an item without evidence should fail while the node keeps the other: %#v", state)
	}
	if gap := workflowGatherGapStatement(run.Workflow, false); !strings.Contains(gap, "page 3") {
		t.Fatalf("an earlier item's gap should reach the closing statement: %q", gap)
	}
}

func TestFreezeWorkflowGatherCapsDerivesFromCapacity(t *testing.T) {
	plan := func(actionBytes int) app.WorkflowPlan {
		gather := &app.NodeGather{Judge: app.GatherJudgeModel, Capabilities: []string{"fixed", "envelope"}, OnExhausted: app.GatherExhaustedPartial}
		if actionBytes > 0 {
			gather.ActionBytes = map[string]int{"fixed": actionBytes}
		}
		return app.WorkflowPlan{Nodes: []app.WorkflowNode{{ID: "n", MaxAttempts: 1, Gather: gather}}}
	}
	large := workflowprofile.Capacity{CompactionBytes: 200000, MaxObservationBytes: 300000, EnvelopeBytes: 24000}
	frozen := plan(40000)
	freezeWorkflowGatherCaps(&frozen, large)
	caps := frozen.Nodes[0].Gather.Caps
	if caps["fixed"] != 5 || caps["envelope"] != 12 || frozen.Nodes[0].MaxAttempts != 17 {
		t.Fatalf("caps were not derived from the window: %#v attempts=%d", caps, frozen.Nodes[0].MaxAttempts)
	}
	if frozen.Budget != nil {
		t.Fatalf("a plan within the default stage cap keeps Runtime's budget: %#v", frozen.Budget)
	}
	// Stages beyond the default raise the stage cap, never the operator's
	// tool-call budget; a repeated node sizes it per item.
	wide := plan(40000)
	wide.Nodes[0].Transitions = []app.ScopeTransition{{ID: "t", MaxActivations: 20}}
	freezeWorkflowGatherCaps(&wide, large)
	if wide.Budget == nil || wide.Budget.MaxToolCalls != 0 || wide.Budget.MaxStages != 17+gatherJudgeSteps+20 {
		t.Fatalf("plan stage cap was not sized for the derived calls: %#v", wide.Budget)
	}
	repeated := plan(40000)
	repeated.Nodes[0].Repeat = &app.NodeRepeat{MaxItems: 8}
	freezeWorkflowGatherCaps(&repeated, large)
	if repeated.Budget == nil || repeated.Budget.MaxStages != workflowprofile.MaxStageCap {
		t.Fatalf("a repeated gathering node must size its stages per item: %#v", repeated.Budget)
	}
	small := plan(40000)
	freezeWorkflowGatherCaps(&small, workflowprofile.Capacity{})
	if small.Nodes[0].Gather.Caps["fixed"] != 1 || small.Nodes[0].Gather.Caps["envelope"] != 1 {
		t.Fatalf("an unknown capacity must still allow one call: %#v", small.Nodes[0].Gather.Caps)
	}
	plain := app.WorkflowPlan{Nodes: []app.WorkflowNode{{ID: "n", MaxAttempts: 1}}}
	freezeWorkflowGatherCaps(&plain, large)
	if plain.Budget != nil {
		t.Fatal("a plan without gathering nodes must stay unchanged")
	}
}

func TestGatherStepSchemaAndParserEnforceFloor(t *testing.T) {
	visible := []app.ToolDefinition{{Name: gatherTestTool, InputSchema: map[string]any{"type": "object", "properties": map[string]any{}}}}
	statuses := func(floorMet bool) []any {
		variants := workflowGatherStepSchema(visible, workflowprofile.GatherStage{FloorMet: floorMet})["anyOf"].([]any)
		final := variants[len(variants)-1].(map[string]any)
		for _, property := range final["properties"].(modelrouter.OrderedProperties) {
			if property.Name == "status" {
				return property.Schema.(map[string]any)["enum"].([]any)
			}
		}
		t.Fatal("final variant has no status")
		return nil
	}
	if got := statuses(false); len(got) != 1 || got[0] != string(app.GatherUnavailable) {
		t.Fatalf("an unmet floor must allow only unavailable: %#v", got)
	}
	if got := statuses(true); len(got) != 3 {
		t.Fatalf("a met floor must allow every verdict: %#v", got)
	}
	if _, err := parseWorkflowGatherStepOutput(`{"type":"final","status":"sufficient","missing":[]}`, visible, workflowprofile.GatherStage{}); err == nil || !strings.Contains(err.Error(), "gather_floor_unmet") {
		t.Fatalf("sufficient before the floor must be rejected: %v", err)
	}
	long := strings.Repeat("长", gatherMaxMissingRunes+10)
	parsed, err := parseWorkflowGatherStepOutput(`{"type":"final","status":"partial","missing":["a","a"," b ","`+long+`","c","d","e","f","g","h","i"]}`, visible, workflowprofile.GatherStage{FloorMet: true})
	if err != nil || parsed.Final.Verdict == nil {
		t.Fatalf("partial verdict did not parse: %v", err)
	}
	missing := parsed.Final.Verdict.Missing
	if len(missing) != gatherMaxMissingItems || missing[1] != "b" || len([]rune(missing[2])) != gatherMaxMissingRunes {
		t.Fatalf("missing list was not trimmed and bounded: %#v", missing)
	}
	action, err := parseWorkflowGatherStepOutput(`{"type":"action","tool":"fixture.lookup","arguments":{},"reason":"r"}`, visible, workflowprofile.GatherStage{})
	if err != nil || action.Kind != "action" {
		t.Fatalf("an action must parse in a gathering stage: %v", err)
	}
}

func TestGatherLedgerDeduplicationAndGenerations(t *testing.T) {
	plan := app.WorkflowPlan{Nodes: []app.WorkflowNode{{ID: "n", MaxAttempts: 4,
		Gather: &app.NodeGather{Judge: app.GatherJudgeModel, Capabilities: []string{"c"}, Caps: map[string]int{"c": 4}}}}}
	state := &app.WorkflowState{Plan: plan, Nodes: map[app.WorkflowNodeID]app.WorkflowNodeState{"n": {Status: app.WorkflowNodeActive}}}
	definitions := func(name string) (app.ToolDefinition, bool) {
		if name == "write" {
			return app.ToolDefinition{Name: name, Risk: app.RiskReversible}, true
		}
		return app.ToolDefinition{Name: name, Risk: app.RiskRead, Idempotent: true}, true
	}
	read := func(id string, status app.ToolCallStatus) app.ToolCall {
		return app.ToolCall{ID: id, Tool: "lookup", Capability: "c", WorkflowNodeID: "n", Status: status, Arguments: map[string]any{"query": "alpha", "browser_mode": "hidden"}}
	}
	fingerprint := gatherFingerprint("lookup", map[string]any{"query": " alpha "})
	if fingerprint != gatherFingerprint("lookup", map[string]any{"query": "alpha", "reason": "again", "browser_mode": "visible"}) {
		t.Fatal("Runtime-owned arguments and whitespace must not change the fingerprint")
	}
	recordGatherLedger(state, []app.ToolCall{read("call_1", app.ToolCallStatusFailed)}, definitions, true)
	if _, duplicate := gatherLedgerDuplicate(state.Ledger, fingerprint); duplicate {
		t.Fatal("a failed call may be retried once")
	}
	recordGatherLedger(state, []app.ToolCall{read("call_2", app.ToolCallStatusFailed)}, definitions, true)
	if original, duplicate := gatherLedgerDuplicate(state.Ledger, fingerprint); !duplicate || original.CallID != "call_2" {
		t.Fatal("a failed call retried once must then be a duplicate")
	}
	recordGatherLedger(state, []app.ToolCall{{ID: "call_3", Tool: "write", Status: app.ToolCallStatusCompleted}}, definitions, true)
	if state.Ledger.Generation != 1 {
		t.Fatalf("a non-read call must advance the generation: %d", state.Ledger.Generation)
	}
	if _, duplicate := gatherLedgerDuplicate(state.Ledger, fingerprint); duplicate {
		t.Fatal("entries of an earlier generation must not match")
	}
	recordGatherLedger(state, []app.ToolCall{read("call_4", app.ToolCallStatusCompleted)}, definitions, true)
	if original, duplicate := gatherLedgerDuplicate(state.Ledger, fingerprint); !duplicate || original.CallID != "call_4" {
		t.Fatal("a completed read in the same generation must be a duplicate")
	}
	recordGatherLedger(state, []app.ToolCall{read("call_4", app.ToolCallStatusCompleted)}, definitions, true)
	if len(state.Ledger.Entries) != 4 || state.Nodes["n"].Gather.Calls["c"] != 3 {
		t.Fatalf("ledger must record each call once and count gathering calls: %#v %#v", state.Ledger.Entries, state.Nodes["n"].Gather)
	}
	if gatherDedupEligible(app.ToolDefinition{Risk: app.RiskRead, Idempotent: true, Volatile: true}) ||
		gatherDedupEligible(app.ToolDefinition{Risk: app.RiskRead}) || !gatherDedupEligible(app.ToolDefinition{Risk: app.RiskRead, Idempotent: true}) {
		t.Fatal("only idempotent non-volatile reads are deduplicated")
	}
	plain := &app.WorkflowState{Plan: app.WorkflowPlan{Nodes: []app.WorkflowNode{{ID: "n"}}}}
	if recordGatherLedger(plain, []app.ToolCall{read("call_5", app.ToolCallStatusCompleted)}, definitions, true) || plain.Ledger != nil {
		t.Fatal("a plan without gathering nodes must not gain a ledger")
	}
}

func TestWorkflowGatherGapStatement(t *testing.T) {
	state := func(verdict app.GatherVerdict) *app.WorkflowState {
		return &app.WorkflowState{
			Plan:  app.WorkflowPlan{Nodes: []app.WorkflowNode{{ID: "n", Gather: &app.NodeGather{}}}},
			Nodes: map[app.WorkflowNodeID]app.WorkflowNodeState{"n": {Gather: &app.NodeGatherState{Calls: map[string]int{"c": 2}, Verdict: &verdict}}},
		}
	}
	cases := []struct {
		verdict app.GatherVerdict
		chinese bool
		want    string
	}{
		{app.GatherVerdict{Status: app.GatherSufficient, Reason: app.GatherReasonJudged}, true, ""},
		{app.GatherVerdict{Status: app.GatherPartial, Reason: app.GatherReasonJudged, Missing: []string{"水渍险", "赔付上限"}}, true, "以上结果不完整；未获取：水渍险、赔付上限。"},
		{app.GatherVerdict{Status: app.GatherPartial, Reason: app.GatherReasonExhausted}, true, "以上结果不完整：已达到本次取证上限。"},
		{app.GatherVerdict{Status: app.GatherPartial, Reason: app.GatherReasonDuplicates}, false, "This result is incomplete: the gathering limit for this run was reached."},
		{app.GatherVerdict{Status: app.GatherUnavailable, Reason: app.GatherReasonJudged, Missing: []string{"phone number"}}, false, "This result is incomplete; not obtained: phone number."},
	}
	for _, c := range cases {
		if got := workflowGatherGapStatement(state(c.verdict), c.chinese); got != c.want {
			t.Fatalf("gap statement for %#v = %q, want %q", c.verdict, got, c.want)
		}
	}
	evidence := workflowGatherEvidence(state(app.GatherVerdict{Status: app.GatherPartial, Reason: app.GatherReasonExhausted, Missing: []string{"x"}}))
	if evidence != "runtime_coverage node=n gather_status=partial gather_reason=gather_limit_reached calls=2 missing=x" {
		t.Fatalf("synthesis evidence = %q", evidence)
	}
}

func TestGatherContractNamesTheFloorTools(t *testing.T) {
	node := app.WorkflowNode{Gather: &app.NodeGather{Floor: []app.GatherFloor{{RefKind: "passage", Min: 1, Capability: "document.read_range"}}}}
	floor := gatherStageFloor(node, []app.ToolDefinition{
		{Name: "document.search", Capabilities: []app.CapabilityDescriptor{{Name: "document.search"}}},
		{Name: "document.read_range", Capabilities: []app.CapabilityDescriptor{{Name: "document.read_range"}}},
	})
	contract := workflowGatherStepOutputContract(workflowprofile.GatherStage{Floor: floor})
	if !strings.Contains(contract, "Verdict floor: sufficient and partial need at least 1 completed call(s) of document.read_range") || strings.Contains(contract, "of document.search") {
		t.Fatalf("contract does not name what meets the floor:\n%s", contract)
	}
	if contract != workflowGatherStepOutputContract(workflowprofile.GatherStage{Floor: floor, FloorMet: true}) {
		t.Fatal("the contract must not change when the floor is met, so the step request stays prefix-stable")
	}
}

func TestGatherExhaustedToolsNamesCappedCapabilities(t *testing.T) {
	node := app.WorkflowNode{Gather: &app.NodeGather{Capabilities: []string{"read", "search"}, Caps: map[string]int{"read": 1, "search": 2}}}
	state := app.WorkflowNodeState{Gather: &app.NodeGatherState{Calls: map[string]int{"read": 1, "search": 1}}}
	visible := []app.ToolDefinition{
		{Name: "files.read", Capabilities: []app.CapabilityDescriptor{{Name: "read"}}},
		{Name: "files.search", Capabilities: []app.CapabilityDescriptor{{Name: "search"}}},
		{Name: "observation.read", Capabilities: []app.CapabilityDescriptor{{Name: "observation.read"}}},
	}
	if got := gatherExhaustedTools(node, state, visible); strings.Join(got, ",") != "files.read" {
		t.Fatalf("exhausted tools = %#v", got)
	}
	names := []string{}
	for _, definition := range gatherVisibleTools(node, state, visible) {
		names = append(names, definition.Name)
	}
	if strings.Join(names, ",") != "files.search,observation.read" {
		t.Fatalf("capped tool stayed visible or a support tool was hidden: %#v", names)
	}
}
