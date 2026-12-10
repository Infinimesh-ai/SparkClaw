// Package approval owns the approval decision rules shared by every entry
// point: the host WebChat, the link layer, Telegram and WeChat. Entry points
// only map their protocol onto a Decision and the typed errors back.
package approval

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
)

// Repository is the store surface the decision rules read and write.
type Repository interface {
	store.ApprovalRepository
	store.RunRepository
	GetMCPOperation(context.Context, string) (app.MCPOperation, bool, error)
}

// Runtime continues or settles the run behind an approval.
type Runtime interface {
	ExecuteApprovedToolCall(context.Context, app.Approval) (app.ToolCall, error)
	ResumeRunAfterApproval(context.Context, string, string) (agent.Result, bool, error)
	CompleteRunIfApprovalsResolved(context.Context, string) error
}

// Typed decision failures. Entry points map them onto their protocol.
var (
	ErrNotFound         = errors.New("approval not found")
	ErrAlreadyResolved  = errors.New("approval already resolved")
	ErrInvalidDecision  = errors.New("decision must be approved or rejected")
	ErrInputChanged     = errors.New("approval input form changed or unsupported")
	ErrInputRequired    = errors.New("approval requires input values that this entry cannot collect")
	ErrResolveOnHost    = errors.New("Happy plan approvals resolve on the host WebChat")
	ErrMCPNotWaiting    = errors.New("MCP operation is no longer waiting for approval")
	ErrMCPUnavailable   = errors.New("MCP operation is unavailable for this approval")
	ErrStoreUnavailable = errors.New("approval state is temporarily unavailable")
)

// InvalidInputError reports submitted approval inputs that fail the form.
type InvalidInputError struct{ Cause error }

func (e *InvalidInputError) Error() string { return e.Cause.Error() }
func (e *InvalidInputError) Unwrap() error { return e.Cause }

// ExecutionError reports that the approved tool call itself failed to run.
type ExecutionError struct{ Cause error }

func (e *ExecutionError) Error() string { return e.Cause.Error() }
func (e *ExecutionError) Unwrap() error { return e.Cause }

// Decision is one owner decision on one approval.
type Decision struct {
	ApprovalID string
	Status     app.ApprovalStatus
	Note       string
	Input      app.ApprovalInputSubmission
	// InputDecodeErr is a failure to decode the submitted input values; it is
	// fatal only for approvals that carry an input form.
	InputDecodeErr error
	// CanSubmitInputs is false for entries (chat channels) that cannot show an
	// approval input form; approving such an approval is refused.
	CanSubmitInputs bool
	// RejectReason is recorded on the rejected tool call.
	RejectReason string
}

// Continuation is what approving an approval produced.
type Continuation struct {
	Call    app.ToolCall
	Result  agent.Result
	Resumed bool
}

// Outcome is the full result of Decide.
type Outcome struct {
	Approval     app.Approval
	Call         *app.ToolCall
	Continuation *Continuation
}

// Service applies the decision rules. One Service must be shared by all entry
// points so that its per-approval lock serializes them.
type Service struct {
	store   Repository
	runtime Runtime
	now     func() time.Time
	locks   sync.Map
}

func NewService(st Repository, runtime Runtime) *Service {
	return &Service{store: st, runtime: runtime, now: time.Now}
}

// Lock serializes every mutation of one approval across entry points.
func (s *Service) Lock(id string) func() {
	value, _ := s.locks.LoadOrStore(id, &sync.Mutex{})
	mu := value.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}

// Load returns the approval or ErrNotFound.
func (s *Service) Load(ctx context.Context, id string) (app.Approval, error) {
	approval, ok, err := s.store.GetApproval(ctx, strings.TrimSpace(id))
	if err != nil {
		return app.Approval{}, errors.Join(ErrStoreUnavailable, err)
	}
	if !ok {
		return app.Approval{}, ErrNotFound
	}
	return approval, nil
}

// IsMCPRun reports whether the approval belongs to an MCP peer's run.
func (s *Service) IsMCPRun(ctx context.Context, approval app.Approval) (bool, error) {
	run, ok, err := s.store.GetRun(ctx, approval.RunID)
	if err != nil {
		return false, err
	}
	return ok && run.MessageContext != nil && run.MessageContext.MCP != nil, nil
}

// CheckInputs validates the submitted approval inputs against the form. It
// runs before the pending check so an identical resubmission can replay.
func (s *Service) CheckInputs(approval app.Approval, decision Decision) error {
	if approval.InputForm == nil {
		return nil
	}
	if decision.InputDecodeErr != nil {
		return &InvalidInputError{Cause: decision.InputDecodeErr}
	}
	if decision.Status != app.ApprovalStatusApproved {
		return nil
	}
	if !decision.CanSubmitInputs {
		return ErrInputRequired
	}
	if decision.Input.Digest != approval.InputFormDigest || decision.Input.SchemaVersion != app.ApprovalInputSchemaVersion {
		return ErrInputChanged
	}
	if err := app.ValidateApprovalInputs(approval.InputForm, decision.Input.Inputs); err != nil {
		return &InvalidInputError{Cause: err}
	}
	return nil
}

// CheckPending refuses approvals that are no longer pending, MCP approvals
// whose operation stopped waiting, and Happy plan approvals.
func (s *Service) CheckPending(ctx context.Context, approval app.Approval, decision Decision) error {
	if decision.Status != app.ApprovalStatusApproved && decision.Status != app.ApprovalStatusRejected {
		return ErrInvalidDecision
	}
	if approval.Status != app.ApprovalStatusPending {
		return ErrAlreadyResolved
	}
	if decision.Status == app.ApprovalStatusApproved {
		if err := s.CheckMCPOperation(ctx, approval); err != nil {
			return err
		}
	}
	if approval.Source == app.ApprovalSourceHappyTeamPlan {
		return ErrResolveOnHost
	}
	return nil
}

