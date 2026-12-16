package agent

import (
	"context"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

// workflowOwnerForm is the form the active stage asks the owner, if it is a
// form stage.
func workflowOwnerForm(profile workflowprofile.Profile, state *app.WorkflowState) (workflowprofile.OwnerForm, string, bool) {
	asking, ok := profile.(workflowprofile.OwnerFormProfile)
	if !ok {
		return workflowprofile.OwnerForm{}, "", false
	}
	return asking.OwnerFormStage(state)
}

// runWorkflowOwnerForm queues the stage's form, or blocks the node with its
// text reply when the owner cannot fill in a form where the run came from.
func (r Runtime) runWorkflowOwnerForm(ctx context.Context, run app.AgentRun, stage workflowprofile.StageContext, observations []workflowprofile.Observation, ask workflowprofile.OwnerForm, unavailable string, budget *workflowprofile.RunBudget) workflowprofile.StageResult {
	result := workflowprofile.StageResult{Observations: append([]workflowprofile.Observation(nil), observations...)}
	if !workflowprofile.OwnerFormAvailable(run, r.tools) {
		result.BlockedReason = unavailable
		return result
	}
	call, approval, err := workflowprofile.QueueOwnerForm(ctx, r, run, &stage, ask)
	if err != nil {
		result.Fail(workflowprofile.FailureStateInvalid, err)
		return result
	}
	budget.ObserveToolCall(call)
	result.ToolCalls = []app.ToolCall{call}
	result.Approvals = []app.Approval{approval}
	result.Observations = append(result.Observations, workflowprofile.Observation{Text: ask.Summary})
	return result
}
