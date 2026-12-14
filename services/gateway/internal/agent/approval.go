package agent

import (
	"context"
	"fmt"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolspec"
)

// ExecuteApprovedToolCall runs the tool call behind an approval that was just
// resolved as approved and records the outcome on the tool call. Execution
// errors are stored on the call and returned as a nil error so callers can
// surface the failed call; only orchestration problems (missing call, wrong
// state, unknown tool) are returned as errors.
func (r Runtime) ExecuteApprovedToolCall(ctx context.Context, approval app.Approval) (app.ToolCall, error) {
	call, ok, err := r.store.GetToolCall(ctx, approval.ToolCallID)
	if err != nil {
		return app.ToolCall{}, fmt.Errorf("load approved tool call: %w", err)
	}
	if !ok {
		return app.ToolCall{}, fmt.Errorf("approved tool call not found")
	}
	persistedApproval, ok, err := r.store.GetApproval(ctx, call.ApprovalID)
	if err != nil {
		return app.ToolCall{}, fmt.Errorf("load persisted approval: %w", err)
	}
	if !ok || persistedApproval.ID != approval.ID || persistedApproval.ToolCallID != call.ID ||
		persistedApproval.SessionID != call.SessionID || persistedApproval.RunID != call.RunID ||
		persistedApproval.Tool != call.Tool {
		return app.ToolCall{}, fmt.Errorf("approval does not match its persisted tool call")
	}
	if persistedApproval.Status != app.ApprovalStatusApproved {
		return app.ToolCall{}, fmt.Errorf("approval cannot execute from status %q", persistedApproval.Status)
	}
	approval = persistedApproval
	if run, found, runErr := r.store.GetRun(ctx, call.RunID); runErr == nil && found {
		ctx = r.executionEvidenceContext(ctx, run)
	}
	r.recordEvidenceApproval(ctx, approval)
	if call.Status != app.ToolCallStatusApprovalPending {
		return app.ToolCall{}, fmt.Errorf("tool call cannot execute from status %q", call.Status)
	}
	pptxMutation := r.tools != nil && r.tools.IsPPTXMutationTool(call.Tool, call.Arguments)
	executionCall := call
	executionApproval := approval
	if pptxMutation {
		if err := toolhub.ValidatePPTXSealedApprovalArguments(call.Arguments, approval.Arguments); err != nil {
			now := time.Now().UTC()
			call.Status = app.ToolCallStatusFailedAfterApproval
			call.CompletedAt = &now
			call.Error = err.Error()
			call.ErrorCode = string(app.ToolErrorPolicyBlocked)
			call.ObservationSummary = adaptToolResult(toolResultAdapterInput{Call: call, Err: err, MaxBytes: r.observationSummaryLimit()})
			if _, saveErr := r.saveToolCall(ctx, call); saveErr != nil {
				return app.ToolCall{}, fmt.Errorf("persist invalid sealed PPTX approval: %w", saveErr)
			}
			return call, nil
		}
		executionCall.Arguments = toolhub.PPTXPublicArguments(call.Arguments)
		executionApproval.Arguments = toolhub.PPTXPublicArguments(approval.Arguments)
	}
	ctx, endRun := r.bindIntegrationRun(ctx, call.RunID)
	defer endRun()
	if cause := integrationCredentialChangeCause(ctx); cause != nil {
		now := time.Now().UTC()
		call.Status = app.ToolCallStatusFailedAfterApproval
		call.CompletedAt = &now
		call.Error = cause.Error()
		call.ErrorCode = string(app.ToolErrorCodeFrom(cause))
		call.ObservationSummary = adaptToolResult(toolResultAdapterInput{Call: call, Err: cause, MaxBytes: r.observationSummaryLimit()})
		if _, err := r.saveToolCall(context.WithoutCancel(ctx), call); err != nil {
			return app.ToolCall{}, fmt.Errorf("persist credential-changed approved tool call: %w", err)
		}
		return call, nil
	}
	if call.Tool == toolspec.NotifyAskApproval {
		now := time.Now().UTC()
		if isLegacyExternalSendApproval(approval) {
			call.Status = app.ToolCallStatusFailedAfterApproval
			call.CompletedAt = &now
			call.Error = "legacy external-send approval is retired; submit a fresh instruction"
			call.ErrorCode = string(app.ToolErrorPolicyBlocked)
			if _, err := r.saveToolCall(ctx, call); err != nil {
				return app.ToolCall{}, fmt.Errorf("persist retired approved tool call: %w", err)
			}
			return call, nil
		}
		call.Status = app.ToolCallStatusCompletedAfterApproval
		call.CompletedAt = &now
		call.Result = map[string]any{"status": "approval_confirmed"}
		if approval.InputForm != nil {
			digest, digestErr := app.ApprovalInputsDigest(approval.InputValues)
			formDigest, formErr := app.ApprovalFormDigest(approval)
			inputErr := app.ValidateApprovalInputs(approval.InputForm, approval.InputValues)
			if inputErr != nil || digestErr != nil || formErr != nil || digest != approval.InputsDigest || formDigest != approval.InputFormDigest || workflowprofile.CompactToolArgsFingerprint(call.Arguments) != workflowprofile.CompactToolArgsFingerprint(approval.Arguments) {
				call.Status = app.ToolCallStatusFailedAfterApproval
				call.Error = "approval input binding is invalid"
				call.ErrorCode = string(app.ToolErrorPolicyBlocked)
				call.Result = nil
				_, err := r.saveToolCall(ctx, call)
				return call, err
			}
			call.Result = map[string]any{"status": "approval_confirmed", "input_values": approval.InputValues, "inputs_digest": approval.InputsDigest}
		}
		call.Error = ""
		call.ErrorCode = ""
		call.ObservationSummary = CompressObservation(call.Tool, call.Result, r.observationSummaryLimit())
		call.ObservationRef = store.ArchiveToolObservation(ctx, r.store, r.artifacts, call, call.Result)
		if _, err := r.saveToolCall(ctx, call); err != nil {
			return app.ToolCall{}, fmt.Errorf("persist confirmed approval tool call: %w", err)
		}
		return call, nil
	}
	workspaceDataApproval := call.Tool == toolspec.WorkspaceDataAccess
	if workspaceDataApproval {
		if err := r.validateWorkspaceDataAccessApproval(ctx, executionCall, executionApproval); err != nil {
			now := time.Now().UTC()
			call.Status = app.ToolCallStatusFailedAfterApproval
			call.CompletedAt = &now
			call.Error = err.Error()
			call.ErrorCode = string(app.ToolErrorPolicyBlocked)
			if _, saveErr := r.saveToolCall(ctx, call); saveErr != nil {
				return app.ToolCall{}, fmt.Errorf("persist rejected workspace approval: %w", saveErr)
			}
			return call, nil
		}
	}
	if r.tools == nil {
		return app.ToolCall{}, fmt.Errorf("approval execution is not configured")
	}
	def, ok := r.tools.Definition(call.Tool)
	if !ok {
		return app.ToolCall{}, fmt.Errorf("tool %q not found", call.Tool)
	}
	// Owner approval does not override a policy revocation published while the
	// call was suspended. Every entry point resumes against the live engine.
	if decision := r.policy.MayExpose(def); !decision.Allowed {
		now := time.Now().UTC()
		call.Status = app.ToolCallStatusFailedAfterApproval
		call.CompletedAt = &now
		call.Error = decision.Reason
		call.ErrorCode = string(app.ToolErrorPolicyBlocked)
		call.ObservationSummary = adaptToolResult(toolResultAdapterInput{Call: call, Err: fmt.Errorf("%s", call.Error), MaxBytes: r.observationSummaryLimit()})
		if _, saveErr := r.saveToolCall(ctx, call); saveErr != nil {
			return app.ToolCall{}, fmt.Errorf("persist revoked tool approval: %w", saveErr)
		}
		return call, nil
	}
	if def.ArgumentsImmutable && workflowprofile.CompactToolArgsFingerprint(call.Arguments) != workflowprofile.CompactToolArgsFingerprint(approval.Arguments) {
		now := time.Now().UTC()
		call.Status = app.ToolCallStatusFailedAfterApproval
		call.CompletedAt = &now
		call.Error = "approved argument set no longer matches the original request"
		call.ErrorCode = string(app.ToolErrorPolicyBlocked)
		call.ObservationSummary = adaptToolResult(toolResultAdapterInput{Call: call, Err: fmt.Errorf("%s", call.Error), MaxBytes: r.observationSummaryLimit()})
		if _, saveErr := r.saveToolCall(ctx, call); saveErr != nil {
			return app.ToolCall{}, fmt.Errorf("persist modified email approval: %w", saveErr)
		}
		return call, nil
	}
	if call.PolicyContext != nil && !workspaceDataApproval {
		if err := r.validateContextBoundToolApproval(ctx, executionCall, executionApproval, def); err != nil {
			now := time.Now().UTC()
			call.Status = app.ToolCallStatusFailedAfterApproval
			call.CompletedAt = &now
			call.Error = err.Error()
			call.ErrorCode = string(app.ToolErrorPolicyBlocked)
			if _, saveErr := r.saveToolCall(ctx, call); saveErr != nil {
				return app.ToolCall{}, fmt.Errorf("persist invalid context approval: %w", saveErr)
			}
			return call, nil
		}
	}
	timeout := time.Duration(def.TimeoutMS) * time.Millisecond
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	execCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if err := r.revalidateApprovedDocumentOperation(execCtx, executionCall, def); err != nil {
		now := time.Now().UTC()
		call.Status = app.ToolCallStatusFailedAfterApproval
		call.CompletedAt = &now
		call.Error = err.Error()
		call.ErrorCode = string(app.ToolErrorCodeFrom(err))
		if _, saveErr := r.saveToolCall(ctx, call); saveErr != nil {
			return app.ToolCall{}, fmt.Errorf("persist rejected approved document call: %w", saveErr)
		}
		return call, nil
	}
	call.Status = app.ToolCallStatusRunningAfterApproval
	execCtx = r.beginEvidenceToolCall(execCtx, call)
	if _, err := r.saveToolCall(ctx, call); err != nil {
		return app.ToolCall{}, fmt.Errorf("persist running approved tool call: %w", err)
	}
	var result toolhub.Result
	if pptxMutation {
		result, err = r.tools.PublishSealedPPTXCandidate(execCtx, call.Tool, call.Arguments, call.SessionID, call.RunID)
	} else {
		result, err = r.tools.Execute(execCtx, call.Tool, call.Arguments, call.SessionID, call.RunID)
	}
	now := time.Now().UTC()
	call.CompletedAt = &now
	if err != nil {
		persistCtx := integrationCredentialPersistenceContext(ctx)
		call.Status = app.ToolCallStatusFailedAfterApproval
		call.Error = err.Error()
		call.ErrorCode = string(app.ToolErrorCodeFrom(err))
		if result.Output != nil {
			call.Result = result.Output
			call.ObservationRef = store.ArchiveToolObservation(persistCtx, r.store, r.artifacts, call, archiveOutput(result, call.Result))
		}
		call.ObservationSummary = adaptToolResult(toolResultAdapterInput{Call: call, Output: call.Result, Err: err, ObservationRef: call.ObservationRef, MaxBytes: r.observationSummaryLimit()})
		if _, saveErr := r.saveToolCall(persistCtx, call); saveErr != nil {
			return app.ToolCall{}, fmt.Errorf("persist failed approved tool call: %w", saveErr)
		}
		return call, nil
	}
	call.Status = app.ToolCallStatusCompletedAfterApproval
	call.Result = result.Output
	call.Error = ""
	call.ErrorCode = ""
	call.ObservationSummary = CompressObservation(call.Tool, result.Output, r.observationSummaryLimit())
	call.ObservationRef = store.ArchiveToolObservation(execCtx, r.store, r.artifacts, call, archiveOutput(result, call.Result))
	if _, err := r.saveToolCall(ctx, call); err != nil {
		return app.ToolCall{}, fmt.Errorf("persist completed approved tool call: %w", err)
	}
	if pptxMutation {
		// The sealed candidate is only disposable once the completed status
		// is durable: a crash between publish and that write leaves the
		// call running_after_approval with its manifest intact, so nothing
		// that might still need the sealed bytes is ever orphaned. Cleanup
		// failures are logged by the hub and collected by the expiry sweep.
		_ = r.tools.DiscardSealedPPTXCandidate(context.WithoutCancel(ctx), call.Tool, call.Arguments, call.SessionID, call.RunID)
	}
	if err := r.recordDocumentToolActivity(execCtx, call); err != nil {
		return call, err
	}
	return call, nil
}

