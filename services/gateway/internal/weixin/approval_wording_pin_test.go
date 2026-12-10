package weixin

import (
	"testing"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolspec"
)

// TestApprovalActionTextIsPinned pins the WeChat action phrase of every
// built-in tool when its approval carries only the generic summary.
func TestApprovalActionTextIsPinned(t *testing.T) {
	want := map[string]string{
		toolspec.DOCXReplaceParagraph: "修改 Word 文档中的一段正文",
		toolspec.DOCXInsertParagraph:  "在 Word 文档中插入一段正文",
		toolspec.DOCXDeleteParagraph:  "删除 Word 文档中的一段正文",
		toolspec.DOCXSetTextStyle:     "调整 Word 文档段落样式",
		toolspec.OfficeReplaceText:    "替换 Office 文档中的指定文本",
		toolspec.ShellExecSandboxed:   "执行一条沙箱命令",
		toolspec.FileDelete:           "删除文件到回收区",
		toolspec.MemoryWriteSensitive: "写入敏感记忆",
	}
	for _, name := range append(toolspec.Names(), "mcp.unknown") {
		expected, ok := want[name]
		if !ok {
			expected = "执行一个需要确认的操作"
		}
		for _, summary := range []string{"", "  ", "Approve " + name} {
			if got := approvalActionText(app.Approval{Tool: name, Summary: summary}); got != expected {
				t.Errorf("approvalActionText(%s, %q) = %q, want %q", name, summary, got, expected)
			}
		}
	}
	if got := approvalActionText(app.Approval{Tool: toolspec.FileDelete, Summary: " 删除 a.txt "}); got != "删除 a.txt" {
		t.Fatalf("dedicated summary = %q", got)
	}
}
