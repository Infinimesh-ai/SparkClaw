package agent

import (
	"testing"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolspec"
)

// approvalSummaryPinArgs exercises every argument an approval summary reads.
func approvalSummaryPinArgs() map[string]any {
	return map[string]any{
		"path": "  /workspace/a.bin  ", "command": "ls -la", "operation": "{path}",
		"slide_index": 3, "after_slide_index": float64(2),
		"slide_updates": []any{map[string]any{"slide_index": 4}, map[string]any{"slide_index": "x"}, map[string]any{"slide_index": float64(6)}},
		"provider":      "qq_mail", "account_hint": "me", "recipient": "a@b.c", "subject": "Hi", "body": "Body \"quoted\"",
		"reminder_id": "rem-1",
	}
}

// TestApprovalSummaryWordingIsPinned pins the owner-facing approval summary
// of every built-in tool and of unregistered names.
func TestApprovalSummaryWordingIsPinned(t *testing.T) {
	want := map[string]string{
		toolspec.ShellExecSandboxed:   "Run sandboxed shell command: ls -la",
		toolspec.FileDelete:           "Move file to SparkClaw trash:   /workspace/a.bin  ",
		toolspec.MemoryWriteSensitive: "Write sensitive memory after owner approval",
		toolspec.EmailSend:            "Send one email via QQ Mail account \"me\". Recipient: \"a@b.c\". Subject: \"Hi\". Full body: \"Body \\\"quoted\\\"\"",
		toolspec.DOCXReplaceParagraph: "修改 Word 文档段落：  /workspace/a.bin  ",
		toolspec.DOCXInsertParagraph:  "在 Word 文档中插入段落：  /workspace/a.bin  ",
		toolspec.DOCXDeleteParagraph:  "删除 Word 文档段落：  /workspace/a.bin  ",
		toolspec.DOCXSetTextStyle:     "调整 Word 文档段落样式：  /workspace/a.bin  ",
		toolspec.OfficeReplaceText:    "修改 Office 文档文本：  /workspace/a.bin  ",
		toolspec.TextReplaceText:      "修改文本文件内容：  /workspace/a.bin  ",
		toolspec.PDFTransform:         "对 PDF 文档执行 {path} 操作：  /workspace/a.bin  ",
		toolspec.XLSXUpdateCell:       "修改 Excel 表格单元格：  /workspace/a.bin  ",
		toolspec.XLSXInsertRow:        "在 Excel 表格中插入行：  /workspace/a.bin  ",
		toolspec.XLSXDeleteRow:        "删除 Excel 表格行：  /workspace/a.bin  ",
		toolspec.XLSXUpdateRow:        "修改 Excel 表格行：  /workspace/a.bin  ",
		toolspec.XLSXAppendRow:        "在 Excel 表格末尾追加行：  /workspace/a.bin  ",
		toolspec.PPTXReplaceText:      "替换演示文稿中的明确文本：/workspace/a.bin",
		toolspec.PPTXUpdateSlide:      "修改演示文稿第 3 页：/workspace/a.bin",
		toolspec.PPTXUpdateDeck:       "修改演示文稿第 4、6 页：/workspace/a.bin",
		toolspec.PPTXAddSlide:         "在演示文稿第 2 页后新增一页：/workspace/a.bin",
		toolspec.PPTXDuplicateSlide:   "复制演示文稿第 3 页：/workspace/a.bin",
		toolspec.PPTXDeleteSlide:      "删除演示文稿第 3 页：/workspace/a.bin",
		"pptx.future_tool":            "批准演示文稿修改：/workspace/a.bin",
		"mcp.unknown":                 "Approve mcp.unknown",
	}
	args := approvalSummaryPinArgs()
	for _, name := range append(toolspec.Names(), "pptx.future_tool", "mcp.unknown") {
		expected, ok := want[name]
		if !ok {
			expected = "Approve " + name
		}
		if got := approvalSummary(name, args); got != expected {
			t.Errorf("approvalSummary(%s) = %q, want %q", name, got, expected)
		}
	}
}

// TestPlanApprovalSummaryFallbacksArePinned pins the plan-level summaries of
// the tools whose wording needs run state, when that state is missing.
func TestPlanApprovalSummaryFallbacksArePinned(t *testing.T) {
	runtime := Runtime{store: store.NewMemoryStore()}
	args := approvalSummaryPinArgs()
	for name, want := range map[string]string{
		toolspec.RemindersCancel:      "取消定时任务：rem-1",
		toolspec.MedicineBoxWrite:     "Approve medicine.box.write",
		toolspec.MCDPurchaseCommit:    "Approve mcd.purchase.commit",
		toolspec.DOCXReplaceParagraph: "修改 Word 文档段落：  /workspace/a.bin  ",
	} {
		if got := runtime.approvalSummaryForPlan(t.Context(), "run-missing", name, args); got != want {
			t.Errorf("approvalSummaryForPlan(%s) = %q, want %q", name, got, want)
		}
	}
}

// TestToolResultCategoryIsPinned pins the model-visible result category of
// every built-in tool and of unregistered names.
func TestToolResultCategoryIsPinned(t *testing.T) {
	want := map[string]string{
		toolspec.ImagesInspect: "image", toolspec.ObservationRead: "observation",
		toolspec.FilesRead: "file", toolspec.FilesSearch: "file",
		toolspec.WeatherLookup: "weather", toolspec.WebSearch: "web_search", toolspec.BrowserRead: "browser_read",
		toolspec.FilesWriteDraft: "document_mutation", toolspec.OfficeReplaceText: "document_mutation",
		toolspec.PDFExtractText: "document_mutation", toolspec.PDFTransform: "document_mutation",
		toolspec.ShellExecSandboxed: "execution",
		"browser.press":             "browser", "docx.future": "document_mutation", "office.future": "document_mutation",
		"shell.other": "execution", "code.apply_patch": "execution", "mcp.unknown": "generic",
	}
	names := append(toolspec.Names(), "browser.press", "docx.future", "office.future", "shell.other", "code.apply_patch", "mcp.unknown")
	for _, name := range names {
		expected, ok := want[name]
		switch {
		case ok:
		case len(name) > 8 && name[:8] == "browser.":
			expected = "browser"
		case len(name) > 5 && (name[:5] == "docx." || name[:5] == "pptx." || name[:5] == "xlsx."):
			expected = "document_mutation"
		default:
			expected = "generic"
		}
		if got := toolResultCategory(name); got != expected {
			t.Errorf("toolResultCategory(%s) = %q, want %q", name, got, expected)
		}
	}
}