// CompleteRunIfApprovalsResolved marks an approval-pending run as completed
// once no pending approvals remain for it.
func (r Runtime) CompleteRunIfApprovalsResolved(ctx context.Context, runID string) error {
	if runID == "" {
		return nil
	}
	run, ok, err := r.store.GetRun(ctx, runID)
	if err != nil {
		return fmt.Errorf("load approval run: %w", err)
	}
	if ok && run.State == "browser_login_blocked" {
		// Rejecting a browser handoff's approval box cancels the run.
		_, _, err := r.withDeviceBrowser(ctx).resumeBrowserHandoffApproval(ctx, run)
		return err
	}
	if !ok || run.State != "approval_pending" {
		return nil
	}
	approvals, err := r.store.ListApprovals(ctx, "")
	if err != nil {
		return fmt.Errorf("load run approvals: %w", err)
	}
	for _, approval := range approvals {
		if approval.Status != app.ApprovalStatusPending {
			continue
		}
		if approval.RunID == runID {
			return nil
		}
	}
	state := "completed"
	for _, approval := range approvalsForRun(approvals, runID) {
		if approval.Status == app.ApprovalStatusRejected || isLegacyExternalSendApproval(approval) {
			state = "blocked"
			break
		}
	}
	_, err = r.finishRun(ctx, run, runFinish{
		Label: "approval-resolved", State: state, Summary: run.Summary, Now: time.Now().UTC(), Trail: runTrailNone,
	})
	if err == nil && r.integrationRuns != nil {
		r.integrationRuns.Forget(runID)
	}
	return err
}

func (r Runtime) saveApproval(ctx context.Context, approval app.Approval) (app.Approval, error) {
	candidate, err := r.store.SaveApproval(ctx, approval)
	saved, err := store.ReconcileApprovalWrite(ctx, r.store, candidate, err)
	if err == nil {
		r.recordEvidenceApproval(ctx, saved)
	}
	return saved, err
}

func (r Runtime) observationSummaryLimit() int {
	if r.tools == nil {
		return 0
	}
	return r.tools.Config().ObservationSummaryBytes()
}
