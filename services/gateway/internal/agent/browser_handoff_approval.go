package agent

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolspec"
)

// A browser handoff of a Workflow that asks through the approval box
// (workflowprofile.ApprovalHandoffProfile) waits on one notify.ask_approval
// approval instead of the owner's chat reply. Approving it is the typed
// signal that the owner did the step: Runtime relocks the page, takes a
// fresh snapshot and lets the page state decide. Rejecting it cancels the
// run. The run stays browser_login_blocked while it waits, as before.

// The typed decisions of a handoff's approval box.
const (
	browserHandoffDecisionCompleted = "completed"
	browserHandoffDecisionCanceled  = "canceled"
)

// browserHandoffApprovalBlockID is the handoff an approval asks about.
func browserHandoffApprovalBlockID(approval app.Approval) (string, bool) {
	if approval.Tool != toolspec.NotifyAskApproval {
		return "", false
	}
	inputContext, _ := workflowprofile.AnyMap(approval.Arguments["input_context"])
	if workflowprofile.StringValue(inputContext["kind"]) != app.ApprovalPresentationBrowserHandoff {
		return "", false
	}
	blockID := strings.TrimSpace(workflowprofile.StringValue(inputContext["block_id"]))
	return blockID, blockID != ""
}

// BrowserHandoffApproval reports an approval that asks the owner to do a
// browser step; clients label its buttons 已完成 and 取消.
func BrowserHandoffApproval(approval app.Approval) bool {
	_, ok := browserHandoffApprovalBlockID(approval)
	return ok
}

// approvalHandoffProfile reports a handoff profile that asks through the
// approval box.
func approvalHandoffProfile(handoff workflowprofile.LoginHandoffProfile) (workflowprofile.ApprovalHandoffProfile, bool) {
	byApproval, ok := handoff.(workflowprofile.ApprovalHandoffProfile)
	return byApproval, ok
}

// ensureBrowserHandoffApproval gives a waiting handoff of an approval-box
// Workflow one pending approval: a new one when it has none or its last one
// was already decided.
func (r Runtime) ensureBrowserHandoffApproval(ctx context.Context, run app.AgentRun, block app.BrowserLoginBlock) (app.BrowserLoginBlock, error) {
	if block.Status != app.BrowserHandoffStatusWaitingOwner || run.Workflow == nil {
		return block, nil
	}
	handoff, _, ok := r.loginHandoffProfile(run.Workflow.Plan.ProfileID, run.Workflow.Plan.ProfileRevision)
	if !ok {
		return block, nil
	}
	byApproval, ok := approvalHandoffProfile(handoff)
	if !ok {
		return block, nil
	}
	if block.ApprovalID != "" {
		existing, found, err := r.store.GetApproval(ctx, block.ApprovalID)
		if err != nil {
			return block, fmt.Errorf("load browser handoff approval: %w", err)
		}
		if found && existing.Status == app.ApprovalStatusPending {
			return block, nil
		}
	}
	summary, reason := byApproval.HandoffApproval(block)
	args := map[string]any{
		"summary": summary, "reason": reason,
		"input_context": map[string]any{
			"kind": app.ApprovalPresentationBrowserHandoff, "block_id": block.ID, "handoff_reason": block.HandoffReason(),
		},
	}
	now := time.Now().UTC()
	call := app.ToolCall{
		ID: app.NewID("tc"), SessionID: run.SessionID, RunID: run.ID, Tool: toolspec.NotifyAskApproval,
		Risk: app.RiskRead, Status: app.ToolCallStatusApprovalPending, Arguments: args, StartedAt: now,
		WorkflowID: run.Workflow.Plan.ProfileID, WorkflowNodeID: block.WorkflowNodeID, ObservationSummary: summary,
	}
	approval := app.Approval{
		ID: app.NewID("ap"), Source: app.ApprovalSourceTool, SessionID: run.SessionID, RunID: run.ID,
		ToolCallID: call.ID, Tool: call.Tool, Risk: app.RiskRead, Status: app.ApprovalStatusPending,
		Summary: summary, Reason: reason, Arguments: args, ArgumentsImmutable: true, CreatedAt: now,
	}
	call.ApprovalID = approval.ID
	if _, err := r.saveToolCall(ctx, call); err != nil {
		return block, fmt.Errorf("persist browser handoff approval call: %w", err)
	}
	if _, err := r.saveApproval(ctx, approval); err != nil {
		return block, fmt.Errorf("persist browser handoff approval: %w", err)
	}
	block.ApprovalID = approval.ID
	updated, err := r.store.UpdateBrowserLoginBlock(ctx, block, block.Version)
	if err != nil {
		return block, err
	}
	r.auditLoginBlock(ctx, run.SessionID, run.ID, "browser_handoff.approval_requested", block.HandoffReason(), updated, map[string]any{"approval_id": approval.ID})
	return updated, nil
}

// browserHandoffDecision is the decided approval of the run's waiting
// handoff, if the run waits on one.
func (r Runtime) browserHandoffDecision(ctx context.Context, run app.AgentRun) (app.BrowserLoginBlock, app.Approval, bool, error) {
	if run.State != "browser_login_blocked" {
		return app.BrowserLoginBlock{}, app.Approval{}, false, nil
	}
	block, ok, err := r.store.FindActiveBrowserLoginBlock(ctx, run.SessionID)
	if err != nil || !ok || block.RunID != run.ID || block.ApprovalID == "" || block.Status != app.BrowserHandoffStatusWaitingOwner {
		return app.BrowserLoginBlock{}, app.Approval{}, false, err
	}
	approval, found, err := r.store.GetApproval(ctx, block.ApprovalID)
	if err != nil {
		return app.BrowserLoginBlock{}, app.Approval{}, false, fmt.Errorf("load browser handoff approval: %w", err)
	}
	if !found || approval.Status == app.ApprovalStatusPending {
		return app.BrowserLoginBlock{}, app.Approval{}, false, nil
	}
	if blockID, ok := browserHandoffApprovalBlockID(approval); !ok || blockID != block.ID {
		return app.BrowserLoginBlock{}, app.Approval{}, false, errors.New("browser handoff approval does not belong to its handoff")
	}
	return block, approval, true, nil
}

// resumeBrowserHandoffApproval applies the decided approval of a waiting
// handoff: approved resumes on a fresh snapshot, rejected cancels.
func (r Runtime) resumeBrowserHandoffApproval(ctx context.Context, run app.AgentRun) (Result, bool, error) {
	_, approval, ok, err := r.browserHandoffDecision(ctx, run)
	if err != nil || !ok {
		return Result{}, false, err
	}
	decision := browserHandoffDecisionCompleted
	if approval.Status != app.ApprovalStatusApproved {
		decision = browserHandoffDecisionCanceled
	}
	return r.resumeBrowserLoginBlockWith(ctx, run.SessionID, "", decision, nil)
}
