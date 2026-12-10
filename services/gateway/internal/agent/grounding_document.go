// Grounded summary builders for the document-mutation strategy.
package agent

import (
	documentworkflow "github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/documents"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

func groundedDocumentPendingApprovalSummary(goal string, calls []app.ToolCall) (string, bool) {
	for i := len(calls) - 1; i >= 0; i-- {
		call := calls[i]
		if call.Status == app.ToolCallStatusApprovalPending && documentworkflow.IsDocumentMutationTool(call.Tool) {
			return pendingApprovalAnswer(goal), true
		}
	}
	return "", false
}
