package medicine

import (
	"context"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

// The Runtime-driven stages of the medicine Profiles. They reach the Runtime
// only through the StageRuntime.

func (BoxEditProfile) RunStage(ctx context.Context, r workflowprofile.StageRuntime, run app.AgentRun, stage workflowStageContext, tools []app.ToolDefinition, obs []workflowObservation, budget *workflowRunBudget) workflowExecutionResult {
	if stage.WorkflowNodeID == "read_box" {
		return r.RunDirectToolOnce(ctx, run.SessionID, run, stage, tools, obs, budget)
	}
	return runMedicineEditStage(ctx, r, run, stage, tools, obs, budget)
}

func (DrugInfoProfile) RunStage(ctx context.Context, r workflowprofile.StageRuntime, run app.AgentRun, stage workflowStageContext, tools []app.ToolDefinition, obs []workflowObservation, budget *workflowRunBudget) workflowExecutionResult {
	result := r.RunDirectStage(ctx, run.SessionID, run, stage, tools, obs, map[string]any{"query": run.Workflow.Route.Slots.Query, "today": currentSearchDateForTimezone(time.Now(), workflowClientTimezone(run))}, budget)
	if len(result.ToolCalls) == 1 && toolCallCompleted(result.ToolCalls[0]) {
		if m, ok := anyMap(result.ToolCalls[0].Result); ok {
			result.FinalAnswer = MedicineString(m["answer"])
			result.Completed = result.FinalAnswer != ""
		}
	}
	return result
}

// StructuralGatherNodes declares the structurally judged read nodes (design
// Section 5.2): their calls join the run ledger, so a repeated identical
// read is rejected. The declaration changes no Profile rule and so no
// Profile revision.
func (BoxQueryProfile) StructuralGatherNodes() map[app.WorkflowNodeID][]string {
	return map[app.WorkflowNodeID][]string{"read_box": {app.ToolCapabilityMedicineRead}}
}

func (BoxEditProfile) StructuralGatherNodes() map[app.WorkflowNodeID][]string {
	return map[app.WorkflowNodeID][]string{"read_box": {app.ToolCapabilityMedicineRead}}
}

func (DrugInfoProfile) StructuralGatherNodes() map[app.WorkflowNodeID][]string {
	return map[app.WorkflowNodeID][]string{"drug_info": {app.ToolCapabilityMedicineInfo}}
}
