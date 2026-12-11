package agent

import (
	"context"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

// scopedReadExtension is the extension point of a Workflow that reads a
// source through a declared task scope. The stage loop binds its tool
// arguments from the persisted scope, and finalization reports its
// coverage, may select task evidence and words its partial results. The
// composition file domains_documents.go supplies scopedRead.
type scopedReadExtension struct {
	// Applies reports whether the run reads one source through a declared
	// task scope.
	Applies func(state *app.WorkflowState) bool
	// MultiSource reports whether the run reads several sources one after
	// another.
	MultiSource func(state *app.WorkflowState) bool
	// ScopeFact is a frozen scope fact of the run.
	ScopeFact func(state *app.WorkflowState, key string) string
	// ContentCapability reports whether a capability returns source
	// content.
	ContentCapability func(capability string) bool
	// FinalEvidence is the final evidence of one read result within budget
	// bytes, and whether it was truncated for the model.
	FinalEvidence func(state *app.WorkflowState, output map[string]any, text string, budget int) (string, bool)
	// SampledEvidence samples source text into budget bytes.
	SampledEvidence func(text string, budget int) string
	// PartialMessage is the owner message of a read whose scope stayed
	// partial or whose source changed, empty otherwise.
	PartialMessage func(state *app.WorkflowState, goal string) string
	// CanPresentPartialEvidence reports whether a blocked read may still
	// answer from its partial evidence.
	CanPresentPartialEvidence func(run app.AgentRun, calls []app.ToolCall) bool
	// BindArguments binds the arguments of a tool call of capability.
	BindArguments func(run app.AgentRun, capability string, args map[string]any) (map[string]any, error)
	// BoundModelArguments are the arguments of a tool that Runtime binds,
	// hidden from the model, and those the model must supply.
	BoundModelArguments func(run app.AgentRun, definition app.ToolDefinition) (map[string]bool, []string)
	// ApplyScope adds the task scope manifest to the final evidence.
	ApplyScope func(run app.AgentRun, projection *workflowprofile.FinalEvidenceProjection)
	// SelectTaskEvidence selects the task-relevant evidence when the final
	// evidence cannot carry the whole scope, and returns how to record the
	// selection in the final evidence (nil when nothing was selected).
	SelectTaskEvidence func(ctx context.Context, host workflowprofile.FinalEvidenceHost, run app.AgentRun, goal string, inputs workflowprofile.FinalEvidenceInputs, budget int) (workflowprofile.FinalEvidenceInputs, func(*workflowprofile.FinalEvidenceProjection), error)
}

// Runtime is the FinalEvidenceHost of the scoped-read extension.
var _ workflowprofile.FinalEvidenceHost = Runtime{}

func (r Runtime) RecordEvidenceProjection(ctx context.Context, run app.AgentRun, input workflowprofile.EvidenceProjectionInput) {
	r.recordWorkflowEvidenceProjection(ctx, run, input)
}

func (r Runtime) BuildFinalEvidenceProjection(run app.AgentRun, calls []app.ToolCall, archivedBytesByCall map[string]int, budget int) workflowprofile.FinalEvidenceProjection {
	return buildWorkflowFinalEvidenceProjection(run, calls, nil, archivedBytesByCall, budget)
}
