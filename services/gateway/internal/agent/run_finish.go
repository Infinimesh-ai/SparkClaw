package agent

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/clarification"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/modelrouter"
)

// runStateWaitsForOwner reports a run state that pauses for the owner. Such a
// run has no completion time; every other final state completes the run.
func runStateWaitsForOwner(state string) bool {
	return state == "approval_pending" || state == "browser_login_blocked"
}

// setRunState records a run's final state and its completion time.
func setRunState(run *app.AgentRun, state string, now time.Time) {
	run.State = state
	if runStateWaitsForOwner(state) {
		run.CompletedAt = nil
		return
	}
	run.CompletedAt = &now
}

// workflowRunState decides the final state of a run from its workflow and
// the typed outcome of the execution that just ended (E2).
func workflowRunState(run app.AgentRun, execution workflowprofile.StageResult) string {
	switch {
	case execution.BrowserLoginBlock != nil:
		return "browser_login_blocked"
	case len(execution.Approvals) > 0:
		return "approval_pending"
	case execution.Cancelled:
		return "cancelled"
	case run.Workflow != nil && run.Workflow.Status == app.WorkflowStatusBlocked:
		return "blocked"
	case execution.BlockedAnswer && strings.TrimSpace(execution.FinalAnswer) != "":
		return "blocked"
	case run.Workflow != nil && run.Workflow.Status == app.WorkflowStatusSucceeded && !execution.Halted:
		return "completed"
	default:
		return "failed"
	}
}

func finalizeWorkflowRunState(run *app.AgentRun, execution workflowprofile.StageResult, now time.Time) {
	setRunState(run, workflowRunState(*run, execution), now)
}

// resumedWorkflowRunState decides the final state of a run whose persisted
// workflow continued after an approval or a browser handoff. A login that
// blocks it again and a cancellation keep their states, as in
// workflowRunState; any other unfinished outcome is blocked.
func resumedWorkflowRunState(run app.AgentRun, execution workflowprofile.StageResult) string {
	switch {
	case execution.BrowserLoginBlock != nil:
		return "browser_login_blocked"
	case len(execution.Approvals) > 0:
		return "approval_pending"
	case execution.Cancelled:
		return "cancelled"
	case run.Workflow.Status == app.WorkflowStatusSucceeded:
		return "completed"
	default:
		return "blocked"
	}
}

// runFinishRecords selects the tool calls, approvals and feedback that the
// episode and the trace of a finished run carry.
type runFinishRecords int

const (
	// runRecordsStored loads the run's tool calls, approvals and feedback
	// after the run is saved.
	runRecordsStored runFinishRecords = iota
	// runRecordsGivenCalls uses runFinish.ToolCalls as the run's tool calls
	// and loads its approvals and feedback after the run is saved.
	runRecordsGivenCalls
	// runRecordsNone records no tool calls, approvals or feedback.
	runRecordsNone
)

// runFinishTrail selects what a finished run leaves besides its record and
// its assistant message.
type runFinishTrail int

const (
	// runTrailEpisodeAndTrace saves an episode summary and writes the trace.
	runTrailEpisodeAndTrace runFinishTrail = iota
	// runTrailTraceOnly writes the trace without an episode summary.
	runTrailTraceOnly
	// runTrailNone leaves neither an episode summary nor a trace.
	runTrailNone
)

// runFinishMessage selects how the assistant message of a finished run is
// built.
type runFinishMessage int

const (
	// runMessageNone persists no assistant message.
	runMessageNone runFinishMessage = iota
	// runMessageText persists the summary as plain text, with
	// runFinish.Clarification attached.
	runMessageText
	// runMessageProjected projects the summary through the workflow result.
	runMessageProjected
	// runMessageProjectedUnlessEndpointMedia is runMessageProjected, except
	// that an endpoint media publication persists no message.
	runMessageProjectedUnlessEndpointMedia
	// runMessagePresented projects the summary through the workflow result,
	// or through runFinish.Presentation when the run has none.
	runMessagePresented
)

// runFinish describes how one path ends a run. finishRun applies the same
// sequence to every path; the fields name each place where paths differ.
type runFinish struct {
	// Label names the path in wrapped errors.
	Label   string
	State   string
	Summary string
	Now     time.Time
	// Goal is the request the episode summary records.
	Goal      string
	Records   runFinishRecords
	ToolCalls []app.ToolCall
	Trail     runFinishTrail
	// Chat is the model result the trace and execution evidence record.
	Chat modelrouter.ChatResult
	// AfterSave runs once the run is saved; the context it returns carries
	// the rest of the sequence.
	AfterSave func(context.Context, app.AgentRun) context.Context
	// Result builds the workflow result; nil leaves the run without one.
	Result        func(context.Context, app.AgentRun) (*app.WorkflowResult, error)
	Message       runFinishMessage
	Clarification *clarification.Record
	Presentation  func(context.Context, app.AgentRun) (*app.WorkflowResult, error)
	// AfterMessage runs after the message step, before the trace.
	AfterMessage func(context.Context, app.AgentRun)
}

