package agent

import (
	"regexp"
	"strings"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/textlang"
)

// Owner-facing failure sentences. A tool's raw error ("document apply
// preservation_mismatch: …", "due_time must be RFC3339 …") and the workflow
// reason code stay on the tool call and in the audit; the conversation gets a
// plain sentence in the request's language. Every sentence starts with a
// blocked-answer fragment so run classification is unchanged.

type ownerSentence struct{ zh, en string }

func (s ownerSentence) text(chinese bool) string {
	if chinese {
		return s.zh
	}
	return s.en
}

func isOwnerIncompleteAnswer(answer string) bool {
	return strings.HasPrefix(answer, workflowprofile.BlockedAnswerTaskIncomplete+"：") || strings.HasPrefix(answer, workflowprofile.BlockedAnswerCouldNotContinue+": ")
}

func ownerIncomplete(chinese bool, reason ownerSentence) string {
	if chinese {
		return workflowprofile.BlockedAnswerTaskIncomplete + "：" + reason.zh
	}
	return workflowprofile.BlockedAnswerCouldNotContinue + ": " + reason.en
}

var documentPipelineErrorPattern = regexp.MustCompile(`\bdocument [a-z_]+ ([a-z_]+):`)

var documentFailureSentences = map[string]ownerSentence{
	"parse_failed":          {"无法读取这个文件的内容，文件可能已损坏或格式不受支持。", "The file could not be read; it may be damaged or in an unsupported format."},
	"format_unsupported":    {"不支持这种文件格式。", "This file format is not supported."},
	"mutation_unsupported":  {"这个文件包含目前不支持修改的内容，没有生成修改后的文件。", "The file contains content that cannot be edited yet, so no edited copy was made."},
	"preservation_mismatch": {"修改后的文件没有通过完整性检查，已经丢弃，没有生成新文件。", "The edited copy failed its integrity check and was discarded."},
	"target_not_found":      {"没有在文件里找到要修改的内容，请确认原文后再试。", "The text to change was not found in the file. Check the original wording and try again."},
	"target_ambiguous":      {"文件里有多处符合要修改的内容，请说明具体是哪一处。", "Several places in the file match; please say which one to change."},
	"match_count_mismatch":  {"要修改的内容出现次数与预期不一致，为避免改错，没有执行修改。", "The text to change appears a different number of times than expected, so nothing was changed."},
	"output_conflict":       {"无法写入修改后的文件，请稍后重试。", "The edited copy could not be written. Please try again later."},
	"operation_timeout":     {"处理这个文件超时了，请稍后重试。", "Processing the file timed out. Please try again later."},
	"resource_invalid":      {"文件在读取之后发生了变化，请重新发起这次修改。", "The file changed after it was read. Please make the request again."},
	"enrichment_failed":     {"文件里的图片等内容暂时无法分析。", "Images or other embedded content in the file could not be analyzed right now."},
	"strategy_deferred":     {"这个文件太大，暂不支持直接处理。", "This file is too large to process directly for now."},
	"target_changed":        {"文件在读取之后发生了变化，请重新发起这次修改。", "The file changed after it was read. Please make the request again."},
}

var (
	// browserRouteDiverged is a workflow decision, not a browser fault: the
	// page left the site the request was about, so nothing more was done.
	browserRouteDiverged = ownerSentence{"网页跳到了这次任务目标之外的网站，为避免在错误的页面上操作，已经停下，没有继续操作。浏览器本身可以正常使用。", "The page moved to a site outside this request's target, so the task stopped there to avoid acting on the wrong page. The browser itself is working."}
	originalUnchanged    = ownerSentence{"原文件保持不变。", "The original file is unchanged."}
	actionRejected       = ownerSentence{"你已拒绝，这项操作没有执行。", "You declined, so the action was not performed."}
	stepFailed           = ownerSentence{"这一步没能完成，请稍后重试。", "This step could not be completed. Please try again later."}
)

