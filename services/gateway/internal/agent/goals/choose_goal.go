package goals

import (
	"context"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/goal"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/textlang"
)

// When a main-chat request could mean several goals, the owner picks one in a
// form and the same run goes on with it.

const (
	chooseGoalQuestion = "goal_ambiguous"
	chooseGoalEntry    = "goal"
	chooseGoalField    = "target"
)

// openGoal reports whether a main-chat request can be about the goal.
func openGoal(doc goal.Doc) bool {
	if doc.Goal.Flags.Moved {
		return false
	}
	switch doc.Goal.State {
	case goal.StateActive, goal.StatePaused, goal.StateSettingUp:
		return true
	}
	return false
}

func askWhichGoal(ctx context.Context, host RunHost, in Run, route app.RouteDecision, candidates []goal.Doc) (Outcome, error) {
	zh := textlang.IsChinese(in.Content)
	question := PickText(zh, "你指的是哪个目标？", "Which goal do you mean?")
	titles := map[string]int{}
	for _, doc := range candidates {
		titles[doc.Goal.Title]++
	}
	field := app.ApprovalInputField{Name: chooseGoalField, Label: PickText(zh, "选择目标", "Choose a goal"), Type: app.ApprovalInputSelect, Required: true}
	for _, doc := range candidates {
		label := doc.Goal.Title
		if titles[label] > 1 || label == "" {
			label += " · " + doc.Goal.CreatedAt.Format("2006-01-02")
		}
		field.Options = append(field.Options, app.ApprovalInputOption{Value: doc.Goal.ID, Label: label})
	}
	call, approval, err := workflowprofile.QueueOwnerForm(ctx, host, in.Run, nil, workflowprofile.OwnerForm{
		Kind: chooseGoalQuestion, Summary: question, Reason: PickText(zh, "有多个目标都可能符合", "Several goals could match"),
		Form: app.ApprovalInputForm{
			SchemaVersion: app.ApprovalInputSchemaVersion, SubmitLabel: PickText(zh, "选好了，继续", "Continue"),
			Entries: []app.ApprovalInputEntry{{ID: chooseGoalEntry, Label: question, Fields: []app.ApprovalInputField{field}}},
		},
	})
	if err != nil {
		return Outcome{}, err
	}
	finished, err := host.FinishReply(ctx, in.Run, workflowprofile.ReplyFinish{
		Label: "goal choice", State: "approval_pending", Reply: question, Route: route, ReturnRoute: in.ReturnRoute,
		Workflow: app.WorkflowContractRef{ID: app.WorkflowGoalManage, Revision: 1}, Status: app.WorkflowResultWaiting, Emit: in.Emit,
	})
	if err != nil {
		return Outcome{}, err
	}
	return Outcome{Run: finished.Run, Message: finished.Message, Route: route, WorkflowResult: finished.WorkflowResult,
		ToolCalls: []app.ToolCall{call}, Approvals: []app.Approval{approval}}, nil
}

// ChosenGoal is the goal the owner picked in the approval's form; ok is false
// for any other or undecided approval.
func ChosenGoal(approval app.Approval) (string, bool) {
	if approval.Status != app.ApprovalStatusApproved || workflowprofile.OwnerFormQuestion(approval.Tool, approval.Arguments) != chooseGoalQuestion {
		return "", false
	}
	goalID, _ := approval.InputValues[chooseGoalEntry][chooseGoalField].(string)
	return goalID, goalID != ""
}

// ResumeFromMainChat runs the main-chat request on the goal the owner chose.
func ResumeFromMainChat(ctx context.Context, host RunHost, backend Backend, in Run, route app.RouteDecision, goalID string) (Outcome, error) {
	in.MainChat = true
	in.Action = Action{GoalID: goalID, Operation: GoalOperationForRoute(route.Slots.Operation), Trigger: goal.TriggerMainChat}
	doc, found, err := backend.GetGoal(ctx, in.OwnerID, goalID, 1)
	if err != nil {
		return Outcome{}, err
	}
	if found && !openGoal(doc) {
		return finishRun(ctx, host, backend, in, route, "blocked", PickText(textlang.IsChinese(in.Content),
			"这个目标已经结束，没有做任何改动。", "This goal has ended; nothing was changed."), nil)
	}
	return RunAction(ctx, host, backend, in)
}
