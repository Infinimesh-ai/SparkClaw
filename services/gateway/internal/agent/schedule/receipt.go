package schedule

import (
	"encoding/json"
	"strings"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/textlang"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolspec"
)

// ApprovedFinalAnswer answers a schedule change resumed after the owner
// approved it, or after the owner's form answer approved it and it ran on
// resume, with the receipt of the change that ran: the run continues without
// a model step after that call, so the answer comes from the schedule the
// tool returned (workflowprofile.ApprovedFinalAnswerProfile).
func (ManageProfile) ApprovedFinalAnswer(state *app.WorkflowState, approvedCalls []app.ToolCall) (string, bool) {
	zh := state == nil || textlang.IsChinese(state.Route.Slots.Query)
	for index := len(approvedCalls) - 1; index >= 0; index-- {
		call := approvedCalls[index]
		if call.Status != app.ToolCallStatusCompletedAfterApproval && call.Status != app.ToolCallStatusCompleted || call.Tool != toolspec.RemindersCancel && call.Tool != toolspec.RemindersUpdate {
			continue
		}
		var schedule map[string]any
		raw, _ := json.Marshal(call.Result)
		if json.Unmarshal(raw, &schedule) != nil || strings.TrimSpace(stringValue(schedule["reminder_id"])) == "" {
			return "", false
		}
		ref := app.ResourceRef{Attributes: map[string]string{}}
		for _, key := range []string{"text", "text_summary", "due_time", "timezone", "recurrence"} {
			ref.Attributes[key] = stringValue(schedule[key])
		}
		label := scheduleChoiceLabel(ref, zh)
		switch {
		case call.Tool == toolspec.RemindersCancel && zh:
			return "已取消提醒：" + label, true
		case call.Tool == toolspec.RemindersCancel:
			return "Cancelled the reminder: " + label, true
		case zh:
			return "已修改提醒：" + label, true
		default:
			return "Updated the reminder: " + label, true
		}
	}
	return "", false
}

func stringValue(value any) string {
	text, _ := value.(string)
	return strings.TrimSpace(text)
}