func ownerToolFailureReason(call app.ToolCall) ownerSentence {
	if call.Status == app.ToolCallStatusRejected {
		return actionRejected
	}
	raw := strings.TrimSpace(call.Error)
	lower := strings.ToLower(raw)
	mutation := isOutputCopyMutationTool(call.Tool)
	if match := documentPipelineErrorPattern.FindStringSubmatch(raw); len(match) == 2 {
		if sentence, ok := documentFailureSentences[match[1]]; ok {
			return withOriginalUnchanged(sentence, mutation)
		}
	}
	switch app.ToolErrorCode(call.ErrorCode) {
	// Retrying does not help until the owner sets up the Info service.
	case app.ToolErrorInfoNotConfigured:
		return ownerSentence{"天气和搜索服务还没有配置凭据，请先在 SparkClaw 里完成配置。", "The weather and search service has no credentials yet. Set it up in SparkClaw first."}
	case app.ToolErrorInfoAuthFailed:
		return ownerSentence{"天气和搜索服务的凭据无效或已过期，请检查 SparkClaw 里的配置。", "The weather and search service rejected its credentials. Check them in SparkClaw."}
	}
	switch {
	case strings.HasPrefix(call.Tool, "browser.") && strings.Contains(lower, "browser_route_diverged"):
		return browserRouteDiverged
	case strings.HasPrefix(call.Tool, "reminders."):
		switch {
		case strings.Contains(lower, "due_time"):
			return ownerSentence{"没能识别提醒时间，请换一种说法再试，例如“明天上午 9 点”。", "The reminder time was not understood. Please rephrase it, for example \"tomorrow at 9 am\"."}
		case strings.Contains(lower, "timezone"):
			return ownerSentence{"没能识别提醒使用的时区，请说明时区后再试。", "The reminder's time zone was not understood. Please name the time zone and try again."}
		case strings.Contains(lower, "not found"):
			return ownerSentence{"没有找到这条提醒，它可能已经触发或被取消。", "That reminder was not found; it may have fired or been cancelled already."}
		}
		return ownerSentence{"提醒没有设置成功，请稍后重试。", "The reminder could not be saved. Please try again later."}
	case strings.Contains(lower, "not matched"):
		return withOriginalUnchanged(documentFailureSentences["target_not_found"], mutation)
	case strings.Contains(lower, "file not found") || strings.Contains(lower, "no such file"):
		return ownerSentence{"没有找到这个文件，请重新发送文件后再试。", "The file was not found. Please send it again."}
	case strings.Contains(lower, "deadline exceeded") || strings.Contains(lower, "timeout") || strings.Contains(lower, "timed out"):
		return ownerSentence{"处理超时了，请稍后重试。", "The request timed out. Please try again later."}
	}
	return withOriginalUnchanged(stepFailed, mutation)
}

func withOriginalUnchanged(sentence ownerSentence, mutation bool) ownerSentence {
	if !mutation {
		return sentence
	}
	return ownerSentence{sentence.zh + originalUnchanged.zh, sentence.en + " " + originalUnchanged.en}
}

