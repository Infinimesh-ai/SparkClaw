package jingsiruntime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"time"
)

// The optional executor surfaces. An executor without them serves plain v1
// executions only.
type (
	// ApprovalResolver applies one owner decision and continues the run.
	ApprovalResolver interface {
		ResolveExecutionApproval(context.Context, ExecutionInput, ApprovalDecision) (ExecutionOutput, error)
	}
	// ExecutionDiscarder withdraws whatever an ended execution still waits
	// for, so nothing can be approved after the caller saw it end.
	ExecutionDiscarder interface {
		DiscardExecution(ctx context.Context, executionID string) error
	}
	// ExecutionCleaner deletes the content of an execution whose record
	// passed the retention window.
	ExecutionCleaner interface {
		CleanupExecution(ctx context.Context, executionID string) error
	}
)

type ApprovalDecision struct {
	ApprovalID string
	Approve    bool
	Inputs     json.RawMessage
}

const (
	decisionApprove = "approve"
	decisionReject  = "reject"
)

// approvalResolution is one accepted decision. It is durable before anything
// runs; Applied is set once the executor returned from it.
type approvalResolution struct {
	IdempotencyKey string          `json:"idempotency_key"`
	ApprovalID     string          `json:"approval_id"`
	Decision       string          `json:"decision"`
	Inputs         json.RawMessage `json:"inputs,omitempty"`
	Applied        bool            `json:"applied,omitempty"`
}

// nextResolution returns the oldest decision not yet applied.
func (value *record) nextResolution() *approvalResolution {
	for index := range value.Resolutions {
		if !value.Resolutions[index].Applied {
			resolution := value.Resolutions[index]
			return &resolution
		}
	}
	return nil
}

func (value *record) markApplied(key string) {
	for index := range value.Resolutions {
		if value.Resolutions[index].IdempotencyKey == key {
			value.Resolutions[index].Applied = true
		}
	}
}

// decided reports a decision already accepted for the approval but not yet
// applied. An applied decision whose approval is pending again (its inputs
// were refused) may be followed by a new one.
func (value *record) decided(approvalID string) bool {
	return slices.ContainsFunc(value.Resolutions, func(resolution approvalResolution) bool {
		return resolution.ApprovalID == approvalID && !resolution.Applied
	})
}

func (value *record) pendingApprovals() []Approval {
	pending := make([]Approval, 0, len(value.Approvals))
	for _, approval := range value.Approvals {
		if !value.decided(approval.ID) {
			pending = append(pending, approval)
		}
	}
	return pending
}

func (p *Provider) resolveApproval(w http.ResponseWriter, request *http.Request) {
	var value ApprovalResolveRequest
	if err := decodeRequest(request, &value); err != nil {
		writeProblem(w, http.StatusBadRequest, "request_invalid", "invalid_request", false, 0)
		return
	}
	payload := value.Payload
	inputs, inputsErr := compactInputs(payload.Inputs)
	header := request.Header.Get("Idempotency-Key")
	if validateCommon(value.Protocol, value.Kind, "execution.approval.resolve.request", value.RequestID, value.Authorization) != nil ||
		validateToken("execution id", payload.ExecutionID, 256) != nil || validateToken("approval id", payload.ApprovalID, 256) != nil ||
		validateToken("idempotency key", payload.IdempotencyKey, 256) != nil || header != "" && header != payload.IdempotencyKey ||
		payload.Decision != decisionApprove && payload.Decision != decisionReject || inputsErr != nil {
		writeProblem(w, http.StatusBadRequest, safeRequestID(value.RequestID), "invalid_request", false, 0)
		return
	}
	p.store.mu.Lock()
	recordValue, problem := p.authorizedExecutionLocked(payload.ExecutionID, value.Authorization)
	replay := false
	if problem == "" {
		replay, problem = recordValue.admitResolution(approvalResolution{
			IdempotencyKey: payload.IdempotencyKey, ApprovalID: payload.ApprovalID, Decision: payload.Decision, Inputs: inputs,
		})
	}
	if problem != "" {
		p.store.mu.Unlock()
		writeProblem(w, problemStatus(problem), value.RequestID, problem, false, 0)
		return
	}
	resume := false
	if !replay {
		before := *recordValue
		recordValue.Resolutions = append(slices.Clone(recordValue.Resolutions), approvalResolution{
			IdempotencyKey: payload.IdempotencyKey, ApprovalID: payload.ApprovalID, Decision: payload.Decision, Inputs: inputs,
		})
		recordValue.UpdatedAt = p.tick(recordValue.UpdatedAt)
		if resume = recordValue.State == "approval_required"; resume {
			recordValue.State = "running"
			resumedAt := p.now().UTC()
			recordValue.ResumedAt = &resumedAt
		}
		event := nextEventLocked(recordValue, "approval.resolved")
		event.State, event.ApprovalID, event.Decision = recordValue.State, payload.ApprovalID, payload.Decision
		recordValue.Events = append(slices.Clone(recordValue.Events), event)
		if err := p.store.persistLocked(recordValue); err != nil {
			*recordValue = before
			p.store.mu.Unlock()
			p.logPersistFailure("resolve_approval", payload.ExecutionID, err)
			writeProblem(w, http.StatusServiceUnavailable, value.RequestID, "runtime_unavailable", true, 1000)
			return
		}
	}
	state, updatedAt := recordValue.State, recordValue.UpdatedAt
	p.store.mu.Unlock()
	if resume {
		// The execution was admitted at submit; its continuation is never
		// refused by the queue bound.
		p.reserveQueueSlot(true)
		p.enqueue(payload.ExecutionID)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"protocol": Protocol, "kind": "execution.approval.resolve.result", "request_id": value.RequestID,
		"payload": map[string]any{
			"execution_id": payload.ExecutionID, "approval_id": payload.ApprovalID, "decision": payload.Decision,
			"state": state, "replayed": replay, "updated_at": updatedAt,
		},
	})
}

