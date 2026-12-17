package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/approval"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/execution"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolspec"
)

func (s *Server) listApprovals(w http.ResponseWriter, r *http.Request) {
	storedApprovals, err := s.store.ListApprovals(r.Context(), app.ApprovalStatus(r.URL.Query().Get("status")))
	if err != nil {
		writeApprovalStoreError(w, err)
		return
	}
	approvals := make([]app.Approval, 0, len(storedApprovals))
	for _, approval := range storedApprovals {
		visible, visibilityErr := s.approvalVisibleToRequest(r.Context(), r, approval)
		if visibilityErr != nil {
			writeSessionStoreError(w, visibilityErr)
			return
		}
		if !visible {
			continue
		}
		presentation, err := s.approvalPresentation(r.Context(), approval)
		if err != nil {
			writeSessionStoreError(w, err)
			return
		}
		approval.Presentation = presentation
		approvals = append(approvals, approval)
	}
	writeJSON(w, http.StatusOK, map[string]any{"approvals": approvals})
}

func (s *Server) approvalPresentation(ctx context.Context, approval app.Approval) (*app.ApprovalPresentation, error) {
	if presentation := browserHandoffApprovalPresentation(approval); presentation != nil {
		return presentation, nil
	}
	if approval.Tool != toolspec.WorkspaceDataAccess || approval.PolicyContext == nil ||
		approval.PolicyContext.PrincipalClass != app.PolicyPrincipalExternalMCPAI ||
		approval.PolicyContext.ResourceClass != app.PolicyResourceSparkClawWorkspaceData {
		return nil, nil
	}
	locatorsRaw, ok := approval.Arguments["locators"]
	if !ok {
		return nil, nil
	}
	raw, err := json.Marshal(locatorsRaw)
	if err != nil {
		return nil, nil
	}
	var locators []app.MessageMediaLocator
	if err := json.Unmarshal(raw, &locators); err != nil || len(locators) == 0 {
		return nil, nil
	}
	requester := "AI"
	session, ok, err := s.store.GetSession(ctx, approval.SessionID)
	if err != nil {
		return nil, err
	}
	if ok && strings.TrimSpace(session.Title) != "" {
		requester = session.Title
	}
	return &app.ApprovalPresentation{
		Kind:          "external_mcp_workspace_data_access",
		SessionID:     approval.SessionID,
		Requester:     requester,
		Locators:      locators,
		LocatorStatus: "unverified",
		AccessClass:   approval.PolicyContext.AccessClass,
		OutputClass:   approval.PolicyContext.OutputClass,
		ReturnRoute:   approval.PolicyContext.ReturnRoute,
		Scope:         "single_operation",
	}, nil
}

func (s *Server) approveApproval(w http.ResponseWriter, r *http.Request) {
	s.resolveApproval(w, r, app.ApprovalStatusApproved)
}

func (s *Server) rejectApproval(w http.ResponseWriter, r *http.Request) {
	s.resolveApproval(w, r, app.ApprovalStatusRejected)
}

