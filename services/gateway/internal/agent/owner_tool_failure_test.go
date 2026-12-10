package agent

import (
	"strings"
	"testing"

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
				if !strings.Contains(got, tc.want) || !looksIncompleteAnswer(got) {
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

func TestPendingApprovalTextStaysTrueAfterTheDecision(t *testing.T) {
	call := app.ToolCall{Tool: "pdf.transform", Status: app.ToolCallStatusApprovalPending}
	got, ok := groundedDocumentPendingApprovalSummary("把这个 PDF 的第 2 页删掉。", []app.ToolCall{call})
	if !ok || got != "这项操作需要你确认后才会执行。" || strings.Contains(got, "等待") {
		t.Fatalf("pending approval text = %q", got)
	}
	if got, _ := groundedDocumentPendingApprovalSummary("Delete page 2 of report.pdf", []app.ToolCall{call}); got != "This action runs only after you confirm it." {
		t.Fatalf("English pending approval text = %q", got)
	}
}
