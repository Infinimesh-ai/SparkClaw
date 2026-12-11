package agent

import (
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolspec"
)

// The extension points for what a domain's tools mean to the core's
// approval, completion and failure handling. The composition files
// (domains*.go) register them.

// terminalApprovedActionTools report whether a completed approved call of a
// tool ends its run with a grounded summary.
var terminalApprovedActionTools []func(tool string) bool

func isTerminalApprovedActionTool(tool string) bool {
	for _, matches := range terminalApprovedActionTools {
		if matches(tool) {
			return true
		}
	}
	return false
}

// outputCopyMutationTools report whether a tool writes its change to a new
// output and leaves the original unchanged, so a failure of the tool tells
// the owner the original is unchanged.
var outputCopyMutationTools []func(tool string) bool

func isOutputCopyMutationTool(tool string) bool {
	for _, matches := range outputCopyMutationTools {
		if matches(tool) {
			return true
		}
	}
	return false
}

// approvalComposers word the approval of a tool whose toolspec Approval
// names the composer.
var approvalComposers = map[toolspec.ApprovalComposer]func(args map[string]any) string{}

// unlistedToolApprovalSummaries word the approval of a tool absent from
// toolspec; the first that answers wins.
var unlistedToolApprovalSummaries []func(name string, args map[string]any) (string, bool)

// toolOutputPathSources list the workspace-relative files a completed tool
// call wrote, in order.
var toolOutputPathSources []func(call app.ToolCall, workspaceRoot string) []string

func toolOutputPaths(call app.ToolCall, workspaceRoot string) []string {
	var paths []string
	for _, source := range toolOutputPathSources {
		paths = append(paths, source(call, workspaceRoot)...)
	}
	return paths
}