func (s *Server) modifyApproval(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Note      string         `json:"note"`
		Args      map[string]any `json:"args"`
		Arguments map[string]any `json:"arguments"`
		Plan      *string        `json:"plan"`
	}
	if err := readJSON(r, &input); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	unlock := s.lockApproval(r.PathValue("id"))
	defer unlock()
	newArgs := input.Arguments
	if newArgs == nil {
		newArgs = input.Args
	}
	approval, ok, err := s.findApproval(r.Context(), r.PathValue("id"))
	if err != nil {
		writeApprovalStoreError(w, err)
		return
	}
	if !ok {
		writeError(w, http.StatusNotFound, errors.New("approval not found"))
		return
	}
	if visible, visibilityErr := s.approvalVisibleToRequest(r.Context(), r, approval); visibilityErr != nil {
		writeSessionStoreError(w, visibilityErr)
		return
	} else if !visible {
		writeError(w, http.StatusNotFound, errors.New("approval not found"))
		return
	}
	if approval.Status != app.ApprovalStatusPending {
		writeError(w, http.StatusBadRequest, errors.New("approval already resolved"))
		return
	}
	if approval.Source == app.ApprovalSourceHappyTeamPlan {
		s.modifyHappyPlanApproval(w, r, approval, input.Plan, newArgs, input.Note)
		return
	}
	expectedApproval := approval
	if len(newArgs) == 0 {
		writeError(w, http.StatusBadRequest, errors.New("modify requires args or arguments"))
		return
	}
	call, ok, err := s.store.GetToolCall(r.Context(), approval.ToolCallID)
	if err != nil {
		writeSessionStoreError(w, err)
		return
	}
	if !ok {
		writeError(w, http.StatusNotFound, errors.New("tool call not found"))
		return
	}
	if call.Status != app.ToolCallStatusApprovalPending {
		writeError(w, http.StatusBadRequest, fmt.Errorf("tool call cannot be modified from status %q", call.Status))
		return
	}
	if approval.PolicyContext != nil || approval.InputForm != nil {
		writeError(w, http.StatusConflict, errors.New("context-bound workspace data approvals cannot be modified; reject and submit a new request"))
		return
	}
	// The approval's own flag also covers contextual locks such as an approved
	// external send or a schedule target, not only immutable tool definitions.
	if def, ok := s.tools.Definition(call.Tool); approval.ArgumentsImmutable || ok && def.ArgumentsImmutable {
		writeError(w, http.StatusConflict, errors.New("approval arguments are immutable; reject and submit a new request"))
		return
	}
	if s.tools.HasPPTXSealedCandidateArguments(approval.Arguments) {
		writeError(w, http.StatusConflict, errors.New("sealed PPTX candidate approvals cannot be modified; reject and submit a new request"))
		return
	}
	args := mergeApprovalArgs(approval.Arguments, newArgs)
	if def, ok := s.tools.Definition(approval.Tool); ok {
		if err := s.tools.Validate(approval.Tool, args); err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		decision := s.policies.Decide(def, args, app.PolicyExecutionContext{})
		if !decision.Allowed {
			writeError(w, http.StatusForbidden, errors.New(decision.Reason))
			return
		}
		approval.Resources = decision.Resources
	}
	approval.Arguments = args
	call.Arguments = args
	persistedCall, saveErr := s.store.SaveToolCall(r.Context(), call)
	persistedCall, saveErr = store.ReconcileToolCallWrite(r.Context(), s.store, persistedCall, saveErr)
	if saveErr != nil {
		writeSessionStoreError(w, saveErr)
		return
	}
	call = persistedCall
	approvalCandidate, approvalErr := s.store.UpdatePendingApproval(r.Context(), store.NewApprovalUpdateWithNote(expectedApproval, approval, input.Note))
	approval, approvalErr = store.ReconcileApprovalWrite(r.Context(), s.store, approvalCandidate, approvalErr)
	if approvalErr != nil {
		writeApprovalStoreError(w, approvalErr)
		return
	}
	s.refreshTrace(r.Context(), approval.RunID)
	writeJSON(w, http.StatusOK, map[string]any{"approval": approval, "tool_call": call})
}

func (s *Server) modifyHappyPlanApproval(w http.ResponseWriter, r *http.Request, approval app.Approval, plan *string, args map[string]any, note string) {
	if plan == nil || len(args) != 0 {
		writeError(w, http.StatusBadRequest, errors.New("Happy plan modification requires only the plan field"))
		return
	}
	if len(*plan) > app.MaxExternalApprovalPlanBytes {
		writeError(w, http.StatusRequestEntityTooLarge, errors.New("edited Happy plan exceeds the 1 MiB limit"))
		return
	}
	if approval.ExternalContext == nil || approval.ExternalContext.PlanAvailability != app.ExternalPlanAvailable {
		writeError(w, http.StatusConflict, errors.New("Happy task plan is temporarily unavailable; retry after the member machine reconnects"))
		return
	}
	expectedApproval := approval
	contextCopy := *approval.ExternalContext
	contextCopy.Plan = *plan
	contextCopy.PlanEdited = true
	approval.ExternalContext = &contextCopy
	candidate, err := s.store.UpdatePendingApproval(r.Context(), store.NewApprovalUpdateWithNote(expectedApproval, approval, note))
	approval, err = store.ReconcileApprovalWrite(r.Context(), s.store, candidate, err)
	if err != nil {
		writeApprovalStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"approval": approval, "tool_call": nil})
}

