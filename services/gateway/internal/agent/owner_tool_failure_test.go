package agent

import (
	"strings"
	"testing"

	documentworkflow "github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/documents"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

func TestOwnerFailureTextsHideRawErrorsAndKeepBlockedClassification(t *testing.T) {
	cases := []struct {
		name, goal string
		call       app.ToolCall
		want       string
		hidden     []string
	}{
		{
			name: "xlsx preservation", goal: "把表格里华东区的销售额改成 999。",
			call: app.ToolCall{Tool: "xlsx.update_cell", Status: app.ToolCallStatusFailedAfterApproval, WorkflowNodeID: "document_edit",
				Error: "document apply preservation_mismatch: OOXML content types changed outside the operation allowlist"},
			want: "修改后的文件没有通过完整性检查", hidden: []string{"preservation_mismatch", "OOXML", "xlsx.update_cell"},
		},
		{
			name: "xlsx constrain", goal: "把表格里华东区的销售额改成 999。",
			call: app.ToolCall{Tool: "xlsx.update_cell", Status: app.ToolCallStatusBlocked, WorkflowNodeID: "document_edit",
				Error: "document constrain parse_failed: content types are malformed"},
			want: "无法读取这个文件的内容", hidden: []string{"constrain", "parse_failed"},
		},
		{
			name: "reminder time", goal: "明天上午 9 点提醒我交周报。",
			call: app.ToolCall{Tool: "reminders.create", Status: app.ToolCallStatusFailed, WorkflowNodeID: "schedule_manage",
				Error: `due_time must be RFC3339 or YYYY-MM-DD HH:MM in UTC, got "2026-11-28T09:00:00"`},
			want: "没能识别提醒时间", hidden: []string{"RFC3339", "due_time"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			state := &app.WorkflowState{ActiveNodeIDs: []app.WorkflowNodeID{tc.call.WorkflowNodeID}, Nodes: map[app.WorkflowNodeID]app.WorkflowNodeState{
				tc.call.WorkflowNodeID: {Status: app.WorkflowNodeBlocked, LastAssessment: &app.NodeAssessment{ReasonCode: "document_edit_failed"}},
			}}
			for _, got := range []string{
				ownerBlockedWorkflowMessage(state, tc.goal, []app.ToolCall{tc.call}),
				groundedSummary(tc.goal, "", []app.ToolCall{tc.call}),
			} {
				if !strings.Contains(got, tc.want) || !workflowprofile.LooksIncompleteAnswer(got) {
					t.Fatalf("got %q, want an owner sentence containing %q", got, tc.want)
				}
				for _, raw := range tc.hidden {
					if strings.Contains(got, raw) {
						t.Fatalf("%q exposes %q", got, raw)
					}
				}
			}
		})
	}
}

func TestBlockedWorkflowWithoutToolErrorUsesReasonInRequestLanguage(t *testing.T) {
	state := &app.WorkflowState{ActiveNodeIDs: []app.WorkflowNodeID{"schedule_manage"}, Nodes: map[app.WorkflowNodeID]app.WorkflowNodeState{
		"schedule_manage": {Status: app.WorkflowNodeBlocked, LastAssessment: &app.NodeAssessment{ReasonCode: "schedule_create_failed"}},
	}}
	if got := ownerBlockedWorkflowMessage(state, "明天上午 9 点提醒我交周报。", nil); got != "任务没有完成：提醒没有设置成功，请稍后重试。" {
		t.Fatalf("zh blocked reply = %q", got)
	}
	if got := ownerBlockedWorkflowMessage(state, "Remind me at 9 tomorrow", nil); !strings.HasPrefix(got, "I could not continue: ") || strings.Contains(got, "schedule create failed") {
		t.Fatalf("en blocked reply = %q", got)
	}
}

// An edit no registered editor can make is not a passing failure: the reply
// says so instead of asking to try again.
func TestUnsupportedDocumentEditReplySaysSo(t *testing.T) {
	state := &app.WorkflowState{ActiveNodeIDs: []app.WorkflowNodeID{"edit"}, Nodes: map[app.WorkflowNodeID]app.WorkflowNodeState{
		"edit": {LastAssessment: &app.NodeAssessment{Status: app.AssessmentBlocked, ReasonCode: documentworkflow.NoRegisteredEditorMatches}},
	}}
	for goal, want := range map[string]string{"给这个文件加个水印": "暂不支持这种修改，原文件保持不变", "Add a watermark to this file": "not supported yet; the original file is unchanged"} {
		if got := ownerBlockedWorkflowMessage(state, goal, nil); !strings.Contains(got, want) || strings.Contains(got, "稍后重试") {
			t.Fatalf("%s: %q", goal, got)
		}
	}
}
