package agent

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	documentworkflow "github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/documents"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/storetest"
)

// document.read revision 13 gathers in rounds
// (docs/evidence-gathering-loop-design.md, G1).

func TestScopedDocumentReadGathersSecondRoundAfterJudgment(t *testing.T) {
	runtime, st, session, closeRuntime := newWorkflowE2ERuntime(t, nil)
	defer closeRuntime()
	body := "# Policy\n\nRefunds are accepted within 30 days.\n\n# Exceptions\n\nSale items cannot be refunded.\n"
	if err := os.WriteFile(filepath.Join(session.WorkspaceRoot, "policy.md"), []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	first := `call document.read_range {"all":true,"task_mode":"targeted","scope_extent":"selected_range","scope_reason":"The refund window."}`
	// The judge repeats the first round's call once; it is rejected as a
	// duplicate and the next step reads another scope.
	second := `call document.read_range {"all":true,"task_mode":"exhaustive","scope_extent":"selected_range","scope_reason":"Every exception."}`
	request := "Read policy.md and tell me the refund window and its exceptions"
	goal := request + "\nMOCK_GATHER_SCRIPT: unused; " + first + "; " + first + "; " + second + "; final sufficient"
	result := resumeDocumentReadForTest(t, runtime, st, session, request, goal)
	tools := []string{}
	for _, call := range testListToolCalls(st, session.ID) {
		if call.RunID == result.Run.ID {
			tools = append(tools, call.Tool)
		}
	}
	if strings.Join(tools, ",") != "document.outline,document.read_range,document.read_range" {
		t.Fatalf("two rounds should read two scopes once each: %v msg=%q", tools, result.Message.Content)
	}
	workflow := result.Run.Workflow
	if workflow == nil || workflow.Status != app.WorkflowStatusSucceeded || workflow.Plan.ProfileRevision != 13 {
		t.Fatalf("the round loop should succeed: %#v", workflow)
	}
	gather := workflow.Nodes[documentworkflow.DocumentReadNodeID].Gather
	if gather == nil || gather.Verdict == nil || gather.Verdict.Status != app.GatherSufficient || gather.Verdict.Reason != app.GatherReasonJudged || gather.Rounds != 2 || gather.Duplicates != 1 {
		t.Fatalf("the judge should end the loop after two rounds and one rejected repeat: %#v", gather)
	}
	if gather.Calls[app.ToolCapabilityDocumentReadRange] != 2 {
		t.Fatalf("only the loop's own reads count against the cap: %#v", gather.Calls)
	}
	var rounds []map[string]any
	if err := json.Unmarshal([]byte(workflow.Route.Facts[documentworkflow.DocumentReadFactPrefix+"rounds"]), &rounds); err != nil || len(rounds) != 2 || rounds[0]["task_mode"] != "targeted" || rounds[1]["task_mode"] != "exhaustive" || rounds[1]["scope_status"] != "complete" {
		t.Fatalf("each round should be archived with its own task mode: %v %v", rounds, err)
	}
	if workflow.Route.Facts[documentworkflow.DocumentReadFactPrefix+"task_mode"] != "" {
		t.Fatal("a new round must start without the previous round's frozen task mode")
	}
	projection := workflowprofile.FinalEvidenceProjection{Coverage: workflowprofile.EvidenceProjectionCoverage{Claim: workflowprofile.CoverageComplete}}
	documentworkflow.ApplyScopeToFinalProjection(result.Run, &projection)
	if projection.Coverage.Claim != workflowprofile.CoverageComplete || len(projection.Evidence) == 0 || !strings.Contains(projection.Evidence[0], `"rounds":[`) {
		t.Fatalf("completed rounds should finalize as complete scope: %#v", projection)
	}
}

func TestScopedDocumentReadWholeDocumentRoundEndsStructurally(t *testing.T) {
	runtime, st, session, closeRuntime := newWorkflowE2ERuntime(t, nil)
	defer closeRuntime()
	if err := os.WriteFile(filepath.Join(session.WorkspaceRoot, "short.md"), []byte("# Notice\n\nThe exception applies on Friday.\n"), 0600); err != nil {
		t.Fatal(err)
	}
	result, err := runtime.HandleMessage(t.Context(), session.ID, "Read short.md")
	if err != nil {
		t.Fatal(err)
	}
	steps := 0
	for _, event := range storetest.MustListAudit(t, st, session.ID) {
		if event.Type == "workflow_gather.verdict" {
			steps++
		}
	}
	gather := result.Run.Workflow.Nodes[documentworkflow.DocumentReadNodeID].Gather
	if gather == nil || gather.Verdict == nil || gather.Verdict.Status != app.GatherSufficient || gather.Verdict.Reason != app.GatherReasonStructural || gather.Rounds != 0 || steps != 0 {
		t.Fatalf("a completed whole-document round must end without a judgment: %#v steps=%d", gather, steps)
	}
	if lines := workflowGatherEvidence(result.Run.Workflow); lines != "" {
		t.Fatalf("a sufficient verdict adds no coverage lines to the synthesis prompt: %q", lines)
	}
}

func TestMultiDocumentReadKeepsOneVerdictPerFile(t *testing.T) {
	runtime, _, session, closeRuntime := newWorkflowE2ERuntime(t, nil)
	defer closeRuntime()
	for _, name := range []string{"a.md", "b.md"} {
		if err := os.WriteFile(filepath.Join(session.WorkspaceRoot, name), []byte("# "+name+"\n\nShort fact.\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	result, err := runtime.HandleMessage(t.Context(), session.ID, "Summarize a.md and b.md")
	if err != nil {
		t.Fatal(err)
	}
	gather := result.Run.Workflow.Nodes[documentworkflow.DocumentReadNodeID].Gather
	if result.Run.Workflow.Status != app.WorkflowStatusSucceeded || gather == nil || len(gather.Past) != 2 || gather.Verdict != nil {
		t.Fatalf("each file should keep its own verdict: %#v", gather)
	}
	for index, past := range gather.Past {
		if past.Item != []string{"a.md", "b.md"}[index] || past.Verdict.Reason != app.GatherReasonStructural {
			t.Fatalf("a whole direct read is sufficient structurally: %#v", gather.Past)
		}
	}
	if lines := workflowGatherEvidence(result.Run.Workflow); lines != "" {
		t.Fatalf("sufficient files add no coverage lines: %q", lines)
	}
	// Once one file is incomplete, every file's verdict is stated.
	gather.Past[1].Verdict = app.GatherVerdict{Status: app.GatherPartial, Reason: app.GatherReasonExhausted}
	if lines := workflowGatherEvidence(result.Run.Workflow); strings.Count(lines, "item=") != 2 || !strings.Contains(lines, "item=b.md gather_status=partial") {
		t.Fatalf("coverage lines should name each file: %q", lines)
	}
}

func TestRevision13PlanDeclaresRoundGathering(t *testing.T) {
	capacity := workflowprofile.Capacity{CompactionBytes: 114278, MaxObservationBytes: 228556, EnvelopeBytes: 57139}
	for _, test := range []struct {
		name   string
		route  app.RouteDecision
		stage  string
		repeat bool
	}{
		{"scoped", app.RouteDecision{Slots: app.RouteSlots{TargetRef: "a.md", TargetRefs: []string{"a.md"}}, Facts: map[string]string{"document_format": app.DocumentFormatText}}, documentworkflow.DocumentScopeStage, false},
		{"image", app.RouteDecision{Slots: app.RouteSlots{TargetRef: "a.png", TargetRefs: []string{"a.png"}}, Facts: map[string]string{"document_format": app.DocumentFormatImage}}, documentworkflow.DocumentRetrievalStage, false},
		{"several", app.RouteDecision{Slots: app.RouteSlots{TargetRef: "a.md", TargetRefs: []string{"a.md", "b.pdf"}}, Facts: map[string]string{"document_format": app.DocumentFormatText}}, documentworkflow.DocumentRetrievalStage, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, plan, err := (documentworkflow.ReadProfile{}).Resolve(test.route, "turn")
			if err != nil {
				t.Fatal(err)
			}
			freezeWorkflowGatherCaps(&plan, capacity)
			node := plan.Nodes[1]
			if node.Gather == nil || node.Gather.Round == nil || node.Gather.Round.Stage != test.stage || (node.Repeat != nil) != test.repeat {
				t.Fatalf("revision 13 node should gather in rounds: %#v", node)
			}
			if err := validateNodeGather(node); err != nil {
				t.Fatal(err)
			}
			caps := node.Gather.Caps
			if caps[app.ToolCapabilityDocumentSearch] != documentworkflow.DocumentGatherMaxActions || caps[app.ToolCapabilityDocumentReadRange] != 4 || caps[app.ToolCapabilityDocumentSummarize] != 4 {
				t.Fatalf("caps should follow the Qwen4 capacity: %#v", caps)
			}
		})
	}
}

func TestDocumentReadRoundArchiveResetsTheFrozenScope(t *testing.T) {
	state := &app.WorkflowState{
		Plan:  app.WorkflowPlan{ProfileID: app.WorkflowDocumentRead, ProfileRevision: 13},
		Route: app.RouteDecision{Facts: map[string]string{"document_format": app.DocumentFormatText}},
		Nodes: map[app.WorkflowNodeID]app.WorkflowNodeState{documentworkflow.DocumentReadNodeID: {Stage: documentworkflow.DocumentScopeStage}},
	}
	facts := state.Route.Facts
	facts[documentworkflow.DocumentReadFactPrefix+"task_mode"] = "targeted"
	facts[documentworkflow.DocumentReadFactPrefix+"scope_extent"] = "selected_range"
	facts[documentworkflow.DocumentReadFactPrefix+"scope_selector"] = `{"node_ids":["n1"]}`
	facts[documentworkflow.DocumentReadFactPrefix+"scope_status"] = "complete"
	facts[documentworkflow.DocumentReadFactPrefix+"source_sha256"] = "sha"
	outcome := app.ToolOutcome{NodeID: documentworkflow.DocumentReadNodeID}
	if (documentworkflow.ReadProfile{}).GatherRoundSufficient(state, outcome) {
		t.Fatal("a selected range does not prove the request answered")
	}
	if facts[documentworkflow.DocumentReadFactPrefix+"task_mode"] != "" || facts[documentworkflow.DocumentReadFactPrefix+"scope_selector"] != "" || facts[documentworkflow.DocumentReadFactPrefix+"source_sha256"] != "sha" || !strings.Contains(facts[documentworkflow.DocumentReadFactPrefix+"rounds"], `"node_ids":["n1"]`) {
		t.Fatalf("the round should be archived and its scope reset, keeping the source pin: %v", facts)
	}
	args, err := documentworkflow.BindScopedReadArguments(state, app.ToolCapabilityDocumentReadRange, map[string]any{"task_mode": "exhaustive", "scope_extent": "whole_document"})
	if err != nil || args["task_mode"] != "exhaustive" || args["all"] != true {
		t.Fatalf("the next round declares its own scope: %v %v", args, err)
	}
	facts[documentworkflow.DocumentReadFactPrefix+"scope_extent"] = "whole_document"
	if !(documentworkflow.ReadProfile{}).GatherRoundSufficient(state, outcome) {
		t.Fatal("a completed whole-document round is sufficient structurally")
	}
}

// resumeDocumentReadForTest routes the plain request, then runs its frozen
// revision 13 plan with a goal that carries a mock judge script.
func resumeDocumentReadForTest(t *testing.T, runtime Runtime, st *store.MemoryStore, session app.Session, request, goal string) Result {
	t.Helper()
	message, err := st.AddMessage(t.Context(), app.Message{ID: app.NewID("message"), SessionID: session.ID, Role: "user", Content: request, CreatedAt: time.Now().UTC()})
	if err != nil {
		t.Fatal(err)
	}
	route, err := runtime.routeIntentForTest(session.ID, message.ID, request, agentContextSnapshot{})
	if err != nil {
		t.Fatal(err)
	}
	profile := documentworkflow.ReadProfile{}
	intent, plan, err := profile.Resolve(route, message.ID)
	if err != nil {
		t.Fatal(err)
	}
	freezeWorkflowGatherCaps(&plan, runtime.profiles.capacity)
	workflow := newWorkflowState(route, app.ReturnRoute{Mode: app.ReturnToSource}, intent, plan)
	if err := prepareWorkflowState(profile, workflow); err != nil {
		t.Fatal(err)
	}
	run, err := st.SaveRun(t.Context(), app.AgentRun{ID: app.NewID("run"), SessionID: session.ID, State: "running", StartedAt: time.Now().UTC(), Workflow: workflow})
	if err != nil {
		t.Fatal(err)
	}
	result, handled, err := runtime.resumeMatchedWorkflow(t.Context(), run, goal, nil, "test.document_rounds")
	if err != nil || !handled {
		t.Fatalf("resume: %v %v", handled, err)
	}
	return result
}