func (s *Server) resolveApproval(w http.ResponseWriter, r *http.Request, status app.ApprovalStatus) {
	var input approvalDecisionInput
	decodeErr := readJSON(r, &input)
	outcome, err := s.resolveApprovalFor(r.Context(), principalForRequest(r), r.PathValue("id"), status, input, decodeErr)
	var happy *happyPlanApprovalPending
	if errors.As(err, &happy) {
		// The approval lock stays held through the remote resolution, so a
		// plan edit cannot race it.
		defer happy.unlock()
		s.resolveHappyPlanApproval(w, r, happy.approval, status, input.Note)
		return
	}
	if err != nil {
		writeApprovalFailure(w, err)
		return
	}
	writeJSON(w, outcome.status, outcome.body)
}

type approvalDecisionInput struct {
	app.ApprovalInputSubmission
	Note string `json:"note"`
}

// approvalOutcome is a successful resolution: the HTTP status and body the
// host WebChat receives, and the decided approval.
type approvalOutcome struct {
	status   int
	body     map[string]any
	approval app.Approval
}

// approvalFailure carries the exact HTTP failure of the original handler so
// the HTTP entry stays unchanged, plus a status the link entry maps.
type approvalFailure struct {
	notSent bool
	status  int
	cause   error
	write   func(http.ResponseWriter)
}

func (e *approvalFailure) Error() string { return e.cause.Error() }
func (e *approvalFailure) Unwrap() error { return e.cause }

// happyPlanApprovalPending hands a Happy plan approval to the host WebChat's
// remote resolution together with the still-held approval lock; the caller
// must call unlock.
type happyPlanApprovalPending struct {
	approval app.Approval
	unlock   func()
}

func (e *happyPlanApprovalPending) Error() string {
	return "Happy plan approvals resolve on the host WebChat"
}

func writeApprovalFailure(w http.ResponseWriter, err error) {
	var failure *approvalFailure
	if errors.As(err, &failure) && failure.write != nil {
		failure.write(w)
		return
	}
	writeError(w, http.StatusInternalServerError, err)
}

func approvalFail(status int, cause error, write func(http.ResponseWriter)) *approvalFailure {
	return &approvalFailure{status: status, cause: cause, write: write}
}

