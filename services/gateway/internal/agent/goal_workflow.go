package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	goalworkflow "github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/goals"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/goal"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/textlang"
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

// HandleGoalAction runs one typed goal action in sessionID. content is the
// owner's text, or the check marker of an input-free check.
func (r Runtime) HandleGoalAction(ctx context.Context, sessionID, messageID, runID, content string, action GoalAction, ingress *app.MessageIngressContext, emit StreamHandler) (Result, error) {
	return r.handleMessage(WithGoalAction(ctx, action), sessionID, content, nil, emit, messageID, runID, ingress, nil)
}

// ---------- entry ----------

// goalActionForMessage returns the goal action of a message: an explicit
// GoalAction, or discuss for a message sent in a goal conversation.
func (r Runtime) goalActionForMessage(ctx context.Context, ownerID, sessionID string) (GoalAction, bool, error) {
	if action, ok := goalActionFrom(ctx); ok {
		return action, true, nil
	}
	links, err := r.goals.ListGoalSessions(ctx, ownerID)
	if err != nil {
		return GoalAction{}, false, err
	}
	for _, link := range links {
		if link.SessionID == sessionID && link.State != goal.SessionDeleted {
			return GoalAction{GoalID: link.GoalID, Operation: goal.OperationDiscuss, Trigger: goal.TriggerDiscuss}, true, nil
		}
	}
	return GoalAction{}, false, nil
}

type goalRunInput struct {
	run       app.AgentRun
	ownerID   string
	action    GoalAction
	content   string
	route     app.ReturnRoute
	emit      StreamHandler
	mainChat  bool
	sessionID string
}

// runGoalAction runs one goal operation on a bound goal document. Every
// write goes through GoalDocUpdate validation and one store change.
func (r Runtime) runGoalAction(ctx context.Context, in goalRunInput) (Result, error) {
	doc, found, err := r.goals.GetGoal(ctx, in.ownerID, in.action.GoalID, 10)
	if err != nil {
		return Result{}, fmt.Errorf("load goal: %w", err)
	}
	if found && doc.Goal.State == goal.StateSettingUp && (in.action.Operation == goal.OperationDiscuss || in.action.Operation == goal.OperationEdit) {
		// Any owner turn in a goal still setting up continues setup, also
		// a retry after a failed first run; it is labelled create.
		in.action.Operation = goal.OperationCreate
	}
	route := app.RouteDecision{SchemaVersion: app.RouteDecisionSchemaVersion, Status: app.RouteMatched, CatalogRevision: r.capabilities.Revision(),
		Confidence: 1, Reason: "goal_action:" + in.action.Operation}
	if path, err := r.capabilities.PathTo(app.CapabilityGoalManage); err == nil {
		route.CapabilityPath = path
	}
	route.Slots = app.RouteSlots{Operation: app.RouteOperationAnswer, Query: semanticRoutingContent(in.content), TargetRef: in.action.GoalID}
	if in.run.MessageContext != nil {
		in.run.MessageContext.Route = route
	}
	in.run.ModelLane = "goal"
	r.addAudit(ctx, app.AuditEvent{SessionID: in.run.SessionID, RunID: in.run.ID, Actor: "goal_workflow", Type: "goal.action.bound",
		Summary: "Typed goal action bypassed intent routing", Fields: map[string]any{"goal_id": in.action.GoalID, "operation": in.action.Operation, "trigger": in.action.Trigger, "main_chat": in.mainChat}})
	if !found {
		zh := textlang.IsChinese(in.content)
		return r.finishGoalRun(ctx, in, route, "blocked", pickText(zh, "这个目标已不存在。", "This goal no longer exists."), nil)
	}
	op := in.action.Operation
	if !goal.ValidOperation(op) {
		return Result{}, errors.New("unknown goal operation")
	}
	trigger := in.action.Trigger
	if !goal.ValidTrigger(trigger) {
		trigger = goal.TriggerDiscuss
	}
	timed, cancel := context.WithTimeout(ctx, GoalRunTimeout)
	defer cancel()
	exec := goalworkflow.NewExecution(r, r.goals, goalworkflow.RunInput{Run: in.run, OwnerID: in.ownerID, Action: in.action, Content: in.content, MainChat: in.mainChat}, doc, op, trigger, in.run.StartedAt)
	live := doc.Goal.State == goal.StateActive || doc.Goal.State == goal.StatePaused
	if live && !doc.Goal.Flags.V4Migrated && op != goal.OperationCreate {
		// A version 3 goal is split at its first run (design 5.8).
		exec.Migrate(timed)
	}
	if op == goal.OperationUpdate && trigger == goal.TriggerSchedule {
		// A new check point: open asks expire (design 4.13).
		expired := false
		_ = r.applyGoalChange(timed, in.ownerID, doc.Goal.ID, func(d goal.Doc) (goal.Change, error) {
			change, ok := goal.ExpireAsks(d, time.Now())
			if !ok {
				return goal.Base(d, time.Now()), nil
			}
			expired = true
			return change, nil
		})
		if expired {
			exec.Reload(timed)
		}
	}
	var reply, state string
	var card map[string]any
	if op == goal.OperationReview {
		kind := in.action.Review
		if kind == "" {
			kind = goal.ReviewManual
		}
		reply, state = exec.Review(timed, kind)
	} else {
		reply, card, state = exec.Run(timed)
	}
	if timed.Err() != nil && op == goal.OperationUpdate && state != "completed" {
		// A check that ran out of time records a failure (design 5.4).
		reply = exec.RecordFailure(context.WithoutCancel(ctx), true, "timeout")
		state = "failed"
	}
	exec.MaybeQueueReview(context.WithoutCancel(ctx))
	return r.finishGoalRun(ctx, in, route, state, reply, card)
}

