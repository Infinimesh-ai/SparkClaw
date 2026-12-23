// Composition of the agent core with agent/goals: the goal API of the agent
// package and the adapters of the goal run (agent/goals RunAction and
// RunFromMainChat) to the core's Result.
package agent

import (
	"context"
	"errors"
	"time"

	goalworkflow "github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/goals"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/goal"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
)

// GoalRunTimeout is the time budget of one goal run: the scheduler's job
// timeout, unchanged this phase (design 5.4). Tests shorten it.
var GoalRunTimeout = 5 * time.Minute

// GoalAction is a typed goal operation that skips intent routing (agent/goals).
type GoalAction = goalworkflow.Action

// GoalBackend gives the goal workflow its document store, Info search and
// the conversation side of creating a goal from the main chat (agent/goals).
type GoalBackend = goalworkflow.Backend

var pickText = goalworkflow.PickText

type goalActionKey struct{}

// WithGoalAction binds a typed goal action to the next message handled
// under ctx.
func WithGoalAction(ctx context.Context, action GoalAction) context.Context {
	return context.WithValue(ctx, goalActionKey{}, action)
}

func goalActionFrom(ctx context.Context) (GoalAction, bool) {
	action, ok := ctx.Value(goalActionKey{}).(GoalAction)
	return action, ok && action.GoalID != ""
}

// WithGoals enables the 目标 workflow.
func (r Runtime) WithGoals(backend GoalBackend) Runtime {
	r.goals = backend
	return r
}

// GoalBackend is the backend given to WithGoals, or nil.
func (r Runtime) GoalBackend() GoalBackend { return r.goals }

// HandleGoalAction runs one typed goal action in sessionID. content is the
// owner's text, or the check marker of an input-free check.
func (r Runtime) HandleGoalAction(ctx context.Context, sessionID, messageID, runID, content string, action GoalAction, ingress *app.MessageIngressContext, emit StreamHandler) (Result, error) {
	return r.handleMessage(WithGoalAction(ctx, action), sessionID, content, nil, emit, messageID, runID, ingress, nil)
}

// goalActionForMessage returns the goal action of a message: an explicit
// GoalAction, or discuss for a message sent in a goal conversation.
func (r Runtime) goalActionForMessage(ctx context.Context, ownerID, sessionID string) (GoalAction, bool, error) {
	explicit, ok := goalActionFrom(ctx)
	return goalworkflow.ActionForMessage(ctx, r.goals, explicit, ok, ownerID, sessionID)
}

// runGoalAction runs one goal operation on a bound goal document.
func (r Runtime) runGoalAction(ctx context.Context, run app.AgentRun, ownerID string, action GoalAction, content string, returnRoute app.ReturnRoute, emit StreamHandler) (Result, error) {
	return goalResult(goalworkflow.RunAction(ctx, r, r.goals, goalworkflow.Run{
		Run: run, OwnerID: ownerID, Action: action, Content: content, ReturnRoute: returnRoute, Emit: emit, Timeout: GoalRunTimeout,
	}))
}

// runGoalFromMainChat resolves the goal a main-chat request means and runs
// the same workflow, reading only this one sentence (design 5.3).
func (r Runtime) runGoalFromMainChat(ctx context.Context, run app.AgentRun, route app.RouteDecision, content, ownerID string, returnRoute app.ReturnRoute, emit StreamHandler) (Result, error) {
	return goalResult(goalworkflow.RunFromMainChat(ctx, r, r.goals, goalworkflow.Run{
		Run: run, OwnerID: ownerID, Content: content, ReturnRoute: returnRoute, Emit: emit, Timeout: GoalRunTimeout,
	}, route))
}