// resolveApprovalFor decides an approval for a principal; the host WebChat
// and the link layer share it. The decision rules live in the approval
// service; this adds the WebChat/link execution admission and MCP hand-off.
func (s *Server) resolveApprovalFor(requestCtx context.Context, principal requestPrincipal, approvalID string, status app.ApprovalStatus, input approvalDecisionInput, decodeErr error) (*approvalOutcome, error) {
	ctx := requestCtx
	approvals := s.approvalService()
	decision := approval.Decision{
		ApprovalID: approvalID, Status: status, Note: input.Note, Input: input.ApprovalInputSubmission,
		InputDecodeErr: decodeErr, CanSubmitInputs: true, RejectReason: "owner rejected approval",
	}
	unlock := approvals.Lock(approvalID)
	keepLock := false
	defer func() {
		if !keepLock {
			unlock()
		}
	}()
	current, err := approvals.Load(ctx, approvalID)
	if err != nil {
		return nil, approvalDecisionFailure(err)
	}
	if visible, visibilityErr := s.approvalVisibleToPrincipal(ctx, principal, current); visibilityErr != nil {
		return nil, approvalFail(http.StatusServiceUnavailable, visibilityErr, func(w http.ResponseWriter) { writeSessionStoreError(w, visibilityErr) })
	} else if !visible {
		return nil, approvalDecisionFailure(approval.ErrNotFound)
	}
	if err := approvals.CheckInputs(current, decision); err != nil {
		// No decision was recorded. A pending form may be corrected or
		// rejected. Never release the key on a replay of a resolved form.
		failure := approvalDecisionFailure(err)
		failure.notSent = current.Status == app.ApprovalStatusPending
		return nil, failure
	}
	if current.InputForm != nil && current.Status != app.ApprovalStatusPending {
		// Reconcile identical submitted values without executing the continuation twice.
		receipt, call, replayErr := approvals.Replay(ctx, current, decision)
		if replayErr != nil {
			return nil, approvalFail(http.StatusServiceUnavailable, replayErr, func(w http.ResponseWriter) { writeApprovalStoreError(w, replayErr) })
		}
		return &approvalOutcome{status: http.StatusOK, body: map[string]any{"approval": receipt, "approval_status": receipt.Status, "tool_call": call, "replayed": true}, approval: current}, nil
	}
	if err := approvals.CheckPending(ctx, current, decision); err != nil {
		if errors.Is(err, approval.ErrResolveOnHost) {
			keepLock = true
			return nil, &happyPlanApprovalPending{approval: current, unlock: unlock}
		}
		return nil, approvalDecisionFailure(err)
	}
	mcpRun, err := approvals.IsMCPRun(ctx, current)
	if err != nil {
		return nil, approvalFail(http.StatusInternalServerError, err, func(w http.ResponseWriter) { writeError(w, http.StatusInternalServerError, err) })
	}
	var workbenchContinuation *workbenchAdmission
	if !mcpRun && status == app.ApprovalStatusRejected {
		// Rejection needs no execution authority, but must not race another
		// approval continuation or a fresh message mutating this session.
		releaseSession := s.tryAdmitSessionMessage(current.SessionID)
		if releaseSession == nil {
			return nil, approvalFail(http.StatusServiceUnavailable, execution.ErrConflict, func(w http.ResponseWriter) { writeWorkbenchAdmissionError(w, execution.ErrConflict) })
		}
		defer releaseSession()
	}
	if !mcpRun && status == app.ApprovalStatusApproved {
		session, found, lookupErr := s.sessionForPrincipal(ctx, principal, current.SessionID)
		if lookupErr != nil {
			return nil, approvalFail(http.StatusServiceUnavailable, lookupErr, func(w http.ResponseWriter) { writeSessionStoreError(w, lookupErr) })
		}
		if !found {
			return nil, approvalFail(http.StatusNotFound, errors.New("session not found"), func(w http.ResponseWriter) { writeError(w, http.StatusNotFound, errors.New("session not found")) })
		}
		// The approved continuation runs to its end even when the approving
		// request is cancelled or its device times out waiting: record,
		// resume and delivery below all use this detached context.
		var finish context.CancelFunc
		ctx, finish = s.detachedExecutionContext()
		defer finish()
		if adapter, ok := agent.DeviceBrowser(requestCtx); ok {
			ctx = agent.WithDeviceBrowser(ctx, adapter)
		}
		workbenchContinuation, err = s.beginWorkbenchContinuation(ctx, workbenchBindingFor(principal, session, ""), current.RunID, true)
		if err != nil {
			return nil, approvalFail(http.StatusServiceUnavailable, err, func(w http.ResponseWriter) { writeWorkbenchAdmissionError(w, err) })
		}
		if workbenchContinuation != nil {
			defer workbenchContinuation.close()
			ctx = workbenchContinuation.context()
		}
	}
	resolved, err := approvals.Record(ctx, current, decision)
	if err != nil {
		return nil, approvalFail(http.StatusServiceUnavailable, err, func(w http.ResponseWriter) { writeApprovalStoreError(w, err) })
	}
	if status == app.ApprovalStatusApproved && mcpRun && s.mcpAccess != nil {
		operation, executionCtx, finishExecution, beginErr := s.mcpAccess.StartApprovalExecution(ctx, resolved.RunID)
		if beginErr != nil {
			s.refreshTrace(ctx, resolved.RunID)
			return &approvalOutcome{status: http.StatusOK, body: map[string]any{
				"approval": resolved, "approval_status": resolved.Status, "execution_status": operation.State,
				"execution_error": beginErr.Error(), "tool_call": nil, "workflow_result": nil, "delivery_receipt": nil,
			}, approval: resolved}, nil
		}
		s.startApprovedMCPExecution(resolved, executionCtx, finishExecution)
		s.refreshTrace(ctx, resolved.RunID)
		return &approvalOutcome{status: http.StatusAccepted, body: map[string]any{
			"approval": resolved, "approval_status": resolved.Status, "execution_status": operation.State,
			"operation": operation, "tool_call": nil, "workflow_result": nil, "delivery_receipt": nil,
		}, approval: resolved}, nil
	}
	var call *app.ToolCall
	var workflowResult *app.WorkflowResult
	var deliveryReceipt *app.DeliveryReceipt
	executionStatus := "not_started"
	resumed := false
	if status == app.ApprovalStatusApproved {
		continuation, err := approvals.Continue(ctx, resolved)
		if err != nil {
			cause := err
			var executionErr *approval.ExecutionError
			if errors.As(err, &executionErr) {
				cause = executionErr.Cause
			}
			return nil, approvalFail(http.StatusBadRequest, cause, func(w http.ResponseWriter) { writeError(w, http.StatusBadRequest, cause) })
		}
		call = &continuation.Call
		executionStatus = "succeeded"
		if continuation.Call.Status.Failed() {
			executionStatus = "failed"
		}
		if continuation.Resumed {
			result := continuation.Result
			resumed = true
			workflowResult = result.WorkflowResult
			if workflowResult != nil {
				executionStatus = string(workflowResult.Status)
			}
			if receipt, err := s.deliverAgentResult(ctx, result); err != nil {
				if workbenchContinuation != nil {
					if finishErr := s.finishWorkbenchMessage(workbenchContinuation, result, nil, err); finishErr != nil {
						return nil, approvalFail(http.StatusServiceUnavailable, finishErr, func(w http.ResponseWriter) { writeConversationError(w, http.StatusServiceUnavailable, finishErr) })
					}
				}
				return nil, approvalFail(http.StatusBadGateway, err, func(w http.ResponseWriter) { writeError(w, http.StatusBadGateway, err) })
			} else {
				deliveryReceipt = receipt
			}
		}
	}
	if status == app.ApprovalStatusRejected {
		rejected, err := approvals.MarkRejected(ctx, resolved, decision.RejectReason)
		if err != nil {
			return nil, approvalFail(http.StatusInternalServerError, err, func(w http.ResponseWriter) { writeError(w, http.StatusInternalServerError, err) })
		}
		call = rejected
	}
	if !resumed {
		if err := approvals.Settle(ctx, resolved.RunID); err != nil {
			return nil, approvalFail(http.StatusInternalServerError, err, func(w http.ResponseWriter) { writeError(w, http.StatusInternalServerError, err) })
		}
	}
	if status == app.ApprovalStatusRejected && mcpRun && s.mcpAccess != nil {
		if err := s.mcpAccess.FailApprovalExecution(ctx, resolved.RunID, "approval_rejected", "The local owner rejected the pending action"); err != nil {
			return nil, approvalFail(http.StatusInternalServerError, err, func(w http.ResponseWriter) { writeError(w, http.StatusInternalServerError, err) })
		}
		executionStatus = string(app.MCPOperationFailed)
	}
	if workbenchContinuation != nil {
		result, found, lookupErr := s.runtime.LookupRunResult(ctx, resolved.SessionID, resolved.RunID)
		if lookupErr != nil || !found {
			return nil, approvalFail(http.StatusServiceUnavailable, errors.New("persisted approval result unavailable"), func(w http.ResponseWriter) {
				writeConversationError(w, http.StatusServiceUnavailable, errors.New("persisted approval result unavailable"))
			})
		}
		if finishErr := s.finishWorkbenchMessage(workbenchContinuation, result, nil, nil); finishErr != nil {
			return nil, approvalFail(http.StatusServiceUnavailable, finishErr, func(w http.ResponseWriter) { writeConversationError(w, http.StatusServiceUnavailable, finishErr) })
		}
	}
	s.refreshTrace(ctx, resolved.RunID)
	return &approvalOutcome{status: http.StatusOK, body: map[string]any{
		"approval": resolved, "approval_status": resolved.Status, "execution_status": executionStatus,
		"tool_call": call, "workflow_result": workflowResult, "delivery_receipt": deliveryReceipt,
	}, approval: resolved}, nil
}

