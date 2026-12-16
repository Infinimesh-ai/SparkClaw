package agent

import (
	"strings"
	"testing"

	documentworkflow "github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/documents"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

func resolveDocumentEditPlan(t *testing.T) (app.IntentEnvelope, app.WorkflowPlan) {
	t.Helper()
	intent, plan, err := (documentworkflow.EditProfile{}).Resolve(app.RouteDecision{
		Slots: app.RouteSlots{TargetRef: "report.docx"},
		Facts: map[string]string{"document_format": app.DocumentFormatDOCX, "output_path": "report-2.docx"},
	}, "turn")
	if err != nil {
		t.Fatal(err)
	}
	return intent, plan
}

// The edit node chooses its editor itself: the plan has no separate
// operation decision, and the edit scope materializes every editor.
func TestDocumentEditPlanChoosesTheEditorInTheEditStep(t *testing.T) {
	profile := documentworkflow.EditProfile{}
	intent, plan := resolveDocumentEditPlan(t)
	if err := validateWorkflowPlan(intent, profile, plan); err != nil {
		t.Fatal(err)
	}
	if plan.ProfileRevision != 8 || len(plan.Nodes) != 3 {
		t.Fatalf("document.edit r8 plan changed shape: %#v", plan)
	}
	edit, ok := workflowprofile.PlanNode(plan, "document_edit")
	if !ok || !edit.InitialScope.MaterializeAll || len(edit.DependsOn) != 1 || edit.DependsOn[0] != "document_locate_evidence" ||
		edit.Goal.Completion != app.CompletionEvidence {
		t.Fatalf("edit node does not materialize every editor after the locate read: %#v", edit)
	}
	if _, err := defaultWorkflowProfileRegistry().Get(app.WorkflowDocumentEdit, 7); err == nil {
		t.Fatal("a persisted document.edit r7 run still resolves a registered contract")
	}

	state := &app.WorkflowState{Plan: plan, ActiveNodeIDs: []app.WorkflowNodeID{"document_edit"}, Nodes: map[app.WorkflowNodeID]app.WorkflowNodeState{}}
	stage := profile.StageContext(state)
	if stage.UnsupportedReasonCode != documentworkflow.NoRegisteredEditorMatches || len(stage.Rules) == 0 ||
		!strings.Contains(strings.Join(stage.Rules, "\n"), "typed unsupported outcome") {
		t.Fatalf("edit stage lost its editor rules or unsupported outcome: %#v", stage)
	}
	state.ActiveNodeIDs = []app.WorkflowNodeID{"document_locate_evidence"}
	if stage := profile.StageContext(state); stage.UnsupportedReasonCode != "" || len(stage.Rules) != 0 {
		t.Fatalf("locate stage offered the edit step's outcome: %#v", stage)
	}
}

func TestWorkflowPlanRejectsInvalidDirectOnceNode(t *testing.T) {
	profile := documentworkflow.EditProfile{}
	intent, plan := resolveDocumentEditPlan(t)
	plan.Nodes[1].MaxAttempts = 2
	if err := validateWorkflowPlan(intent, profile, plan); err == nil || !strings.Contains(err.Error(), "direct-once") {
		t.Fatalf("retrying direct-once node was accepted: %v", err)
	}

	intent, plan = resolveDocumentEditPlan(t)
	plan.Nodes[1].InvocationMode = "unknown"
	if err := validateWorkflowPlan(intent, profile, plan); err == nil || !strings.Contains(err.Error(), "unsupported invocation mode") {
		t.Fatalf("unknown invocation mode was accepted: %v", err)
	}
}

// A stage that offers the typed unsupported outcome decodes it as one more
// strict variant and parses nothing looser.
func TestWorkflowStepUnsupportedOutcomeIsStrict(t *testing.T) {
	editor := app.ToolDefinition{Name: "docx.replace_paragraph", Capabilities: []app.CapabilityDescriptor{{Name: app.ToolCapabilityDocumentEdit}},
		InputSchema: map[string]any{"type": "object", "properties": map[string]any{"text": map[string]any{"type": "string"}}, "required": []any{"text"}}}
	stage := workflowprofile.StageContext{UnsupportedReasonCode: documentworkflow.NoRegisteredEditorMatches, ActionsOnly: true}

	wire, _ := wireSchema(t, workflowStepChatOptionsForStage([]app.ToolDefinition{editor}, stage).StrictJSONSchema.Schema)
	if !strings.Contains(wire, `"enum":["unsupported"]`) || strings.Contains(wire, `"answer"`) {
		t.Fatalf("actions-only grammar must offer the unsupported outcome and no free final: %s", wire)
	}
	stage.ActionsOnly = false
	wire, _ = wireSchema(t, workflowStepChatOptionsForStage([]app.ToolDefinition{editor}, stage).StrictJSONSchema.Schema)
	if !strings.Contains(wire, `"enum":["unsupported"]`) || !strings.Contains(wire, `"answer"`) {
		t.Fatalf("a stage with a final must keep it beside the unsupported outcome: %s", wire)
	}

	parsed, err := parseWorkflowStepOutputForStage(`{"type":"final","status":"unsupported"}`, []app.ToolDefinition{editor}, stage)
	if err != nil || parsed.Kind != "final" || !parsed.Final.Unsupported {
		t.Fatalf("typed unsupported outcome did not parse: %#v %v", parsed, err)
	}
	if _, err := parseWorkflowStepOutputForStage(`{"type":"final","status":"done"}`, []app.ToolDefinition{editor}, stage); err == nil {
		t.Fatal("a final with another status was accepted")
	}
	if parsed, err := parseWorkflowStepOutputForStage(`{"type":"final","status":"unsupported"}`, []app.ToolDefinition{editor}, workflowprofile.StageContext{}); err == nil && parsed.Final.Unsupported {
		t.Fatal("a stage without the unsupported outcome accepted it")
	}
	if contract := workflowStepOutputContractForStage(stage); !strings.Contains(contract, `{"type":"final","status":"unsupported"}`) {
		t.Fatalf("output contract does not describe the unsupported outcome: %s", contract)
	}
}

// PPTX evidence follows the editor the completed edit call used.
func TestPPTXSelectedOperationFollowsTheCompletedEditCall(t *testing.T) {
	profile := documentworkflow.EditProfile{}
	run := app.AgentRun{Workflow: &app.WorkflowState{Nodes: map[app.WorkflowNodeID]app.WorkflowNodeState{"document_edit": {}}}}
	if got := documentworkflow.PPTXSelectedOperation(run); got != "" {
		t.Fatalf("operation selected before any edit call: %q", got)
	}
	assessment := profile.Assess(run.Workflow, app.ToolOutcome{
		NodeID: "document_edit", Tool: "pptx.update_deck", ToolCallID: "call_1", Signals: []app.OutcomeSignal{app.OutcomeSignalEditCompleted},
	})
	if assessment.Status != app.AssessmentComplete {
		t.Fatalf("completed edit was not assessed complete: %#v", assessment)
	}
	run.Workflow.Nodes["document_edit"] = app.WorkflowNodeState{OutcomeRefs: assessment.SelectedRefs}
	if got := documentworkflow.PPTXSelectedOperation(run); got != "update_deck" {
		t.Fatalf("PPTX operation = %q, want update_deck", got)
	}
	if got := documentworkflow.PPTXOperationForTool("pptx.macro_run"); got != "" {
		t.Fatalf("unregistered PPTX operation resolved: %q", got)
	}
}

func countModelCalls(calls []app.ModelCall, operation, lane string) int {
	count := 0
	for _, call := range calls {
		if call.Operation == operation && call.Lane == lane {
			count++
		}
	}
	return count
}
