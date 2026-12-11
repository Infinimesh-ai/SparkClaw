// Grounded summary entry point and strategy dispatch. Per-strategy
// builders live in the grounding_*.go files alongside this one.
package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/textlang"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolspec"
)

// Fallback strategy identifiers recorded in fallback.policy_applied audit events.
// Each grounded summary builder is bound to its strategy in groundedSummaryWithStrategy,
// so the audit no longer sniffs user-facing display strings.
const (
	strategyGroundedResult     = "grounded_result"
	strategyDocumentMutation   = "document_mutation_result"
	strategyWeatherFailure     = "weather_failure"
	strategyWeatherCard        = "weather_card_result"
	strategyExplicitFailure    = "explicit_failure"
	strategyCodeDiagnostics    = "code_diagnostics_result"
	strategyFileSearch         = "file_search_result"
	strategyFileReadNoFinal    = "files.read_no_final"
	strategyBrowserReadNoFinal = "browser.read_no_final"
	strategySandboxShell       = "sandbox_shell_result"
	strategyLocalMindTask      = "localmind_task_result"
)

func (r Runtime) applyGroundedSummary(ctx context.Context, sessionID, runID, goal, fallback string, calls []app.ToolCall) string {
	summary, strategy := groundedSummaryWithStrategy(goal, fallback, calls)
	if fallbackPolicyEligible(fallback) && r.store != nil {
		for _, source := range verifiedRunResultSummaries {
			if !source.Applies(calls) {
				continue
			}
			if run, ok, err := r.store.GetRun(ctx, runID); err == nil && ok && run.SessionID == sessionID {
				if result, verified := source.Summarize(goal, run, calls); verified {
					summary, strategy = result, strategyGroundedResult
				}
			}
		}
	}
	if summary != fallback && fallbackPolicyEligible(fallback) {
		r.addAudit(ctx, app.AuditEvent{
			SessionID: sessionID,
			RunID:     runID,
			Actor:     "runtime",
			Type:      "fallback.policy_applied",
			Summary:   "Applied grounded fallback policy after missing or unusable final answer",
			Fields: map[string]any{
				"strategy":         strategy,
				"had_final":        strings.TrimSpace(fallback) != "",
				"fallback_blocked": workflowprofile.LooksIncompleteAnswer(fallback),
				"tools":            toolNamesForAudit(calls),
			},
		})

	}
	return summary
}

func fallbackPolicyEligible(fallback string) bool {
	cleaned := workflowprofile.CleanUserFinalAnswer(fallback)
	return cleaned == "" || workflowprofile.LooksIncompleteAnswer(cleaned)
}

func toolNamesForAudit(calls []app.ToolCall) []string {
	names := []string{}
	for _, call := range calls {
		if strings.TrimSpace(call.Tool) != "" {
			names = append(names, call.Tool)
		}
	}
	return workflowprofile.UniqueNonEmpty(names)
}

func groundedSummary(goal, fallback string, calls []app.ToolCall) string {
	summary, _ := groundedSummaryWithStrategy(goal, fallback, calls)
	return summary
}

func groundedSummaryWithStrategy(goal, fallback string, calls []app.ToolCall) (string, string) {
	if grounded, strategy, ok := groundedSummaryFrom(groundedSummaryReceipt, goal, fallback, calls); ok {
		return grounded, strategy
	}
	if grounded, ok := groundedLocalMindTaskSummary(calls); ok {
		return grounded, strategyLocalMindTask
	}
	if cleaned := workflowprofile.CleanUserFinalAnswer(fallback); cleaned != "" && !workflowprofile.LooksIncompleteAnswer(cleaned) {
		return cleaned, strategyGroundedResult
	}
	if grounded, strategy, ok := groundedSummaryFrom(groundedSummaryCompletedAction, goal, fallback, calls); ok {
		return grounded, strategy
	}
	if grounded, strategy, ok := groundedSummaryFrom(groundedSummaryToolFailure, goal, fallback, calls); ok {
		return grounded, strategy
	}
	if owner := strings.TrimSpace(fallback); isOwnerIncompleteAnswer(owner) {
		// Already explained with the workflow's own reason; a tool-level
		// sentence would only be vaguer.
		return owner, strategyExplicitFailure
	}
	if grounded, ok := groundedFailureSummary(goal, calls); ok {
		return grounded, strategyExplicitFailure
	}
	if grounded, strategy, ok := groundedSummaryFrom(groundedSummaryPendingAction, goal, fallback, calls); ok {
		return grounded, strategy
	}
	if grounded, strategy, ok := groundedSummaryFrom(groundedSummaryResultCard, goal, fallback, calls); ok {
		return grounded, strategy
	}
	if grounded, strategy, ok := groundedSummaryFrom(groundedSummaryVerifiedAction, goal, fallback, calls); ok {
		return grounded, strategy
	}
	if grounded, ok := groundedCodeDiagnosticsSummary(goal, fallback, calls); ok {
		return grounded, strategyCodeDiagnostics
	}
	if grounded, strategy, ok := groundedFileReadSummary(goal, fallback, calls); ok {
		return grounded, strategy
	}
	if grounded, ok := groundedFileSearchSummary(goal, fallback, calls); ok {
		return grounded, strategyFileSearch
	}
	if grounded, strategy, ok := groundedSummaryFrom(groundedSummaryRead, goal, fallback, calls); ok {
		return grounded, strategy
	}
	if grounded, ok := groundedImageInspectSummary(goal, fallback, calls); ok {
		return grounded, strategyGroundedResult
	}
	if grounded, ok := groundedWebSearchSummary(goal, fallback, calls); ok {
		return grounded, strategyGroundedResult
	}
	if grounded, ok := groundedShellSummary(goal, fallback, calls); ok {
		return grounded, strategySandboxShell
	}
	return fallback, strategyGroundedResult
}