// approvalDecisionFailure maps the approval service's typed errors onto the
// HTTP failures the host WebChat has always received.
func approvalDecisionFailure(err error) *approvalFailure {
	status := http.StatusInternalServerError
	var invalid *approval.InvalidInputError
	switch {
	case errors.Is(err, approval.ErrNotFound):
		status = http.StatusNotFound
	case errors.As(err, &invalid), errors.Is(err, approval.ErrAlreadyResolved), errors.Is(err, approval.ErrInvalidDecision):
		status = http.StatusBadRequest
	case errors.Is(err, approval.ErrInputChanged), errors.Is(err, approval.ErrInputRequired),
		errors.Is(err, approval.ErrMCPNotWaiting), errors.Is(err, approval.ErrMCPUnavailable):
		status = http.StatusConflict
	case errors.Is(err, approval.ErrStoreUnavailable):
		return approvalFail(http.StatusServiceUnavailable, err, func(w http.ResponseWriter) { writeApprovalStoreError(w, err) })
	}
	return approvalFail(status, err, func(w http.ResponseWriter) { writeError(w, status, err) })
}

func (s *Server) startApprovedMCPExecution(approval app.Approval, executionCtx context.Context, finishExecution func()) {
	s.streamWG.Add(1)
	go func() {
		defer s.streamWG.Done()
		defer finishExecution()
		defer s.refreshTrace(executionCtx, approval.RunID)

		executed, err := s.runtime.ExecuteApprovedToolCall(executionCtx, approval)
		if err != nil {
			s.recordMCPApprovalExecutionFailure(executionCtx, approval.RunID, "approval_execution_failed", "Approved tool execution could not be started")
			return
		}
		if err := executionCtx.Err(); err != nil {
			s.failCancelledMCPApprovalExecution(approval.RunID, err)
			return
		}
		if executed.Status.Failed() {
			s.recordMCPApprovalExecutionFailure(executionCtx, approval.RunID, "approval_tool_failed", "The approved tool execution failed")
			return
		}
		result, resumed, err := s.runtime.ResumeRunAfterApproval(executionCtx, approval.SessionID, approval.RunID)
		if err != nil {
			if executionCtx.Err() != nil {
				s.failCancelledMCPApprovalExecution(approval.RunID, executionCtx.Err())
				return
			}
			s.recordMCPApprovalExecutionFailure(executionCtx, approval.RunID, "workflow_resume_failed", "SparkClaw workflow resume failed after approval")
			return
		}
		if !resumed {
			pending, pendingErr := runHasPendingApproval(executionCtx, s.store, approval.RunID)
			if pendingErr != nil {
				slog.Error("failed to load pending MCP approvals", "run_id", approval.RunID, "code", store.StoreErrorCodeOf(pendingErr))
				if err := s.mcpAccess.RestoreApprovalRequired(executionCtx, approval.RunID); err != nil {
					slog.Error("failed to restore MCP approval-required state", "run_id", approval.RunID, "error", err)
				}
				return
			}
			if pending {
				if err := s.mcpAccess.RestoreApprovalRequired(executionCtx, approval.RunID); err != nil {
					slog.Error("failed to restore MCP approval-required state", "run_id", approval.RunID, "error", err)
				}
				return
			}
			if err := s.runtime.CompleteRunIfApprovalsResolved(executionCtx, approval.RunID); err != nil {
				slog.Error("failed to complete MCP run after approval", "run_id", approval.RunID, "error", err)
			}
			s.recordMCPApprovalExecutionFailure(executionCtx, approval.RunID, "workflow_resume_unavailable", "SparkClaw workflow could not continue after approval")
			return
		}
		if err := executionCtx.Err(); err != nil {
			s.failCancelledMCPApprovalExecution(approval.RunID, err)
			return
		}
		if _, err := s.deliverAgentResult(executionCtx, result); err != nil {
			if executionCtx.Err() != nil {
				s.failCancelledMCPApprovalExecution(approval.RunID, executionCtx.Err())
				return
			}
			s.recordMCPApprovalExecutionFailure(executionCtx, approval.RunID, "delivery_failed", "Approved MCP result delivery failed")
			return
		}
		if err := s.mcpAccess.RecordWorkflowResult(executionCtx, result); err != nil {
			slog.Error("failed to record MCP workflow result", "run_id", approval.RunID, "error", err)
		}
	}()
}

