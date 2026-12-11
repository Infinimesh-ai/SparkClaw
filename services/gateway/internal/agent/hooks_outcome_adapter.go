package agent

import "github.com/Chiiz0/SparkClaw/services/gateway/internal/app"

// registerOutcomeRefinement adds the outcome adapter of a domain tool: it
// refines the generic outcome of the call with the tool's typed result.
// The composition files (domains*.go) call it from init.
func registerOutcomeRefinement(id app.ToolOutcomeAdapter, refine func(call app.ToolCall, generic app.ToolOutcome) app.ToolOutcome) {
	if _, exists := workflowOutcomeAdapters[id]; exists {
		panic("duplicate workflow outcome adapter " + string(id))
	}
	workflowOutcomeAdapters[id] = func(call app.ToolCall, nodeID app.WorkflowNodeID) app.ToolOutcome {
		return refine(call, adaptGenericWorkflowOutcome(call, nodeID))
	}
}
