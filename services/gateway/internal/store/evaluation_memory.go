package store

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

// memoryEvalRunRecords is evalRunRecords over the MemoryStore maps; callers
// hold s.mu.
type memoryEvalRunRecords struct{ s *MemoryStore }

func (m memoryEvalRunRecords) getEvalRun(id string) (app.EvalRun, bool, error) {
	run, ok := m.s.evalRuns[id]
	return run, ok, nil
}

func (m memoryEvalRunRecords) listEvalRuns() ([]app.EvalRun, error) {
	out := []app.EvalRun{}
	for _, run := range m.s.evalRuns {
		out = append(out, run)
	}
	slices.SortFunc(out, func(a, b app.EvalRun) int {
		if order := b.StartedAt.Compare(a.StartedAt); order != 0 {
			return order
		}
		return strings.Compare(a.ID, b.ID)
	})
	return out, nil
}

func (m memoryEvalRunRecords) putEvalRun(run app.EvalRun) error {
	m.s.evalRuns[run.ID] = cloneEvalRun(run)
	return nil
}

func (m memoryEvalRunRecords) appendEvalLifecycle(lifecycle evalLifecycle) error {
	m.s.appendAuditLocked(lifecycle.Type, "", "", "evaluator", lifecycle.Summary, lifecycle.AuditFields)
	m.s.appendEventLocked(lifecycle.Type, "", lifecycle.Run.ID, lifecycle.Run)
	return nil
}

func (s *MemoryStore) SaveEvalRun(ctx context.Context, run app.EvalRun) (app.EvalRun, error) {
	ctx, cancel := operationContext(ctx, OperationEvaluationSave, s.operationTimeouts)
	defer cancel()
	if err := operationContextError(OperationEvaluationSave, ctx); err != nil {
		return app.EvalRun{}, err
	}
	now := time.Now().UTC()
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := operationContextError(OperationEvaluationSave, ctx); err != nil {
		return app.EvalRun{}, err
	}
	return saveEvalRun(memoryEvalRunRecords{s}, run, now)
}

func (s *MemoryStore) GetEvalRun(ctx context.Context, id string) (app.EvalRun, bool, error) {
	ctx, cancel := operationContext(ctx, OperationEvaluationGet, s.operationTimeouts)
	defer cancel()
	if err := operationContextError(OperationEvaluationGet, ctx); err != nil {
		return app.EvalRun{}, false, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if err := operationContextError(OperationEvaluationGet, ctx); err != nil {
		return app.EvalRun{}, false, err
	}
	return getEvalRun(memoryEvalRunRecords{s}, id)
}

func (s *MemoryStore) ListEvalRuns(ctx context.Context) ([]app.EvalRun, error) {
	ctx, cancel := operationContext(ctx, OperationEvaluationList, s.operationTimeouts)
	defer cancel()
	if err := operationContextError(OperationEvaluationList, ctx); err != nil {
		return nil, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if err := operationContextError(OperationEvaluationList, ctx); err != nil {
		return nil, err
	}
	return listEvalRuns(memoryEvalRunRecords{s})
}
