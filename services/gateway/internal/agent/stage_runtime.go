package agent

import (
	"context"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/modelcapacity"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/modelrouter"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/policy"
)

// Runtime is the StageRuntime of the Runtime-driven stages of the domain
// packages; each method forwards to the Runtime glue the stage loop uses.
var _ workflowprofile.StageRuntime = Runtime{}

func (r Runtime) Store() workflowprofile.StageStore { return r.store }

func (r Runtime) Tools() workflowprofile.StageTools { return r.tools }

func (r Runtime) PersistRun(ctx context.Context, run app.AgentRun) (app.AgentRun, error) {
	return r.saveRun(ctx, run)
}

func (r Runtime) PersistToolCall(ctx context.Context, call app.ToolCall) (app.ToolCall, error) {
	return r.saveToolCall(ctx, call)
}

func (r Runtime) PersistApproval(ctx context.Context, approval app.Approval) (app.Approval, error) {
	return r.saveApproval(ctx, approval)
}

func (r Runtime) Audit(ctx context.Context, event app.AuditEvent) { r.addAudit(ctx, event) }

func (r Runtime) MayExpose(def app.ToolDefinition) policy.Decision { return r.policy.MayExpose(def) }

func (r Runtime) MaterializedCapability(ctx context.Context, runID string, nodeID app.WorkflowNodeID, scopeRevision int, toolName string) (string, error) {
	return r.materializedWorkflowCapability(ctx, runID, nodeID, scopeRevision, toolName)
}

func (r Runtime) RunDirectStage(ctx context.Context, sessionID string, run app.AgentRun, stage workflowprofile.StageContext, tools []app.ToolDefinition, observations []workflowprofile.Observation, args map[string]any, budget *workflowprofile.RunBudget) workflowprofile.StageResult {
	return r.runWorkflowDirectStage(ctx, sessionID, run, stage, tools, observations, args, budget)
}

func (r Runtime) RunDirectToolOnce(ctx context.Context, sessionID string, run app.AgentRun, stage workflowprofile.StageContext, tools []app.ToolDefinition, observations []workflowprofile.Observation, budget *workflowprofile.RunBudget) workflowprofile.StageResult {
	return r.runWorkflowDirectToolOnce(ctx, sessionID, run, stage, tools, observations, budget)
}

func (r Runtime) BlockActiveNode(ctx context.Context, run *app.AgentRun, reason workflowprofile.FailureCode) error {
	return r.blockActiveWorkflowNodeForProtocolFailure(ctx, run, reason)
}

func (r Runtime) ChatWithProfileOptions(ctx context.Context, operation modelcapacity.Operation, profileName, system, user string, options modelrouter.ChatOptions) (modelrouter.ChatResult, error) {
	return r.models.ChatWithProfileOptions(ctx, operation, profileName, system, user, options)
}

func (r Runtime) ChatFinalAnswer(ctx context.Context, run app.AgentRun, operation modelcapacity.Operation, spanID, lane, system, user string, emit func(modelrouter.ModelStreamEvent) error) (modelrouter.ChatResult, error) {
	return r.chatWorkflowFinalAnswer(ctx, run, operation, spanID, lane, system, user, emit)
}
