package workflowprofile

import (
	"context"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/config"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/modelcapacity"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/modelrouter"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/policy"
)

// StageRuntime is the part of the agent Runtime a Runtime-driven stage of a
// domain package uses: the run's store records, run persistence, approval
// creation, the tool hub and Policy, the bounded direct-tool primitives of
// the stage loop and the model router. The agent Runtime implements it; a
// domain stage never holds the concrete Runtime.
type StageRuntime interface {
	// Store reads run records and records model calls.
	Store() StageStore
	// Tools is the tool hub the run executes against.
	Tools() StageTools

	// PersistRun, PersistToolCall and PersistApproval save a record and add
	// it to the run's execution evidence.
	PersistRun(ctx context.Context, run app.AgentRun) (app.AgentRun, error)
	PersistToolCall(ctx context.Context, call app.ToolCall) (app.ToolCall, error)
	PersistApproval(ctx context.Context, approval app.Approval) (app.Approval, error)
	// Audit records one audit event.
	Audit(ctx context.Context, event app.AuditEvent)

	// MayExpose is the static Policy decision on exposing a tool.
	MayExpose(def app.ToolDefinition) policy.Decision
	// MaterializedCapability is the capability the frozen scope of the node
	// binds a tool to, under the given scope revision.
	MaterializedCapability(ctx context.Context, runID string, nodeID app.WorkflowNodeID, scopeRevision int, toolName string) (string, error)
	// RunDirectStage invokes the stage's single visible tool once with args,
	// inside the frozen scope and the run budget.
	RunDirectStage(ctx context.Context, sessionID string, run app.AgentRun, stage StageContext, tools []app.ToolDefinition, observations []Observation, args map[string]any, budget *RunBudget) StageResult
	// RunDirectToolOnce invokes the stage's bound direct-once tool with its
	// frozen arguments.
	RunDirectToolOnce(ctx context.Context, sessionID string, run app.AgentRun, stage StageContext, tools []app.ToolDefinition, observations []Observation, budget *RunBudget) StageResult
	// BlockActiveNode blocks the run's active node on a protocol failure.
	BlockActiveNode(ctx context.Context, run *app.AgentRun, reason FailureCode) error

	// ChatWithProfileOptions is one model call on a model profile.
	ChatWithProfileOptions(ctx context.Context, operation modelcapacity.Operation, profileName, system, user string, options modelrouter.ChatOptions) (modelrouter.ChatResult, error)
	// ChatFinalAnswer is the model call that writes a workflow's final
	// answer; emit may be nil.
	ChatFinalAnswer(ctx context.Context, run app.AgentRun, operation modelcapacity.Operation, spanID, lane, system, user string, emit func(modelrouter.ModelStreamEvent) error) (modelrouter.ChatResult, error)
}

// StageStore is the store a Runtime-driven stage reads.
type StageStore interface {
	GetRun(context.Context, string) (app.AgentRun, bool, error)
	GetToolCall(context.Context, string) (app.ToolCall, bool, error)
	ListToolCalls(context.Context, string) ([]app.ToolCall, error)
	GetApproval(context.Context, string) (app.Approval, bool, error)
	ListMessages(context.Context, string) ([]app.Message, error)
	SaveModelCall(context.Context, app.ModelCall) (app.ModelCall, error)
}

// StageTools is the tool hub a Runtime-driven stage reads. A domain stage
// that needs the hub's domain state declares its own wider interface over
// the same hub.
type StageTools interface {
	Definition(name string) (app.ToolDefinition, bool)
	Validate(name string, args map[string]any) error
	ExecutionTextOnly() bool
	Config() config.Config
}

// RuntimeStageProfile is a Profile whose stages run on its own
// Runtime-driven stage machine. The stage still uses the frozen Workflow
// scope and ordinary tool outcomes.
type RuntimeStageProfile interface {
	RunStage(ctx context.Context, runtime StageRuntime, run app.AgentRun, stage StageContext, tools []app.ToolDefinition, observations []Observation, budget *RunBudget) StageResult
}
