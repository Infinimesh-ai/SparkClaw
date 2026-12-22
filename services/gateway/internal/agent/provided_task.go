package agent

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/jingsiscope"
)

// A provided task is one JingSi Runtime execution. SparkClaw runs that single
// task: it loads no history from its own store, uses only the conversation
// background submitted with the task, and records no cross-task episode.

func providedTaskRun(run app.AgentRun) bool {
	return run.MessageContext != nil && run.MessageContext.Source.Adapter == jingsiscope.AdapterID
}

// providedInvocationHistory presents the submitted background where a
// conversation's history would be, so routing and execution resolve
// references against it. It issues no store query.
func (r Runtime) providedInvocationHistory(run app.AgentRun) invocationHistory {
	provided := run.MessageContext.ProvidedConversation
	if len(provided) == 0 {
		return invocationHistory{}
	}
	messages := make([]app.Message, 0, len(provided))
	for _, message := range provided {
		messages = append(messages, app.Message{
			SessionID: run.SessionID, Role: message.Role, Content: message.Content, CreatedAt: message.At,
		})
	}
	return invocationHistory{
		// Candidates are newest first, as the repository returns them.
		MessageCandidates: reverseMessages(messages),
		Selected: agentContextSnapshot{
			Messages:     recentContextMessages(messages, run.ID, defaultContextMessageLimit),
			MessageRunes: r.contextMessageRunes(),
			Provided:     true,
		},
	}
}

// ToolActivity is the coarse progress of one tool call.
type ToolActivity string

const (
	ToolActivityStarted   ToolActivity = "started"
	ToolActivityCompleted ToolActivity = "completed"
	ToolActivityFailed    ToolActivity = "failed"
)

type toolActivityKey struct{}

// WithToolActivity observes the tool calls of the run executed under ctx. The
// observer receives the tool name only, never arguments or results.
func WithToolActivity(ctx context.Context, observe func(tool string, activity ToolActivity)) context.Context {
	return context.WithValue(ctx, toolActivityKey{}, observe)
}

func reportToolActivity(ctx context.Context, tool string, activity ToolActivity) {
	if observe, ok := ctx.Value(toolActivityKey{}).(func(string, ToolActivity)); ok && observe != nil {
		observe(tool, activity)
	}
}

type resumeStreamKey struct{}

// WithResumeStream streams the final answer of a run that ctx resumes after
// an approval. Without it a resumed run does not stream.
func WithResumeStream(ctx context.Context, emit StreamHandler) context.Context {
	return context.WithValue(ctx, resumeStreamKey{}, emit)
}

func resumeStream(ctx context.Context) StreamHandler {
	emit, _ := ctx.Value(resumeStreamKey{}).(StreamHandler)
	return emit
}

// ExternalSendApproval reports an approval that releases a result to an
// endpoint outside the current conversation.
func ExternalSendApproval(approval app.Approval) bool {
	return workflowprofile.CleanOptionalString(approval.Arguments["message_control_action"]) == externalSendApprovalAction
}

var errProvidedTaskEnded = errors.New("the task ended before this action was decided")

// DiscardProvidedTask withdraws the pending approvals of a provided task that
// its caller already saw end, and cancels the run that waited for them.
func (r Runtime) DiscardProvidedTask(ctx context.Context, runID string) error {
	run, found, err := r.store.GetRun(ctx, runID)
	if err != nil {
		return fmt.Errorf("load discarded run: %w", err)
	}
	if !found || !providedTaskRun(run) {
		return nil
	}
	if err := r.stopPendingApprovals(ctx, runID, errProvidedTaskEnded); err != nil {
		return err
	}
	if !runStateWaitsForOwner(run.State) {
		return nil
	}
	_, err = r.finishRun(ctx, run, runFinish{
		Label: "discarded", State: "cancelled", Summary: run.Summary, Now: time.Now().UTC(), Trail: runTrailNone,
	})
	return err
}
