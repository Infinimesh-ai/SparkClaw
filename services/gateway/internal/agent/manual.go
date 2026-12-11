package agent

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/policy"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolspec"
)

// ManualInvocation is the outcome of an owner-initiated tool call. Exactly one
// of the terminal shapes holds: Result is set when the tool executed, and
// Approval is set when the call was parked awaiting owner approval (for
// notify.ask_approval both are set — the approval request is the result).
type ManualInvocation struct {
	Call     app.ToolCall
	Approval *app.Approval
	Result   any
}

// ErrManualToolNotFound reports that the requested tool has no definition.
var ErrManualToolNotFound = errors.New("tool not found")

// ManualArgumentError reports that the arguments failed schema validation.
type ManualArgumentError struct{ Err error }

func (e ManualArgumentError) Error() string { return e.Err.Error() }
func (e ManualArgumentError) Unwrap() error { return e.Err }

// ManualInvocationDenied reports a policy denial. The blocked call and run
// have already been persisted.
type ManualInvocationDenied struct{ Reason string }

func (e ManualInvocationDenied) Error() string { return e.Reason }

// ManualExecutionError reports a tool execution failure. The failed call and
// run have already been persisted.
type ManualExecutionError struct{ Err error }

func (e ManualExecutionError) Error() string { return e.Err.Error() }
func (e ManualExecutionError) Unwrap() error { return e.Err }