// CheckMCPOperation refuses approving an MCP peer's approval once its
// operation stopped waiting for it.
func (s *Service) CheckMCPOperation(ctx context.Context, approval app.Approval) error {
	run, ok, err := s.store.GetRun(ctx, approval.RunID)
	if err != nil {
		return errors.Join(ErrStoreUnavailable, err)
	}
	if !ok || run.MessageContext == nil || run.MessageContext.MCP == nil {
		return nil
	}
	operation, ok, err := s.store.GetMCPOperation(ctx, run.MessageContext.MCP.OperationID)
	if err != nil {
		return errors.Join(ErrStoreUnavailable, err)
	}
	if !ok || operation.Invocation.RunID != run.ID {
		return ErrMCPUnavailable
	}
	switch operation.State {
	case app.MCPOperationApprovalRequired, app.MCPOperationRunning:
		return nil
	default:
		return ErrMCPNotWaiting
	}
}

// Replay reconciles an identical resubmission of an already decided
// input-form approval without running its continuation twice.
func (s *Service) Replay(ctx context.Context, approval app.Approval, decision Decision) (app.Approval, *app.ToolCall, error) {
	receipt, err := s.store.ResolveApprovalWithInputs(ctx, approval.ID, decision.Status, decision.Note, decision.Input)
	if err != nil {
		return app.Approval{}, nil, err
	}
	call, found, err := s.store.GetToolCall(ctx, approval.ToolCallID)
	if err != nil {
		return app.Approval{}, nil, err
	}
	if !found {
		return receipt, nil, nil
	}
	return receipt, &call, nil
}

// Record persists the decision.
func (s *Service) Record(ctx context.Context, approval app.Approval, decision Decision) (app.Approval, error) {
	candidate, err := s.store.ResolveApprovalWithInputs(ctx, approval.ID, decision.Status, decision.Note, decision.Input)
	return store.ReconcileApprovalWrite(ctx, s.store, candidate, err)
}

// Continue executes the approved tool call and resumes its run.
func (s *Service) Continue(ctx context.Context, approval app.Approval) (Continuation, error) {
	executed, err := s.runtime.ExecuteApprovedToolCall(ctx, approval)
	if err != nil {
		return Continuation{}, &ExecutionError{Cause: err}
	}
	continuation := Continuation{Call: executed}
	result, resumed, err := s.runtime.ResumeRunAfterApproval(ctx, approval.SessionID, approval.RunID)
	if err != nil {
		return continuation, err
	}
	continuation.Result, continuation.Resumed = result, resumed
	return continuation, nil
}

// MarkRejected records the rejection on the approval's tool call.
func (s *Service) MarkRejected(ctx context.Context, approval app.Approval, reason string) (*app.ToolCall, error) {
	call, found, err := s.store.GetToolCall(ctx, approval.ToolCallID)
	if err != nil || !found {
		return nil, err
	}
	if strings.TrimSpace(reason) == "" {
		reason = "owner rejected approval"
	}
	now := s.now().UTC()
	call.Status = app.ToolCallStatusRejected
	call.Error = reason
	call.CompletedAt = &now
	persisted, err := s.store.SaveToolCall(ctx, call)
	persisted, err = store.ReconcileToolCallWrite(ctx, s.store, persisted, err)
	if err != nil {
		return nil, err
	}
	return &persisted, nil
}

// Settle completes the run once none of its approvals remain pending.
func (s *Service) Settle(ctx context.Context, runID string) error {
	return s.runtime.CompleteRunIfApprovalsResolved(ctx, runID)
}

// Decide applies a decision end to end for entries that need no execution
// admission of their own (chat channels). scope, when set, must accept the
// approval; otherwise the approval is reported as not found.
func (s *Service) Decide(ctx context.Context, decision Decision, scope func(app.Approval) bool) (Outcome, error) {
	unlock := s.Lock(decision.ApprovalID)
	defer unlock()
	approval, err := s.Load(ctx, decision.ApprovalID)
	if err != nil {
		return Outcome{}, err
	}
	if scope != nil && !scope(approval) {
		return Outcome{}, ErrNotFound
	}
	if err := s.CheckInputs(approval, decision); err != nil {
		return Outcome{Approval: approval}, err
	}
	if err := s.CheckPending(ctx, approval, decision); err != nil {
		return Outcome{Approval: approval}, err
	}
	resolved, err := s.Record(ctx, approval, decision)
	if err != nil {
		return Outcome{Approval: approval}, fmt.Errorf("record approval decision: %w", err)
	}
	outcome := Outcome{Approval: resolved}
	if decision.Status == app.ApprovalStatusApproved {
		continuation, err := s.Continue(ctx, resolved)
		if err != nil {
			return outcome, err
		}
		outcome.Call = &continuation.Call
		outcome.Continuation = &continuation
		if continuation.Resumed {
			return outcome, nil
		}
	} else {
		call, err := s.MarkRejected(ctx, resolved, decision.RejectReason)
		if err != nil {
			return outcome, err
		}
		outcome.Call = call
	}
	if err := s.Settle(ctx, resolved.RunID); err != nil {
		return outcome, err
	}
	return outcome, nil
}