// resumeGoalChoice continues a main-chat goal request once the owner has
// chosen the goal. handled is false for every other run.
func (r Runtime) resumeGoalChoice(ctx context.Context, run app.AgentRun, approvals []app.Approval, content string) (Result, bool, error) {
	if r.goals == nil || run.Workflow != nil || run.MessageContext == nil {
		return Result{}, false, nil
	}
	for _, approval := range approvalsForRun(approvals, run.ID) {
		goalID, ok := goalworkflow.ChosenGoal(approval)
		if !ok {
			continue
		}
		run.State = "executing"
		run, err := r.saveRun(ctx, run)
		if err != nil {
			return Result{}, true, err
		}
		result, err := goalResult(goalworkflow.ResumeFromMainChat(ctx, r, r.goals, goalworkflow.Run{
			Run: run, OwnerID: run.MessageContext.OwnerID, Content: content, ReturnRoute: run.MessageContext.ReturnRoute, Timeout: GoalRunTimeout,
		}, run.MessageContext.Route, goalID))
		return result, true, err
	}
	return Result{}, false, nil
}

func goalResult(outcome goalworkflow.Outcome, err error) (Result, error) {
	if err != nil {
		return Result{}, err
	}
	route := outcome.Route
	result := Result{Run: outcome.Run, Message: outcome.Message, RouteDecision: &route, WorkflowResult: outcome.WorkflowResult, ToolCalls: outcome.ToolCalls, Approvals: outcome.Approvals}
	if result.ToolCalls == nil {
		result.ToolCalls = []app.ToolCall{}
	}
	if result.Approvals == nil {
		result.Approvals = []app.Approval{}
	}
	return result, nil
}

// UpdateGoal reads the goal, computes a change and writes it; a write
// that lost a race to another writer is recomputed (at most 4 times).
func UpdateGoal(ctx context.Context, repo store.GoalRepository, ownerID, goalID string, compute func(goal.Doc) (goal.Change, error)) error {
	return goalworkflow.UpdateGoal(ctx, repo, ownerID, goalID, compute)
}

// UpdateGoalDoc is UpdateGoal returning the written document.
func UpdateGoalDoc(ctx context.Context, repo store.GoalRepository, ownerID, goalID string, compute func(goal.Doc) (goal.Change, error)) (goal.Doc, error) {
	return goalworkflow.UpdateGoalDoc(ctx, repo, ownerID, goalID, compute)
}

// AnswerGoalProposal answers a proposal without the model and returns the
// reply. An accepted end proposal begins closing the goal; the caller
// queues the closing review.
func AnswerGoalProposal(ctx context.Context, repo store.GoalRepository, queue func(ctx context.Context, ownerID, goalID, trigger string) error, ownerID, goalID, questionID, answer, sessionID string) (string, error) {
	return goalworkflow.AnswerGoalProposal(ctx, repo, queue, ownerID, goalID, questionID, answer, sessionID)
}

// RunGoalNote takes the points of a goal conversation into the goal's notes
// before the conversation is archived or deleted (design 5.5). It skips the
// model when nothing was said since the last note taking. It never searches
// and is bounded by GoalRunTimeout.
func (r Runtime) RunGoalNote(ctx context.Context, ownerID, goalID, sessionID string) error {
	if r.goals == nil {
		return errors.New("goals are unavailable")
	}
	ctx, cancel := context.WithTimeout(ctx, GoalRunTimeout)
	defer cancel()
	return goalworkflow.RunNote(ctx, r, r.goals, ownerID, goalID, sessionID)
}

// RunProvidedGoalNote takes the points of a conversation another system keeps
// into the goal's notes. Nothing of the conversation is stored here.
func (r Runtime) RunProvidedGoalNote(ctx context.Context, ownerID, goalID string, conversation []app.ProvidedMessage) error {
	if r.goals == nil {
		return errors.New("goals are unavailable")
	}
	ctx, cancel := context.WithTimeout(ctx, GoalRunTimeout)
	defer cancel()
	messages := make([]app.Message, 0, len(conversation))
	for _, m := range conversation {
		messages = append(messages, app.Message{Role: m.Role, Content: m.Content, CreatedAt: m.At})
	}
	return goalworkflow.TakeNotes(ctx, r, r.goals, ownerID, goalID, "", messages, 0)
}
