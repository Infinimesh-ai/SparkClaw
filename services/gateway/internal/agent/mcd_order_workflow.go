package agent

import (
	"context"

	mcdworkflow "github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/mcd"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

// mcdOrderProfile is the dining.mcd_order Profile; its stages run on the
// Runtime-driven order stage machine.
type mcdOrderProfile struct{ mcdworkflow.OrderProfile }

func (mcdOrderProfile) RunStage(ctx context.Context, r Runtime, run app.AgentRun, stage workflowStageContext, tools []app.ToolDefinition, obs []workflowObservation, budget *workflowRunBudget) workflowExecutionResult {
	return r.runMCDOrderStage(ctx, run, stage, tools, obs, budget)
}