func isLocalMindWorkflow(id app.WorkflowID) bool {
	switch id {
	case app.WorkflowLocalMindRead, app.WorkflowLocalMindWrite, app.WorkflowLocalMindQuery, app.WorkflowLocalMindCancel:
		return true
	default:
		return false
	}
}

// groundedLocalMindTaskSummary replaces the model answer only for runs that
// executed one of the explicit LocalMind task workflows; a LocalMind tool
// observed inside any other workflow keeps that workflow's own grounding.
func groundedLocalMindTaskSummary(calls []app.ToolCall) (string, bool) {
	for index := len(calls) - 1; index >= 0; index-- {
		call := calls[index]
		if !workflowprofile.ToolCallCompleted(call) || !isLocalMindTaskToolCall(call) || !isLocalMindWorkflow(call.WorkflowID) {
			continue
		}
		output, ok := workflowprofile.AnyMap(call.Result)
		if !ok {
			continue
		}
		taskID := strings.TrimSpace(workflowprofile.StringValue(output["taskId"]))
		status := strings.ToLower(strings.TrimSpace(workflowprofile.StringValue(output["status"])))
		terminal, terminalOK := output["terminal"].(bool)
		if taskID == "" || taskID == "<nil>" || status == "" || status == "<nil>" || !terminalOK {
			continue
		}
		if !terminal && (call.WorkflowID == app.WorkflowLocalMindRead || call.WorkflowID == app.WorkflowLocalMindWrite) && strings.TrimSpace(workflowprofile.StringValue(call.Arguments["wait_ms"])) == "0" {
			return fmt.Sprintf("LocalMind 任务 `%s` 等待已达到 10 分钟上限，最新状态：%s。", taskID, status), true
		}
		if status == "completed" {
			if result := localMindResultText(output["result"]); result != "" {
				return fmt.Sprintf("%s\n\nLocalMind 任务 `%s`：completed", result, taskID), true
			}
		}
		if status == "failed" {
			if detail := localMindResultText(output["error"]); detail != "" {
				return fmt.Sprintf("LocalMind 任务 `%s` 失败：%s", taskID, detail), true
			}
		}
		if status == "cancelled" || status == "canceled" {
			return fmt.Sprintf("LocalMind 任务 `%s` 已取消。", taskID), true
		}
		return fmt.Sprintf("LocalMind 任务 `%s` 当前状态：%s。", taskID, status), true
	}
	return "", false
}

func localMindResultText(value any) string {
	if value == nil {
		return ""
	}
	if text, ok := value.(string); ok {
		return strings.TrimSpace(text)
	}
	if object, ok := workflowprofile.AnyMap(value); ok {
		for _, key := range []string{"answer", "message", "summary"} {
			if text := strings.TrimSpace(workflowprofile.StringValue(object[key])); text != "" && text != "<nil>" {
				return text
			}
		}
	}
	raw, err := json.Marshal(value)
	if err != nil || string(raw) == "null" || string(raw) == "{}" {
		return ""
	}
	return trimForEpisode(string(raw), 4000)
}

func groundedFailureSummary(goal string, calls []app.ToolCall) (string, bool) {
	failed := failedToolCalls(calls)
	if len(failed) == 0 {
		return "", false
	}
	if !isActionOrModificationGoal(goal) && !hasNonReadFailedTool(failed) {
		return "", false
	}
	return ownerIncomplete(textlang.IsChinese(goal), ownerToolFailureReason(failed[len(failed)-1])), true
}

func failedToolCalls(calls []app.ToolCall) []app.ToolCall {
	out := []app.ToolCall{}
	laterCompleted := map[string]bool{}
	for i := len(calls) - 1; i >= 0; i-- {
		call := calls[i]
		if workflowprofile.ToolCallCompleted(call) {
			laterCompleted[call.Tool] = true
			continue
		}
		if call.Status.Failed() || call.Status == app.ToolCallStatusBlocked || call.Status == app.ToolCallStatusRejected {
			if laterCompleted[call.Tool] {
				continue
			}
			out = append(out, call)
		}
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out
}

func hasNonReadFailedTool(calls []app.ToolCall) bool {
	for _, call := range calls {
		if !isReadOnlyEvidenceTool(call.Tool) {
			return true
		}
	}
	return false
}

func isReadOnlyEvidenceTool(tool string) bool {
	switch tool {
	case toolspec.FilesRead, toolspec.FilesSearch, toolspec.BrowserRead, toolspec.WebSearch, toolspec.MemorySearch, toolspec.PDFExtractText:
		return true
	default:
		return false
	}
}

func isActionOrModificationGoal(goal string) bool {
	lower := strings.ToLower(goal)
	return workflowprofile.ContainsAny(lower,
		"modify", "edit", "replace", "delete", "remove", "write", "create", "update", "change", "send", "forward", "deliver",
		"修改", "编辑", "替换", "删除", "删掉", "移除", "写入", "生成", "创建", "改成", "换成", "发送", "发给", "发到", "转发", "投递", "传给",
	)
}