// finishGoalRun persists the reply, attaches any goal card and completes
// the run. The reply is stored before finishRun saves the final state.
func (r Runtime) finishGoalRun(ctx context.Context, in goalRunInput, route app.RouteDecision, state, reply string, card map[string]any) (Result, error) {
	ctx = context.WithoutCancel(ctx)
	now := time.Now().UTC()
	run := in.run
	if in.emit != nil && reply != "" {
		_ = in.emit(StreamEvent{Type: "text_delta", Text: reply})
	}
	// The reply and its card are stored before the run ends: a client
	// refetches the conversation when the run finishes and must find both.
	message, err := r.store.AddMessage(ctx, app.Message{SessionID: run.SessionID, RunID: run.ID, Role: "assistant", Content: reply, CreatedAt: now})
	if err != nil {
		return Result{}, fmt.Errorf("persist goal reply: %w", err)
	}
	if card != nil && !in.mainChat {
		if raw, err := json.Marshal(card); err == nil {
			_ = r.applyGoalChange(ctx, in.ownerID, in.action.GoalID, func(doc goal.Doc) (goal.Change, error) {
				return goal.AttachCard(doc, run.SessionID, message.ID, raw, time.Now())
			})
		}
	}
	status := app.WorkflowResultSucceeded
	if state != "completed" {
		status = app.WorkflowResultBlocked
	}
	finished, err := r.finishRun(ctx, run, runFinish{
		Label: "goal", State: state, Summary: reply, Now: now, Trail: runTrailNone,
		Result: func(ctx context.Context, run app.AgentRun) (*app.WorkflowResult, error) {
			ownerID, authorization, err := r.workflowResultIdentity(ctx, run)
			if err != nil {
				return nil, err
			}
			return &app.WorkflowResult{
				SchemaVersion: app.WorkflowResultSchemaVersion, ID: "workflow_result_" + run.ID, RunID: run.ID, OwnerID: ownerID, Authorization: authorization,
				Status: status, CapabilityPath: append([]app.CapabilityID(nil), route.CapabilityPath...), Workflow: app.WorkflowContractRef{ID: app.WorkflowGoalManage, Revision: 1},
				Content:     app.MessageContent{Parts: []app.MessagePart{{ID: "result_text", Kind: app.MessagePartText, Disposition: app.MessageDispositionInline, Text: reply}}},
				ReturnRoute: workflowResultReturnRoute(status, in.route),
			}, nil
		},
		AfterMessage: func(ctx context.Context, run app.AgentRun) {
			r.addAudit(ctx, app.AuditEvent{SessionID: run.SessionID, RunID: run.ID, Actor: "goal_workflow", Type: "goal.run.finished", Summary: state,
				Fields: map[string]any{"goal_id": in.action.GoalID, "operation": in.action.Operation, "trigger": in.action.Trigger}})
		},
	})
	if err != nil {
		return Result{}, err
	}
	return Result{Run: finished.Run, Message: message, RouteDecision: &route, WorkflowResult: finished.WorkflowResult, ToolCalls: []app.ToolCall{}, Approvals: []app.Approval{}}, nil
}