// blockedReasonSentences covers workflow reason codes reached without a
// failed tool call that explains them.
var blockedReasonSentences = []struct {
	prefix   string
	sentence ownerSentence
}{
	{"document_edit", ownerSentence{"这次没能生成修改后的文件，原文件保持不变。", "No edited copy could be made; the original file is unchanged."}},
	{"document_", ownerSentence{"没能读取这个文件，请稍后重试。", "The file could not be read. Please try again later."}},
	{"schedule_create", ownerSentence{"提醒没有设置成功，请稍后重试。", "The reminder could not be saved. Please try again later."}},
	{"schedule_target_ambiguous", ownerSentence{"有多条提醒都符合，请说明是哪一条。", "Several reminders match; please say which one."}},
	{"schedule_target", ownerSentence{"没有找到要修改的提醒，它可能已经触发或被取消。", "The reminder to change was not found; it may have fired or been cancelled already."}},
	{"schedule_", ownerSentence{"提醒操作没有完成，请稍后重试。", "The reminder action did not complete. Please try again later."}},
	{"browser_dns_resolution_failed", ownerSentence{"找不到这个网站（域名解析失败），请检查网址后再试。", "The website could not be found (DNS lookup failed). Check the address and try again."}},
	{"browser_navigation_failed", ownerSentence{"网页没能加载出来，请稍后重试。", "The web page failed to load. Please try again later."}},
	{"browser_command_timeout", ownerSentence{"打开网页超时了，请稍后重试。", "Opening the web page timed out. Please try again later."}},
	{"browser_open_failed", ownerSentence{"没能打开这个网页，请稍后重试。", "The web page could not be opened. Please try again later."}},
	{"browser_route_diverged", browserRouteDiverged},
	{"browser_action_failed", ownerSentence{"网页上的这一步操作没有成功，没有继续往下操作，请换个说法或稍后重试。", "That step on the web page did not succeed, so nothing further was done. Please rephrase or try again later."}},
	{"browser_click_failed", ownerSentence{"网页上的这一步操作没有成功，没有继续往下操作，请换个说法或稍后重试。", "That step on the web page did not succeed, so nothing further was done. Please rephrase or try again later."}},
	{"browser_current_tab_unavailable", ownerSentence{"没有可以接着操作的网页，刚才的页面可能已经关闭。请告诉我要打开的网址。", "There is no open web page to go on with; the earlier one may have been closed. Please give me the address to open."}},
	{"browser_", ownerSentence{"浏览器暂时不可用，没能完成网页操作，请稍后重试。", "The browser is unavailable right now, so the web page action did not complete. Please try again later."}},
	{"interaction_target_mismatch", ownerSentence{"没能在网页上找到适合这一步的输入框或按钮，没有继续操作，请说得更具体一些后再试。", "No input field or control on the page fit that step, so nothing further was done. Please be more specific and try again."}},
	{"interaction_loop_detected", ownerSentence{"网页操作没有新的进展（重复操作了同一个控件），已经停下。", "The web page action made no further progress (the same control was used again), so the task stopped."}},
	{"interaction_", ownerSentence{"网页操作没有完成，请稍后重试。", "The web page action did not complete. Please try again later."}},
	{"draft_", ownerSentence{"网页表单没有填写完成，没有提交任何内容。", "The web form was not completed, and nothing was submitted."}},
	{"snapshot_", ownerSentence{"网页内容已经变化，请重新发起这次操作。", "The web page changed. Please make the request again."}},
	{"unsafe_click", ownerSentence{"为避免误操作，没有点击这个网页元素。", "To avoid a mistake, that page element was not clicked."}},
	{"email_", ownerSentence{"邮件操作没有完成，请稍后重试。", "The email action did not complete. Please try again later."}},
	{"weather_", ownerSentence{"暂时查不到天气，请稍后重试。", "The weather is unavailable right now. Please try again later."}},
	{"info_search", ownerSentence{"搜索暂时没有完成，请稍后重试。", "The search did not complete. Please try again later."}},
	{"localmind_task_cancelled", ownerSentence{"LocalMind 任务已取消。", "The LocalMind task was cancelled."}},
	{"localmind_task_wait_timeout", ownerSentence{"LocalMind 任务等待超时，请稍后查看结果。", "The LocalMind task is taking too long; check its result later."}},
	{"localmind_", ownerSentence{"LocalMind 任务没有完成，请稍后重试。", "The LocalMind task did not complete. Please try again later."}},
	{"coding_agent", ownerSentence{"编程助手没有完成这项操作，请稍后重试。", "The coding agent did not complete this action. Please try again later."}},
}

var blockedReasonFallback = ownerSentence{"这次处理暂时没能完成，请稍后重试。", "This request could not be completed right now. Please try again later."}

func blockedReasonSentence(reasonCode string) ownerSentence {
	for _, item := range blockedReasonSentences {
		if strings.HasPrefix(reasonCode, item.prefix) {
			return item.sentence
		}
	}
	return blockedReasonFallback
}

func blockedWorkflowReasonCode(state *app.WorkflowState) (string, app.WorkflowNodeID) {
	if state == nil {
		return "", ""
	}
	for _, nodeID := range state.ActiveNodeIDs {
		if assessment := state.Nodes[nodeID].LastAssessment; assessment != nil && assessment.ReasonCode != "" {
			return assessment.ReasonCode, nodeID
		}
	}
	for nodeID, node := range state.Nodes {
		if node.LastAssessment != nil && node.LastAssessment.ReasonCode != "" && node.Status == app.WorkflowNodeBlocked {
			return node.LastAssessment.ReasonCode, nodeID
		}
	}
	return "", ""
}

// ownerBlockedWorkflowText explains a blocked workflow: the last failed tool
// call of the blocked node when its error says more than "a step failed",
// otherwise the node's reason code.
func ownerBlockedWorkflowText(state *app.WorkflowState, goal string, calls []app.ToolCall) string {
	chinese := textlang.IsChinese(goal)
	reasonCode, nodeID := blockedWorkflowReasonCode(state)
	for index := len(calls) - 1; index >= 0; index-- {
		call := calls[index]
		if nodeID != "" && call.WorkflowNodeID != "" && call.WorkflowNodeID != nodeID {
			continue
		}
		if call.Status.Failed() || call.Status == app.ToolCallStatusBlocked || call.Status == app.ToolCallStatusRejected {
			if reason := ownerToolFailureReason(call); reason.zh != stepFailed.zh && reason.zh != withOriginalUnchanged(stepFailed, true).zh {
				return ownerIncomplete(chinese, reason)
			}
			break
		}
		if workflowprofile.ToolCallCompleted(call) {
			break
		}
	}
	return ownerIncomplete(chinese, blockedReasonSentence(reasonCode))
}
