// Grounded summary builders for the sandboxed-shell strategy.
package agent

import (
	"strings"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolspec"
)

func groundedShellSummary(goal, fallback string, calls []app.ToolCall) (string, bool) {
	answer, ok := shellAnswerFromCalls(goal, calls)
	if !ok {
		return "", false
	}
	lines := []string{
		"Sandboxed shell result:",
		answer,
	}
	return strings.Join(lines, "\n"), true
}

func shellAnswerFromCalls(goal string, calls []app.ToolCall) (string, bool) {
	for i := len(calls) - 1; i >= 0; i-- {
		call := calls[i]
		if call.Tool != toolspec.ShellExecSandboxed {
			continue
		}
		if call.Status == app.ToolCallStatusApprovalPending {
			return workflowprofile.PendingApprovalAnswer(goal), true
		}
		if !call.Status.Completed() && !call.Status.Failed() {
			continue
		}
		result, ok := workflowprofile.AnyMap(call.Result)
		if !ok {
			if call.Error != "" {
				return "Command: " + workflowprofile.QuoteInline(workflowprofile.StringValue(call.Arguments["command"])) + "\nStatus: " + string(call.Status) + "\nError: " + call.Error, true
			}
			continue
		}
		lines := []string{
			"Command: " + workflowprofile.QuoteInline(workflowprofile.StringValue(call.Arguments["command"])),
			"Tool status: " + string(call.Status),
		}
		if status := workflowprofile.CleanOptionalString(result["status"]); status != "" {
			lines = append(lines, "Sandbox status: "+status)
		}
		if backend := workflowprofile.CleanOptionalString(result["backend"]); backend != "" {
			lines = append(lines, "Backend: "+backend)
		}
		if network := workflowprofile.CleanOptionalString(result["network"]); network != "" {
			lines = append(lines, "Network: "+network)
		}
		if call.Error != "" {
			lines = append(lines, "Error: "+call.Error)
		}
		if stdout := workflowprofile.CleanOptionalString(result["stdout"]); stdout != "" {
			lines = append(lines, "", "Stdout:", shellOutputLines(stdout, 8, 1200))
		}
		if stderr := workflowprofile.CleanOptionalString(result["stderr"]); stderr != "" {
			lines = append(lines, "", "Stderr:", shellOutputLines(stderr, 6, 900))
		}
		if ref := workflowprofile.CleanOptionalString(call.ObservationRef); ref != "" {
			lines = append(lines, "Observation: "+ref)
		}
		return strings.Join(lines, "\n"), true
	}
	return "", false
}

func shellOutputLines(output string, maxLines, maxChars int) string {
	lines := boundedContentLines(output, maxLines, maxChars)
	if len(lines) == 0 {
		return "- " + trimForEpisode(strings.Join(strings.Fields(output), " "), 220)
	}
	for i, line := range lines {
		lines[i] = "- " + line
	}
	return strings.Join(lines, "\n")
}