// admitResolution decides whether a decision is new, a replay of an accepted
// one, or refused with a Problem code.
func (value *record) admitResolution(candidate approvalResolution) (replay bool, problem string) {
	known := false
	for _, existing := range value.Resolutions {
		if existing.IdempotencyKey == candidate.IdempotencyKey {
			if existing.ApprovalID != candidate.ApprovalID || existing.Decision != candidate.Decision || !bytes.Equal(existing.Inputs, candidate.Inputs) {
				return false, "idempotency_conflict"
			}
			return true, ""
		}
		known = known || existing.ApprovalID == candidate.ApprovalID
	}
	pending := slices.ContainsFunc(value.Approvals, func(approval Approval) bool { return approval.ID == candidate.ApprovalID })
	switch {
	case pending && !value.decided(candidate.ApprovalID):
		return false, ""
	case known || pending || isTerminal(value.State) && value.has(CapabilityApproval):
		return false, problemApprovalNotPending
	default:
		return false, "not_found"
	}
}

func (p *Provider) applyResolution(ctx context.Context, input ExecutionInput, resolution approvalResolution) (ExecutionOutput, error) {
	resolver, ok := p.executor.(ApprovalResolver)
	if !ok {
		return ExecutionOutput{}, errors.New("executor cannot resolve approvals")
	}
	return resolver.ResolveExecutionApproval(ctx, input, ApprovalDecision{
		ApprovalID: resolution.ApprovalID, Approve: resolution.Decision == decisionApprove, Inputs: resolution.Inputs,
	})
}

// expireApprovalLocked ends an execution whose authorization ran out while it
// waited for a decision. Plain v1 executions keep waiting, as before.
func (p *Provider) expireApprovalLocked(value *record) {
	if value.State == "approval_required" && value.has(CapabilityApproval) && !value.Authorization.DeadlineAt.After(p.now().UTC()) {
		// The wait may have been long: record the end when it happened.
		value.UpdatedAt = p.tick(value.UpdatedAt)
		p.finishLocked(value, "timed_out", "")
	}
}

// executionMaintenanceTimeout bounds one discard or cleanup call.
const executionMaintenanceTimeout = 30 * time.Second

func (p *Provider) maintenanceContext() (context.Context, context.CancelFunc) {
	p.lifecycleMu.RLock()
	ctx := p.lifecycle
	p.lifecycleMu.RUnlock()
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithTimeout(context.WithoutCancel(ctx), executionMaintenanceTimeout)
}

// discardExecution runs in its own goroutine because callers hold the store
// lock and the executor may use a database.
func (p *Provider) discardExecution(executionID string) {
	discarder, ok := p.executor.(ExecutionDiscarder)
	if !ok {
		return
	}
	p.wg.Add(1)
	go func() {
		defer p.wg.Done()
		ctx, cancel := p.maintenanceContext()
		defer cancel()
		if err := discarder.DiscardExecution(ctx, executionID); err != nil {
			p.logger.Error("jingsi runtime execution discard failed", "execution_id", executionID, "error", err)
		}
	}()
}

func (p *Provider) cleanupExecution(executionID string) error {
	cleaner, ok := p.executor.(ExecutionCleaner)
	if !ok || executionID == "" {
		return nil
	}
	ctx, cancel := p.maintenanceContext()
	defer cancel()
	return cleaner.CleanupExecution(ctx, executionID)
}

// tick returns the provider clock, kept strictly after the previous update.
func (p *Provider) tick(previous time.Time) time.Time {
	next := nextTime(previous)
	if now := p.now().UTC(); now.After(next) {
		return now
	}
	return next
}
