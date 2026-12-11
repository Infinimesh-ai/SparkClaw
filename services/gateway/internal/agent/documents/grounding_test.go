package documents

import (
	"strings"
	"testing"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

func TestPendingApprovalTextStaysTrueAfterTheDecision(t *testing.T) {
	call := app.ToolCall{Tool: "pdf.transform", Status: app.ToolCallStatusApprovalPending}
	got, ok := PendingMutationApprovalSummary("把这个 PDF 的第 2 页删掉。", []app.ToolCall{call})
	if !ok || got != "这项操作需要你确认后才会执行。" || strings.Contains(got, "等待") {
		t.Fatalf("pending approval text = %q", got)
	}
	if got, _ := PendingMutationApprovalSummary("Delete page 2 of report.pdf", []app.ToolCall{call}); got != "This action runs only after you confirm it." {
		t.Fatalf("English pending approval text = %q", got)
	}
}
