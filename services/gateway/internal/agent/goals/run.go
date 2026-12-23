package goals

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/goal"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/modelrouter"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/textlang"
)

// RunHost is the part of the agent Runtime a goal run uses: the stage
// primitives of an Execution and the matched route and end of a run that
// answers directly. The agent Runtime implements it.
type RunHost interface {
	workflowprofile.StageRuntime
	workflowprofile.ReplyRuntime
}

// Run is one goal run: the run, the goal's owner, the typed action, the
// owner's text, where the result returns and whether it came from the main
// chat.
type Run struct {
	Run         app.AgentRun
	OwnerID     string
	Action      Action
	Content     string
	ReturnRoute app.ReturnRoute
	Emit        func(modelrouter.ModelStreamEvent) error
	MainChat    bool
	// Timeout is the time budget of one goal run.
	Timeout time.Duration
}

// Outcome is what a goal run persisted.
type Outcome struct {
	Run            app.AgentRun
	Message        app.Message
	Route          app.RouteDecision
	WorkflowResult *app.WorkflowResult
	// ToolCalls and Approvals are the form of a run that waits for the owner.
	ToolCalls []app.ToolCall
	Approvals []app.Approval
}

// ---------- entry ----------

// ActionForMessage returns the goal action of a message: the explicit
// action, or discuss for a message sent in a goal conversation.
func ActionForMessage(ctx context.Context, backend Backend, explicit Action, hasExplicit bool, ownerID, sessionID string) (Action, bool, error) {
	if hasExplicit {
		return explicit, true, nil
	}
	links, err := backend.ListGoalSessions(ctx, ownerID)
	if err != nil {
		return Action{}, false, err
	}
	for _, link := range links {
		if link.SessionID == sessionID && link.State != goal.SessionDeleted {
			return Action{GoalID: link.GoalID, Operation: goal.OperationDiscuss, Trigger: goal.TriggerDiscuss}, true, nil
		}
	}
	return Action{}, false, nil
}

