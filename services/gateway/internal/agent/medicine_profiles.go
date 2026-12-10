package agent

import (
	"context"
	"time"

	medicineworkflow "github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/medicine"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

// The medicine Profiles the registry holds: the domain Profiles plus the
// Runtime-driven stages.
type (
	medicineBoxQueryProfile struct {
		medicineworkflow.BoxQueryProfile
	}
	medicineBoxEditProfile struct {
		medicineworkflow.BoxEditProfile
	}
	medicineDrugInfoProfile struct {
		medicineworkflow.DrugInfoProfile
	}
)

func (medicineBoxEditProfile) RunStage(ctx context.Context, r Runtime, run app.AgentRun, stage workflowStageContext, tools []app.ToolDefinition, obs []workflowObservation, budget *workflowRunBudget) workflowExecutionResult {
	if stage.WorkflowNodeID == "read_box" {
		return r.runWorkflowDirectToolOnce(ctx, run.SessionID, run, stage, tools, obs, budget)
	}
	return r.runMedicineEditStage(ctx, run, stage, tools, obs, budget)
}

func (medicineDrugInfoProfile) RunStage(ctx context.Context, r Runtime, run app.AgentRun, stage workflowStageContext, tools []app.ToolDefinition, obs []workflowObservation, budget *workflowRunBudget) workflowExecutionResult {
	result := r.runWorkflowDirectStage(ctx, run.SessionID, run, stage, tools, obs, map[string]any{"query": run.Workflow.Route.Slots.Query, "today": currentSearchDateForTimezone(time.Now(), workflowClientTimezone(run))}, budget)
	if len(result.ToolCalls) == 1 && toolCallCompleted(result.ToolCalls[0]) {
		if m, ok := anyMap(result.ToolCalls[0].Result); ok {
			result.FinalAnswer = medicineworkflow.MedicineString(m["answer"])
			result.Completed = result.FinalAnswer != ""
		}
	}
	return result
}
