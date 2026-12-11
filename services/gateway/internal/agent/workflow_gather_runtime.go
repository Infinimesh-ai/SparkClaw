package agent

import (
	"context"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

// recordWorkflowGatherLedger persists the stage's executed calls in the run
// ledger. Runs whose plan declares no gathering node and that have no ledger
// are left untouched.
func (r Runtime) recordWorkflowGatherLedger(ctx context.Context, runID string, calls []app.ToolCall, count bool) error {
	if len(calls) == 0 {
		return nil
	}
	stored, ok, err := r.store.GetRun(ctx, runID)
	if err != nil || !ok || stored.Workflow == nil {
		return err
	}
	if !recordGatherLedger(stored.Workflow, calls, r.tools.Definition, count) {
		return nil
	}
	_, err = r.saveRun(ctx, stored)
	return err
}

// applyWorkflowGatherVerdict applies the judge's (or Runtime's) verdict to
// the gathering node and audits it.
func (r Runtime) applyWorkflowGatherVerdict(ctx context.Context, runID string, nodeID app.WorkflowNodeID, verdict app.GatherVerdict) error {
	stored, ok, err := r.store.GetRun(ctx, runID)
	if err != nil {
		return err
	}
	if !ok || stored.Workflow == nil {
		return nil
	}
	if nodeID == "" && len(stored.Workflow.ActiveNodeIDs) == 1 {
		nodeID = stored.Workflow.ActiveNodeIDs[0]
	}
	if err := completeGatherNode(&stored, nodeID, verdict); err != nil {
		return err
	}
	if _, err := r.saveRun(ctx, stored); err != nil {
		return err
	}
	applied := stored.Workflow.Nodes[nodeID].Gather
	status := verdict.Status
	if applied != nil && applied.Verdict != nil {
		status = applied.Verdict.Status
	}
	r.addAudit(ctx, app.AuditEvent{
		SessionID: stored.SessionID, RunID: stored.ID, Actor: "runtime",
		Type: "workflow_gather.verdict", Summary: "Applied the evidence-gathering verdict",
		Fields: map[string]any{
			"node_id": nodeID, "status": status, "reason": verdict.Reason,
			"missing": verdict.Missing, "workflow_status": stored.Workflow.Status,
		},
	})
	return nil
}

// finalizeExhaustedGatherNode applies the exhaustion rule to an active
// model-judged gathering node. It reports false when no such node is active.
func (r Runtime) finalizeExhaustedGatherNode(ctx context.Context, run *app.AgentRun, reason string) (bool, error) {
	node, _, ok := activeModelGatherNode(run.Workflow)
	if !ok {
		return false, nil
	}
	if err := r.applyWorkflowGatherVerdict(ctx, run.ID, node.ID, gatherExhaustedVerdict()); err != nil {
		return false, err
	}
	stored, found, err := r.store.GetRun(ctx, run.ID)
	if err != nil {
		return false, err
	}
	if found {
		*run = stored
	}
	r.addAudit(ctx, app.AuditEvent{
		SessionID: run.SessionID, RunID: run.ID, Actor: "runtime",
		Type: "workflow_gather.exhausted", Summary: reason,
		Fields: map[string]any{"node_id": node.ID, "on_exhausted": node.Gather.OnExhausted},
	})
	return true, nil
}

// gatherFrozenFirstTools is the single tool of the first gathering
// capability, which the frozen first call runs.
func gatherFrozenFirstTools(node app.WorkflowNode, visible []app.ToolDefinition) []app.ToolDefinition {
	if node.Gather == nil || len(node.Gather.Capabilities) == 0 {
		return visible
	}
	for _, definition := range visible {
		if toolDefinitionHasCapability(definition, node.Gather.Capabilities[0]) {
			return []app.ToolDefinition{definition}
		}
	}
	return visible
}

// workflowStageRunsDirectly reports a stage Runtime runs without a model
// step: a Profile's direct stage or a repeated node's cursor page.
func workflowStageRunsDirectly(profile workflowprofile.Profile, state *app.WorkflowState) bool {
	if _, ok := workflowIterationDirectArguments(state); ok {
		return true
	}
	directProfile, ok := profile.(workflowprofile.DirectStageProfile)
	return ok && directProfile.DirectStage(state)
}
