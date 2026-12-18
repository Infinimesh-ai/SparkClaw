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

// ownerFormApprovalGranted reports whether the owner already approved plan by
// answering a form of this run: the form said its answer authorizes plan's
// tool, and plan acts on the value the owner chose. Choosing "which reminder
// to cancel" is the owner's decision to cancel it; asking again would only
// repeat the same click.
func (r Runtime) ownerFormApprovalGranted(ctx context.Context, sessionID, runID string, plan toolPlan) bool {
	if plan.WorkflowID == "" || r.store == nil {
		return false
	}
	calls, err := r.store.ListToolCalls(ctx, sessionID)
	if err != nil {
		return false
	}
	for _, call := range calls {
		auth, ok := workflowprofile.FormAuthorizationOf(call)
		if !ok || auth.Tool != plan.Name || call.RunID != runID || call.WorkflowID != plan.WorkflowID || call.Status != app.ToolCallStatusCompletedAfterApproval {
			continue
		}
		approval, found, err := r.store.GetApproval(ctx, call.ApprovalID)
		if err != nil || !found || approval.RunID != runID || approval.ToolCallID != call.ID || approval.Status != app.ApprovalStatusApproved || approval.InputForm == nil {
			continue
		}
		if app.ValidateApprovalInputs(approval.InputForm, approval.InputValues) != nil {
			continue
		}
		if digest, err := app.ApprovalInputsDigest(approval.InputValues); err != nil || digest != approval.InputsDigest {
			continue
		}
		chosen, _ := approval.InputValues[auth.Entry][auth.Field].(string)
		if chosen == "" || !argumentsContain(plan.Args, chosen) {
			continue
		}
		r.addAudit(ctx, app.AuditEvent{
			SessionID: sessionID, RunID: runID, Actor: "runtime", Type: "workflow.form_approval_reused",
			Summary: "The owner's form answer approved " + plan.Name,
			Fields:  map[string]any{"tool": plan.Name, "approval_id": approval.ID, "entry": auth.Entry, "field": auth.Field},
		})
		return true
	}
	return false
}

// argumentsContain reports whether value is one of the strings in args, at
// any depth.
func argumentsContain(args any, value string) bool {
	switch typed := args.(type) {
	case string:
		return typed == value
	case map[string]any:
		for _, item := range typed {
			if argumentsContain(item, value) {
				return true
			}
		}
	case []any:
		for _, item := range typed {
			if argumentsContain(item, value) {
				return true
			}
		}
	}
	return false
}

// formApprovedFinalAnswer answers a succeeded run whose action ran on the
// owner's form answer with the profile's receipt for approved actions, and
// reports whether it did.
func (r Runtime) formApprovedFinalAnswer(ctx context.Context, profile workflowprofile.Profile, run app.AgentRun, result *workflowprofile.StageResult) bool {
	answering, ok := profile.(workflowprofile.ApprovedFinalAnswerProfile)
	if !ok || r.store == nil {
		return false
	}
	stored, err := r.store.ListToolCalls(ctx, run.SessionID)
	if err != nil {
		return false
	}
	calls := formApprovedCalls(toolCallsForRun(stored, run.ID))
	if len(calls) == 0 {
		return false
	}
	answer, ok := answering.ApprovedFinalAnswer(run.Workflow, calls)
	if !ok {
		return false
	}
	result.FinalAnswer, result.Completed = answer, true
	return true
}

// formApprovedCalls are the completed calls that a submitted form of the same
// run authorized, after that form.
func formApprovedCalls(calls []app.ToolCall) []app.ToolCall {
	out := []app.ToolCall{}
	for _, form := range calls {
		auth, ok := workflowprofile.FormAuthorizationOf(form)
		if !ok || form.Status != app.ToolCallStatusCompletedAfterApproval {
			continue
		}
		for _, call := range calls {
			if call.Tool == auth.Tool && call.Status == app.ToolCallStatusCompleted && call.WorkflowID == form.WorkflowID && !call.StartedAt.Before(form.StartedAt) {
				out = append(out, call)
			}
		}
	}
	return out
}