// finishedRun is what finishRun persisted.
type finishedRun struct {
	Run            app.AgentRun
	Message        app.Message
	WorkflowResult *app.WorkflowResult
	// ToolCalls and Approvals are the records the episode and trace carry.
	ToolCalls []app.ToolCall
	Approvals []app.Approval
}

// finishRun ends a run: it records the final state and summary, saves the
// run, saves the episode summary, builds the workflow result, persists the
// assistant message and writes the trace.
func (r Runtime) finishRun(ctx context.Context, run app.AgentRun, finish runFinish) (finishedRun, error) {
	now := finish.Now
	if now.IsZero() {
		now = time.Now().UTC()
	}
	setRunState(&run, finish.State, now)
	run.Summary = finish.Summary
	var err error
	if run, err = r.saveRun(ctx, run); err != nil {
		return finishedRun{}, fmt.Errorf("persist %s run: %w", finish.Label, err)
	}
	if finish.AfterSave != nil {
		ctx = finish.AfterSave(ctx, run)
	}
	finished := finishedRun{Run: run}
	var feedback []app.RunFeedback
	if finish.Trail != runTrailNone && finish.Records != runRecordsNone {
		if finish.Records == runRecordsGivenCalls {
			finished.ToolCalls = finish.ToolCalls
		} else {
			storedToolCalls, err := r.store.ListToolCalls(ctx, run.SessionID)
			if err != nil {
				return finishedRun{}, fmt.Errorf("load %s tool calls: %w", finish.Label, err)
			}
			finished.ToolCalls = toolCallsForRun(storedToolCalls, run.ID)
		}
		storedApprovals, err := r.store.ListApprovals(ctx, "")
		if err != nil {
			return finishedRun{}, fmt.Errorf("load %s approvals: %w", finish.Label, err)
		}
		finished.Approvals = approvalsForRun(storedApprovals, run.ID)
		if feedback, err = r.store.ListRunFeedback(ctx, run.ID); err != nil {
			return finishedRun{}, fmt.Errorf("load %s feedback: %w", finish.Label, err)
		}
	}
	var episode *app.EpisodeSummary
	if finish.Trail == runTrailEpisodeAndTrace {
		summary := summarizeEpisode(finish.Goal, run, finished.ToolCalls, finished.Approvals, run.Summary, now)
		if _, err := r.store.SaveEpisodeSummary(ctx, summary); err != nil {
			return finishedRun{}, fmt.Errorf("persist %s episode: %w", finish.Label, err)
		}
		episode = &summary
	}
	if finish.Result != nil {
		if finished.WorkflowResult, err = finish.Result(ctx, run); err != nil {
			return finishedRun{}, err
		}
	}
	if finish.Message != runMessageNone {
		if finished.Message, err = r.persistFinishedRunMessage(ctx, run, finish, finished.WorkflowResult, now); err != nil {
			return finishedRun{}, fmt.Errorf("persist %s response: %w", finish.Label, err)
		}
	}
	if finish.AfterMessage != nil {
		finish.AfterMessage(ctx, run)
	}
	if finish.Trail != runTrailNone {
		r.writeTrace(ctx, run, finish.Chat, finished.ToolCalls, finished.Approvals, feedback, episode)
	}
	return finished, nil
}

func (r Runtime) persistFinishedRunMessage(ctx context.Context, run app.AgentRun, finish runFinish, result *app.WorkflowResult, now time.Time) (app.Message, error) {
	message := app.Message{SessionID: run.SessionID, RunID: run.ID, Role: "assistant", Content: run.Summary, CreatedAt: now}
	switch finish.Message {
	case runMessageText:
		message.Clarification = finish.Clarification
	case runMessageProjected:
		message = r.messageWithWorkflowResult(message, result)
	case runMessageProjectedUnlessEndpointMedia:
		return r.persistWorkflowAssistantMessage(ctx, run, result, now)
	case runMessagePresented:
		presentation := result
		if presentation == nil && finish.Presentation != nil {
			var err error
			if presentation, err = finish.Presentation(ctx, run); err != nil {
				return app.Message{}, err
			}
		}
		message = r.messageWithWorkflowResult(message, presentation)
	}
	return r.store.AddMessage(ctx, message)
}