func (s *Server) failCancelledMCPApprovalExecution(runID string, err error) {
	code := "approval_execution_cancelled"
	message := "Approved MCP execution was cancelled"
	if errors.Is(err, context.DeadlineExceeded) {
		code = "approval_execution_expired"
		message = "Approved MCP execution exceeded the operation deadline"
	}
	s.recordMCPApprovalExecutionFailure(context.WithoutCancel(s.lifecycleCtx), runID, code, message)
}

func (s *Server) recordMCPApprovalExecutionFailure(ctx context.Context, runID, code, message string) {
	if err := s.mcpAccess.FailApprovalExecution(context.WithoutCancel(ctx), runID, code, message); err != nil {
		slog.Error("failed to persist MCP approval execution failure", "run_id", runID, "code", code, "error", err)
	}
}

func runHasPendingApproval(ctx context.Context, st store.ApprovalRepository, runID string) (bool, error) {
	approvals, err := st.ListApprovals(ctx, app.ApprovalStatusPending)
	if err != nil {
		return false, err
	}
	for _, approval := range approvals {
		if approval.RunID == runID {
			return true, nil
		}
	}
	return false, nil
}

func (s *Server) resolveHappyPlanApproval(w http.ResponseWriter, r *http.Request, approval app.Approval, status app.ApprovalStatus, note string) {
	if s.externalApprovalResolver == nil {
		writeError(w, http.StatusServiceUnavailable, errors.New("Happy approval integration is unavailable"))
		return
	}
	resolvedElsewhere, err := s.externalApprovalResolver.Resolve(r.Context(), approval, status)
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	localStatus := status
	if resolvedElsewhere {
		localStatus = app.ApprovalStatusResolvedElsewhere
		if strings.TrimSpace(note) == "" {
			note = "Happy task was already resolved elsewhere"
		}
	}
	candidate, err := s.store.ResolveApproval(r.Context(), approval.ID, localStatus, note)
	resolved, err := store.ReconcileApprovalWrite(r.Context(), s.store, candidate, err)
	if err != nil {
		writeApprovalStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"approval": resolved, "tool_call": nil, "workflow_result": nil, "delivery_receipt": nil,
	})
}

