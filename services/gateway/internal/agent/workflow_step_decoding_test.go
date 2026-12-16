package agent

import (
	"strings"
	"testing"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

// A stage that would refuse a final while its required tool is visible is
// decoded without the final variant; other stages keep it.
func TestWorkflowStepDecodingStageDropsTheFinalOnlyWhenRuntimeWouldRefuseIt(t *testing.T) {
	read := app.ToolDefinition{Name: "files.read", Capabilities: []app.CapabilityDescriptor{{Name: "file.read"}}}
	support := app.ToolDefinition{Name: "files.stat", Capabilities: []app.CapabilityDescriptor{{Name: "file.stat"}}}
	run := app.AgentRun{Workflow: &app.WorkflowState{Nodes: map[app.WorkflowNodeID]app.WorkflowNodeState{
		"read": {CurrentScope: app.CapabilityScope{Requirements: []app.CapabilityRequirement{{Name: "file.read"}}}},
	}}}
	stage := workflowprofile.StageContext{WorkflowID: app.WorkflowDocumentRead, WorkflowNodeID: "read", RequiresToolEvidence: true}

	if !workflowStepDecodingStage(run, stage, []app.ToolDefinition{read, support}).ActionsOnly {
		t.Fatal("a stage whose required tool is visible kept the final variant")
	}
	if workflowStepDecodingStage(run, stage, []app.ToolDefinition{support}).ActionsOnly {
		t.Fatal("a stage without its required tool visible lost the final variant")
	}
	stage.RequiresToolEvidence = false
	if workflowStepDecodingStage(run, stage, []app.ToolDefinition{read}).ActionsOnly {
		t.Fatal("a stage that accepts a final lost the final variant")
	}
	wire, _ := wireSchema(t, workflowStepActionsOnlyChatOptions([]app.ToolDefinition{read}).StrictJSONSchema.Schema)
	if strings.Contains(wire, `"final"`) {
		t.Fatalf("the actions-only grammar still offers a final: %s", wire)
	}
}
