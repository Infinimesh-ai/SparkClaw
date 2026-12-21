package agent

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/textlang"
)

// runInterruptedSummary is the owner-visible outcome of a run that a previous
// gateway process left received or executing.
const runInterruptedSummary = "The gateway restarted while this run was in progress; it did not complete."

// runLeftOpen reports whether a run is in a state only an in-process handler
// moves on from: received (saved, not yet routed), routing, executing, or
// between the steps of a workflow.
func runLeftOpen(state string) bool {
	switch state {
	case "received", "routing", "executing", "workflow_step":
		return true
	}
	return false
}

// FailInterruptedRuns terminates every run still marked received or executing
// at startup.
// Workflows execute inside the gateway process, so after a restart no such run
// can still be making progress; without this sweep it would report executing
// forever and LocalMind or JingSi callers would wait on a run nobody drives.
// Approval-pending and browser-login-blocked runs are untouched: their resume
// paths are owner-driven and remain valid across restarts.
func (r Runtime) FailInterruptedRuns(ctx context.Context) (int, error) {
	if r.store == nil {
		return 0, nil
	}
	sessions, err := r.store.ListSessions(ctx)
	if err != nil {
		return 0, fmt.Errorf("list sessions for interrupted runs: %w", err)
	}
	failed := 0
	for _, session := range sessions {
		runs, err := r.store.ListRuns(ctx, session.ID)
		if err != nil {
			return failed, fmt.Errorf("list runs of session %s: %w", session.ID, err)
		}
		for _, run := range runs {
			if !runLeftOpen(run.State) {
				continue
			}
			now := time.Now().UTC()
			run.State = "failed"
			run.CompletedAt = &now
			if run.Summary == "" {
				run.Summary = runInterruptedSummary
			}
			if _, err := r.store.SaveRun(ctx, run); err != nil {
				return failed, fmt.Errorf("fail interrupted run %s: %w", run.ID, err)
			}
			r.addAudit(ctx, app.AuditEvent{
				ID: app.NewID("audit"), Time: now, Type: "run.interrupted_by_restart", SessionID: run.SessionID, RunID: run.ID,
				Actor: "agent", Summary: "Marked a run left open by a previous gateway process as failed",
			})
			r.recordEvidenceInterruptedRun(ctx, run)
			failed++
		}
	}
	return failed, nil
}

// closeRunLeftOpen fails a run that message handling saved and then left with
// an error before finishing it. Without this the conversation reports the run
// as still in progress and refuses new messages until the gateway restarts.
func (r Runtime) closeRunLeftOpen(ctx context.Context, runID, goal string, cause error) {
	if r.store == nil || runID == "" || cause == nil {
		return
	}
	ctx = context.WithoutCancel(ctx)
	run, ok, err := r.store.GetRun(ctx, runID)
	if err != nil || !ok || !runLeftOpen(run.State) {
		return
	}
	if _, err := r.finishRun(ctx, run, runFinish{
		Label: "abandoned", State: "failed", Summary: workflowFailureFallback.text(textlang.IsChinese(goal), false),
		Goal: goal, Trail: runTrailNone, Message: runMessageText,
		AfterSave: func(ctx context.Context, run app.AgentRun) context.Context {
			r.addAudit(ctx, app.AuditEvent{
				SessionID: run.SessionID, RunID: run.ID, Actor: "agent", Type: "run.abandoned_by_error",
				Summary: "Failed a run whose handling returned an error before finishing it", Fields: map[string]any{"error": cause.Error()},
			})
			return ctx
		},
	}); err != nil {
		slog.Warn("could not fail a run left open by an error", "run_id", runID, "error", err)
	}
}