func (s *Server) findApproval(ctx context.Context, id string) (app.Approval, bool, error) {
	return s.store.GetApproval(ctx, id)
}

func (s *Server) approvalVisibleToRequest(ctx context.Context, r *http.Request, approval app.Approval) (bool, error) {
	return s.approvalVisibleToPrincipal(ctx, principalForRequest(r), approval)
}

func (s *Server) approvalVisibleToPrincipal(ctx context.Context, principal requestPrincipal, approval app.Approval) (bool, error) {
	sessionID := strings.TrimSpace(approval.SessionID)
	if sessionID == "" && strings.TrimSpace(approval.RunID) != "" {
		run, found, err := s.store.GetRun(ctx, approval.RunID)
		if err != nil {
			return false, err
		}
		if found {
			sessionID = run.SessionID
		}
	}
	if sessionID == "" {
		return strings.TrimSpace(principal.ClientID) == "", nil
	}
	_, visible, err := s.sessionForPrincipal(ctx, principal, sessionID)
	return visible, err
}

func (s *Server) lockApproval(id string) func() {
	return s.approvalService().Lock(id)
}

func mergeApprovalArgs(current, patch map[string]any) map[string]any {
	out := map[string]any{}
	for key, value := range current {
		out[key] = value
	}
	for key, value := range patch {
		if strings.HasPrefix(key, "_") {
			continue
		}
		out[key] = value
	}
	return out
}

func writeApprovalStoreError(w http.ResponseWriter, err error) {
	switch store.StoreErrorCodeOf(err) {
	case store.StoreErrorInvalid:
		writeError(w, http.StatusBadRequest, errors.New("approval request is invalid"))
	case store.StoreErrorNotFound:
		writeError(w, http.StatusNotFound, errors.New("approval not found"))
	case store.StoreErrorConflict:
		writeError(w, http.StatusConflict, errors.New("approval changed or was already resolved"))
	case store.StoreErrorCanceled:
		writeError(w, http.StatusRequestTimeout, errors.New("approval request was canceled"))
	case store.StoreErrorTimeout:
		writeError(w, http.StatusGatewayTimeout, errors.New("approval operation timed out"))
	default:
		writeError(w, http.StatusServiceUnavailable, errors.New("approval service is unavailable"))
	}
}

// browserHandoffApprovalPresentation marks the approval box of a browser
// handoff, whose buttons the clients label 已完成 and 取消.
func browserHandoffApprovalPresentation(approval app.Approval) *app.ApprovalPresentation {
	if !agent.BrowserHandoffApproval(approval) {
		return nil
	}
	return &app.ApprovalPresentation{Kind: app.ApprovalPresentationBrowserHandoff, SessionID: approval.SessionID}
}