// applyGoalChange computes a change from the current document and writes
// it, recomputing on a concurrent write.
func (r Runtime) applyGoalChange(ctx context.Context, ownerID, goalID string, compute func(goal.Doc) (goal.Change, error)) error {
	return UpdateGoal(ctx, r.goals, ownerID, goalID, compute)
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

// ---------- main chat ----------

// runGoalFromMainChat resolves the goal a main-chat request means and runs
// the same workflow, reading only this one sentence (design 5.3).
func (r Runtime) runGoalFromMainChat(ctx context.Context, run app.AgentRun, route app.RouteDecision, content, ownerID string, returnRoute app.ReturnRoute, emit StreamHandler) (Result, error) {
	op := goalworkflow.GoalOperationForRoute(route.Slots.Operation)
	zh := textlang.IsChinese(content)
	in := goalRunInput{run: run, ownerID: ownerID, content: content, route: returnRoute, emit: emit, mainChat: true}
	if op == goal.OperationCreate {
		doc, err := r.goals.CreateGoalFromChat(ctx, ownerID, run.SessionID, goalworkflow.GuessGoalCategory(content), content)
		in.action = GoalAction{GoalID: doc.Goal.ID, Operation: goal.OperationCreate, Trigger: goal.TriggerMainChat}
		if err != nil {
			return r.finishGoalRun(ctx, in, route, "failed", pickText(zh, "目标暂时无法新建，请稍后在「目标」里再试。", "The goal could not be created. Try again later from Goals."), nil)
		}
		return r.finishGoalRun(ctx, in, route, "completed", pickText(zh,
			"已新建目标「"+doc.Goal.Title+"」。到手机的「目标」里完成几项设置后，静思会按节奏跟进。",
			"Created the goal “"+doc.Goal.Title+"”. Finish a few settings in Goals on your phone and JingSi will follow it on schedule."), nil)
	}
	docs, err := r.goals.ListGoals(ctx, ownerID)
	if err != nil {
		return Result{}, err
	}
	candidates := []goal.Doc{}
	for _, d := range docs {
		if d.Goal.State == goal.StateActive || d.Goal.State == goal.StatePaused || d.Goal.State == goal.StateSettingUp {
			candidates = append(candidates, d)
		}
	}
	picked, ambiguous := goalworkflow.MatchGoal(candidates, content, route.Slots.TargetRef)
	if picked == nil {
		in.action = GoalAction{Operation: op, Trigger: goal.TriggerMainChat}
		text := pickText(zh, "还没有可以对应的目标。可以说“帮我建个目标……”新建一个。", "There is no matching goal yet. Say “set up a goal to …” to create one.")
		if len(ambiguous) > 0 {
			names := []string{}
			for i, d := range ambiguous {
				names = append(names, fmt.Sprintf("%d. %s", i+1, d.Goal.Title))
			}
			text = pickText(zh, "你指的是哪个目标？请带上目标名称再说一次：\n", "Which goal do you mean? Say it again with the goal's name:\n") + strings.Join(names, "\n")
		}
		return r.finishGoalRun(ctx, in, route, "clarification_required", text, nil)
	}
	in.action = GoalAction{GoalID: picked.Goal.ID, Operation: op, Trigger: goal.TriggerMainChat}
	return r.runGoalAction(ctx, in)
}
