package documents

import (
	"strings"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

// An unavailable visual object must keep coverage partial, but must not hide
// successfully acquired text. Source/version failures and unfinished traversal
// cannot enter this path. The run remains blocked and carries its limitation.
func DocumentCanPresentPartialEvidence(run app.AgentRun, calls []app.ToolCall) bool {
	if !IsScopedDocumentRead(run.Workflow) {
		return false
	}
	facts := run.Workflow.Route.Facts
	if facts[DocumentReadFactPrefix+"scope_status"] != "partial" || facts[DocumentReadFactPrefix+"next_cursor"] != "" {
		return false
	}
	assessment := run.Workflow.Nodes[DocumentReadNodeID].LastAssessment
	if assessment == nil || assessment.ReasonCode != "document_scope_incomplete" {
		return false
	}
	for _, call := range calls {
		if output, ok := anyMap(call.Result); ok && toolCallCompleted(call) && DocumentContentCapability(call.Capability) && strings.TrimSpace(firstNonEmptyString(output["content"], output["summary"])) != "" {
			return true
		}
	}
	return false
}

// DocumentContentCapability reports whether a call's archived output is
// document text for finalization: a complete read, or passages retrieved
// from an indexed large document.
func DocumentContentCapability(capability string) bool {
	return capability == app.ToolCapabilityDocumentRead || capability == app.ToolCapabilityDocumentReadRange ||
		capability == app.ToolCapabilityDocumentSummarize
}
