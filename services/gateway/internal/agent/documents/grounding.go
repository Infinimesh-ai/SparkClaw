// Grounded summary builders for the document-mutation strategy.

package documents

import (
	"path"
	"path/filepath"
	"strings"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolspec"
)

func GroundedDocumentMutationSummary(calls []app.ToolCall) (string, bool) {
	for i := len(calls) - 1; i >= 0; i-- {
		call := calls[i]
		if !toolCallCompleted(call) || !IsDocumentMutationTool(call.Tool) {
			continue
		}
		result, ok := anyMap(call.Result)
		if !ok {
			continue
		}
		if outputPath := cleanOptionalString(result["output_path"]); outputPath != "" {
			// The summary also appears in run lists, so it names the file, not
			// where the Gateway stores it.
			return "修改好的文件：" + path.Base(filepath.ToSlash(outputPath)), true
		}
	}
	return "", false
}

func IsDocumentMutationTool(tool string) bool {
	if strings.HasPrefix(tool, "docx.") || strings.HasPrefix(tool, "pptx.") || strings.HasPrefix(tool, "xlsx.") {
		return true
	}
	switch tool {
	case toolspec.TextReplaceText, toolspec.OfficeReplaceText, toolspec.PDFTransform:
		return true
	default:
		return false
	}
}

func IsTerminalApprovedActionTool(tool string) bool {
	return IsDocumentMutationTool(tool)
}

// PendingMutationApprovalSummary answers a run whose latest document
// mutation waits for the owner's approval.
func PendingMutationApprovalSummary(goal string, calls []app.ToolCall) (string, bool) {
	for i := len(calls) - 1; i >= 0; i-- {
		call := calls[i]
		if call.Status == app.ToolCallStatusApprovalPending && IsDocumentMutationTool(call.Tool) {
			return workflowprofile.PendingApprovalAnswer(goal), true
		}
	}
	return "", false
}