// InvokeToolManually runs one tool outside an agent run on behalf of the
// owner: policy evaluation, approval parking, execution, observation
// compression/archival, and run/tool-call persistence — the same flow the
// agent loop applies, so the manual HTTP path cannot drift from it.
func (r Runtime) InvokeToolManually(ctx context.Context, name string, args map[string]any, sessionID string) (ManualInvocation, error) {
	if args == nil {
		args = map[string]any{}
	}
	def, ok := r.tools.Definition(name)
	if !ok {
		return ManualInvocation{}, fmt.Errorf("%w: %q", ErrManualToolNotFound, name)
	}
	if err := r.tools.Validate(name, args); err != nil {
		return ManualInvocation{}, ManualArgumentError{Err: err}
	}
	runID := app.NewID("manual")
	now := time.Now().UTC()
	call := app.ToolCall{
		ID:        app.NewID("tc"),
		SessionID: sessionID,
		RunID:     runID,
		Tool:      name,
		Risk:      def.Risk,
		Status:    app.ToolCallStatusStarted,
		Arguments: args,
		StartedAt: now,
	}
	ctx = r.executionEvidenceContext(ctx, app.AgentRun{ID: runID, SessionID: sessionID, State: "received", Risk: def.Risk, StartedAt: now})
	defer r.finishUnsealedEvidence(ctx, runID)
	r.recordEvidenceManualRequest(ctx, call)
	decision := r.policy.Decide(def, args, app.PolicyExecutionContext{})
	if !decision.Allowed {
		done := time.Now().UTC()
		if _, err := r.saveRun(ctx, app.AgentRun{
			ID:          runID,
			SessionID:   sessionID,
			State:       "failed",
			Risk:        def.Risk,
			StartedAt:   now,
			CompletedAt: &done,
			Summary:     decision.Reason,
		}); err != nil {
			return ManualInvocation{}, fmt.Errorf("persist denied manual run: %w", err)
		}
		call.Status = app.ToolCallStatusBlocked
		call.Error = decision.Reason
		call.CompletedAt = &done
		if _, err := r.saveToolCall(ctx, call); err != nil {
			return ManualInvocation{}, fmt.Errorf("persist denied manual tool call: %w", err)
		}
		return ManualInvocation{Call: call}, ManualInvocationDenied{Reason: decision.Reason}
	}
	if admission, ok := manualArgumentAdmissionFor(name, args); ok {
		bound, admissionErr := admission.Admit(ctx, r, sessionID, runID, args)
		if admissionErr != nil {
			done := time.Now().UTC()
			call.Status, call.Error, call.CompletedAt = app.ToolCallStatusFailed, admissionErr.Error(), &done
			call.ErrorCode = string(app.ToolErrorCodeFrom(admissionErr))
			if _, saveErr := r.saveRun(ctx, app.AgentRun{ID: runID, SessionID: sessionID, State: "failed", Risk: def.Risk, StartedAt: now, CompletedAt: &done, Summary: admissionErr.Error()}); saveErr != nil {
				return ManualInvocation{}, fmt.Errorf("persist failed Sent admission run: %w", saveErr)
			}
			if _, saveErr := r.saveToolCall(ctx, call); saveErr != nil {
				return ManualInvocation{}, fmt.Errorf("persist failed Sent admission call: %w", saveErr)
			}
			return ManualInvocation{Call: call}, ManualExecutionError{Err: admissionErr}
		}
		args, call.Arguments = bound, bound
	}
	pptxMutation := r.tools.IsPPTXMutationTool(name, args)
	pptxVisualWarning := ""
	if pptxMutation {
		binding, prepareErr := r.tools.PreparePPTXCandidate(ctx, name, args, sessionID, runID)
		if prepareErr != nil {
			done := time.Now().UTC()
			call.Status = app.ToolCallStatusFailed
			call.Error = prepareErr.Error()
			call.ErrorCode = string(app.ToolErrorCodeFrom(prepareErr))
			call.CompletedAt = &done
			if _, saveErr := r.saveToolCall(ctx, call); saveErr != nil {
				return ManualInvocation{}, fmt.Errorf("persist failed manual PPTX preparation: %w", saveErr)
			}
			if _, saveErr := r.saveRun(ctx, app.AgentRun{
				ID: runID, SessionID: sessionID, State: "failed", Risk: def.Risk,
				StartedAt: now, CompletedAt: &done, Summary: prepareErr.Error(),
			}); saveErr != nil {
				return ManualInvocation{}, fmt.Errorf("persist failed manual PPTX run: %w", saveErr)
			}
			return ManualInvocation{Call: call}, ManualExecutionError{Err: prepareErr}
		}
		args = toolhub.AttachPPTXSealedCandidate(args, binding)
		call.Arguments = args
		pptxVisualWarning, prepareErr = r.tools.PPTXSealedCandidateWarningSummary(ctx, args)
		if prepareErr != nil {
			return ManualInvocation{}, fmt.Errorf("load sealed PPTX visual warning: %w", prepareErr)
		}
	}
	if name == toolspec.NotifyAskApproval {
		summary, _ := args["summary"].(string)
		reason, _ := args["reason"].(string)
		if reason == "" {
			reason = "Manual confirmation requested."
		}
		if _, err := r.saveRun(ctx, app.AgentRun{
			ID:        runID,
			SessionID: sessionID,
			State:     "approval_pending",
			Risk:      def.Risk,
			StartedAt: now,
			Summary:   summary,
		}); err != nil {
			return ManualInvocation{}, fmt.Errorf("persist manual approval run: %w", err)
		}
		approval := app.Approval{
			ID:                 app.NewID("ap"),
			Source:             app.ApprovalSourceTool,
			SessionID:          sessionID,
			RunID:              runID,
			ToolCallID:         call.ID,
			Tool:               name,
			Risk:               def.Risk,
			Status:             app.ApprovalStatusPending,
			Summary:            summary,
			Reason:             reason,
			Resources:          []string{},
			Arguments:          args,
			ArgumentsImmutable: def.ArgumentsImmutable,
			CreatedAt:          time.Now().UTC(),
		}
		call.Status = app.ToolCallStatusApprovalPending
		call.ApprovalID = approval.ID
		if _, err := r.saveToolCall(ctx, call); err != nil {
			return ManualInvocation{}, fmt.Errorf("persist manual approval tool call: %w", err)
		}
		persistedApproval, saveErr := r.saveApproval(ctx, approval)
		if saveErr != nil {
			return ManualInvocation{}, fmt.Errorf("persist manual approval: %w", saveErr)
		}
		approval = persistedApproval
		return ManualInvocation{
			Call:     call,
			Approval: &approval,
			Result: map[string]any{
				"status":      "approval_requested",
				"approval_id": approval.ID,
				"tool_call":   call.ID,
			},
		}, nil
	}
	if decision.RequiresApproval {
		if err := validateApprovalArgumentPersistence(def, toolhub.PPTXPublicArguments(args)); err != nil {
			done := time.Now().UTC()
			call.Status = app.ToolCallStatusBlocked
			call.Error = err.Error()
			call.ErrorCode = string(app.ToolErrorCodeFrom(err))
			call.Arguments = redactedRejectedApprovalArguments(args)
			call.CompletedAt = &done
			if _, saveErr := r.saveToolCall(ctx, call); saveErr != nil {
				return ManualInvocation{}, fmt.Errorf("persist unsafe manual tool call: %w", saveErr)
			}
			if _, saveErr := r.saveRun(ctx, app.AgentRun{
				ID: runID, SessionID: sessionID, State: "failed", Risk: def.Risk,
				StartedAt: now, CompletedAt: &done, Summary: err.Error(),
			}); saveErr != nil {
				return ManualInvocation{}, fmt.Errorf("persist unsafe manual run: %w", saveErr)
			}
			return ManualInvocation{Call: call}, ManualExecutionError{Err: err}
		}
		if _, err := r.saveRun(ctx, app.AgentRun{
			ID:        runID,
			SessionID: sessionID,
			State:     "approval_pending",
			Risk:      def.Risk,
			StartedAt: now,
			Summary:   "Manual tool invocation requires approval: " + name,
		}); err != nil {
			return ManualInvocation{}, fmt.Errorf("persist pending manual run: %w", err)
		}
		approvalArgs := args
		if verifier, ok := policy.VerifierDecision(def, decision, time.Now().UTC()); ok {
			approvalArgs = policy.AttachVerifier(args, verifier)
			call.Arguments = approvalArgs
			r.addAudit(ctx, app.AuditEvent{
				SessionID: sessionID,
				RunID:     runID,
				Actor:     "verifier",
				Type:      "verifier.deep_check",
				Summary:   "Deep verifier queued owner confirmation for " + name,
				Fields: map[string]any{
					"tool":          name,
					"risk":          def.Risk,
					"verdict":       "ask_user",
					"requires_deep": decision.RequiresDeep,
					"manual":        true,
				},
			})

		}
		approvalSummaryText := "Manual tool invocation requires approval: " + name
		if pptxVisualWarning != "" {
			approvalSummaryText += " " + pptxVisualWarning
		}
		approval := app.Approval{
			ID:                 app.NewID("ap"),
			Source:             app.ApprovalSourceTool,
			SessionID:          sessionID,
			RunID:              runID,
			ToolCallID:         call.ID,
			Tool:               name,
			Risk:               def.Risk,
			Status:             app.ApprovalStatusPending,
			Summary:            approvalSummaryText,
			Reason:             decision.Reason,
			Resources:          decision.Resources,
			Arguments:          approvalArgs,
			ArgumentsImmutable: def.ArgumentsImmutable,
			CreatedAt:          time.Now().UTC(),
		}
		call.Status = app.ToolCallStatusApprovalPending
		call.ApprovalID = approval.ID
		if _, err := r.saveToolCall(ctx, call); err != nil {
			return ManualInvocation{}, fmt.Errorf("persist pending manual tool call: %w", err)
		}
		persistedApproval, saveErr := r.saveApproval(ctx, approval)
		if saveErr != nil {
			return ManualInvocation{}, fmt.Errorf("persist pending manual approval: %w", saveErr)
		}
		approval = persistedApproval
		return ManualInvocation{Call: call, Approval: &approval}, nil
	}
	var (
		output toolhub.Result
		err    error
	)
	ctx = r.beginEvidenceToolCall(ctx, call)
	if pptxMutation {
		output, err = r.tools.PublishSealedPPTXCandidate(ctx, name, args, sessionID, runID)
	} else {
		output, err = r.tools.Execute(ctx, name, args, sessionID, runID)
	}
	done := time.Now().UTC()
	call.CompletedAt = &done
	if err != nil {
		if _, saveErr := r.saveRun(ctx, app.AgentRun{
			ID:          runID,
			SessionID:   sessionID,
			State:       "failed",
			Risk:        def.Risk,
			StartedAt:   now,
			CompletedAt: &done,
			Summary:     err.Error(),
		}); saveErr != nil {
			return ManualInvocation{}, fmt.Errorf("persist failed manual run: %w", saveErr)
		}
		call.Status = app.ToolCallStatusFailed
		call.Error = err.Error()
		call.ErrorCode = string(app.ToolErrorCodeFrom(err))
		call.Result = output.Output
		if call.Result != nil {
			call.ObservationRef = store.ArchiveToolObservation(ctx, r.store, r.artifacts, call, archiveOutput(output, call.Result))
			call.ObservationSummary = adaptToolResult(toolResultAdapterInput{Call: call, Output: call.Result, Err: err, ObservationRef: call.ObservationRef, MaxBytes: r.observationSummaryLimit()})
		}
		if _, saveErr := r.saveToolCall(ctx, call); saveErr != nil {
			return ManualInvocation{}, fmt.Errorf("persist failed manual tool call: %w", saveErr)
		}
		return ManualInvocation{Call: call, Result: output.Output}, ManualExecutionError{Err: err}
	}
	call.Status = app.ToolCallStatusCompleted
	call.Result = output.Output
	r.recordEvidenceDocumentOutputs(ctx, call)
	call.ObservationSummary = CompressObservation(name, output.Output, r.observationSummaryLimit())
	call.ObservationRef = store.ArchiveToolObservation(ctx, r.store, r.artifacts, call, archiveOutput(output, call.Result))
	if _, err := r.saveRun(ctx, app.AgentRun{
		ID:          runID,
		SessionID:   sessionID,
		State:       "completed",
		Risk:        def.Risk,
		StartedAt:   now,
		CompletedAt: &done,
		Summary:     call.ObservationSummary,
	}); err != nil {
		return ManualInvocation{}, fmt.Errorf("persist completed manual run: %w", err)
	}
	// The call references this run in PostgreSQL, just as on failure paths.
	if _, err := r.saveToolCall(ctx, call); err != nil {
		return ManualInvocation{}, fmt.Errorf("persist completed manual tool call: %w", err)
	}
	return ManualInvocation{Call: call, Result: output.Output}, nil
}