// RunAction runs one goal operation on a bound goal document. Every write
// goes through GoalDocUpdate validation and one store change.
func RunAction(ctx context.Context, host RunHost, backend Backend, in Run) (Outcome, error) {
	doc, found, err := backend.GetGoal(ctx, in.OwnerID, in.Action.GoalID, 10)
	if err != nil {
		return Outcome{}, fmt.Errorf("load goal: %w", err)
	}
	if found && doc.Goal.State == goal.StateSettingUp && (in.Action.Operation == goal.OperationDiscuss || in.Action.Operation == goal.OperationEdit) {
		// Any owner turn in a goal still setting up continues setup, also
		// a retry after a failed first run; it is labelled create.
		in.Action.Operation = goal.OperationCreate
	}
	route := host.MatchedRoute(app.CapabilityGoalManage, "goal_action:"+in.Action.Operation)
	route.Slots = app.RouteSlots{Operation: app.RouteOperationAnswer, Query: workflowprofile.SemanticRoutingContent(in.Content), TargetRef: in.Action.GoalID}
	if in.Run.MessageContext != nil {
		in.Run.MessageContext.Route = route
	}
	in.Run.ModelLane = "goal"
	host.Audit(ctx, app.AuditEvent{SessionID: in.Run.SessionID, RunID: in.Run.ID, Actor: "goal_workflow", Type: "goal.action.bound",
		Summary: "Typed goal action bypassed intent routing", Fields: map[string]any{"goal_id": in.Action.GoalID, "operation": in.Action.Operation, "trigger": in.Action.Trigger, "main_chat": in.MainChat}})
	if !found {
		zh := textlang.IsChinese(in.Content)
		return finishRun(ctx, host, backend, in, route, "blocked", PickText(zh, "这个目标已不存在。", "This goal no longer exists."), nil)
	}
	if doc.Goal.Flags.Moved {
		return finishRun(ctx, host, backend, in, route, "blocked", PickText(GoalZH(doc, in.Content), "这个目标现在由静思保管，请在「目标」里继续。", "JingSi keeps this goal now. Continue it from Goals."), nil)
	}
	op := in.Action.Operation
	if !goal.ValidOperation(op) {
		return Outcome{}, errors.New("unknown goal operation")
	}
	trigger := in.Action.Trigger
	if !goal.ValidTrigger(trigger) {
		trigger = goal.TriggerDiscuss
	}
	timed, cancel := context.WithTimeout(ctx, in.Timeout)
	defer cancel()
	exec := NewExecution(host, backend, RunInput{Run: in.Run, OwnerID: in.OwnerID, Action: in.Action, Content: in.Content, MainChat: in.MainChat}, doc, op, trigger, in.Run.StartedAt)
	if op == goal.OperationUpdate && trigger == goal.TriggerSchedule {
		// A new check point: open asks expire (design 4.13).
		expired := false
		_ = UpdateGoal(timed, backend, in.OwnerID, doc.Goal.ID, func(d goal.Doc) (goal.Change, error) {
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
		kind := in.Action.Review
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
	return finishRun(ctx, host, backend, in, route, state, reply, card)
}

// finishRun persists the reply, attaches any goal card and completes the
// run. The reply is stored before the run's final state.
func finishRun(ctx context.Context, host RunHost, backend Backend, in Run, route app.RouteDecision, state, reply string, card map[string]any) (Outcome, error) {
	status := app.WorkflowResultSucceeded
	if state != "completed" {
		status = app.WorkflowResultBlocked
	}
	finished, err := host.FinishReply(ctx, in.Run, workflowprofile.ReplyFinish{
		Label: "goal", State: state, Reply: reply, Route: route, ReturnRoute: in.ReturnRoute,
		Workflow: app.WorkflowContractRef{ID: app.WorkflowGoalManage, Revision: 1}, Status: status, Emit: in.Emit,
		AfterReply: func(ctx context.Context, message app.Message) {
			if card == nil || in.MainChat {
				return
			}
			if raw, err := json.Marshal(card); err == nil {
				_ = UpdateGoal(ctx, backend, in.OwnerID, in.Action.GoalID, func(doc goal.Doc) (goal.Change, error) {
					return goal.AttachCard(doc, in.Run.SessionID, message.ID, raw, time.Now())
				})
			}
		},
		AfterMessage: func(ctx context.Context, run app.AgentRun) {
			host.Audit(ctx, app.AuditEvent{SessionID: run.SessionID, RunID: run.ID, Actor: "goal_workflow", Type: "goal.run.finished", Summary: state,
				Fields: map[string]any{"goal_id": in.Action.GoalID, "operation": in.Action.Operation, "trigger": in.Action.Trigger}})
		},
	})
	if err != nil {
		return Outcome{}, err
	}
	return Outcome{Run: finished.Run, Message: finished.Message, Route: route, WorkflowResult: finished.WorkflowResult}, nil
}

// ---------- main chat ----------

// RunFromMainChat resolves the goal a main-chat request means and runs the
// same workflow, reading only this one sentence (design 5.3). in.Action is
// resolved here.
func RunFromMainChat(ctx context.Context, host RunHost, backend Backend, in Run, route app.RouteDecision) (Outcome, error) {
	op := GoalOperationForRoute(route.Slots.Operation)
	zh := textlang.IsChinese(in.Content)
	in.MainChat = true
	ownerID := in.OwnerID
	if op == goal.OperationCreate {
		doc, err := backend.CreateGoalFromChat(ctx, ownerID, in.Run.SessionID, goal.GuessCategory(in.Content), in.Content)
		in.Action = Action{GoalID: doc.Goal.ID, Operation: goal.OperationCreate, Trigger: goal.TriggerMainChat}
		if err != nil {
			return finishRun(ctx, host, backend, in, route, "failed", PickText(zh, "目标暂时无法新建，请稍后在「目标」里再试。", "The goal could not be created. Try again later from Goals."), nil)
		}
		return finishRun(ctx, host, backend, in, route, "completed", PickText(zh,
			"已新建目标「"+doc.Goal.Title+"」。到手机的「目标」里完成几项设置后，静思会按节奏跟进。",
			"Created the goal “"+doc.Goal.Title+"”. Finish a few settings in Goals on your phone and JingSi will follow it on schedule."), nil)
	}
	docs, err := backend.ListGoals(ctx, ownerID)
	if err != nil {
		return Outcome{}, err
	}
	candidates := []goal.Doc{}
	for _, d := range docs {
		if openGoal(d) {
			candidates = append(candidates, d)
		}
	}
	picked, ambiguous := MatchGoal(candidates, in.Content, route.Slots.TargetRef)
	if picked == nil {
		in.Action = Action{Operation: op, Trigger: goal.TriggerMainChat}
		text := PickText(zh, "还没有可以对应的目标。可以说“帮我建个目标……”新建一个。", "There is no matching goal yet. Say “set up a goal to …” to create one.")
		if len(ambiguous) > 0 && workflowprofile.OwnerFormAvailable(in.Run, host.Tools()) {
			return askWhichGoal(ctx, host, in, route, ambiguous)
		}
		if len(ambiguous) > 0 {
			names := []string{}
			for i, d := range ambiguous {
				names = append(names, fmt.Sprintf("%d. %s", i+1, d.Goal.Title))
			}
			text = PickText(zh, "你指的是哪个目标？请带上目标名称再说一次：\n", "Which goal do you mean? Say it again with the goal's name:\n") + strings.Join(names, "\n")
		}
		return finishRun(ctx, host, backend, in, route, "clarification_required", text, nil)
	}
	in.Action = Action{GoalID: picked.Goal.ID, Operation: op, Trigger: goal.TriggerMainChat}
	return RunAction(ctx, host, backend, in)
}
