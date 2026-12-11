// Grounded summary builders for the browser-automation, browser-tabs,
// browser-screenshot, and browser-read strategies.
package browser

import (
	"fmt"
	"slices"
	"strings"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/textlang"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolspec"
)

func GroundedAutomationSummary(goal, fallback string, calls []app.ToolCall) (string, bool) {
	if failure, ok := browserInteractionFailureAnswerFromCalls(calls); ok {
		return failure, true
	}
	if result, ok := VerifiedResultAnswerFromCalls(goal, calls); ok {
		return result, true
	}
	if tabs, ok := TabsAnswerFromCalls(calls); ok {
		return tabs, true
	}
	if screenshot, ok := browserScreenshotAnswerFromCalls(goal, fallback, calls); ok {
		return screenshot, true
	}
	return "", false
}

func VerifiedResultAnswerFromCalls(goal string, calls []app.ToolCall) (string, bool) {
	snapshotIndex := LatestResultSnapshot(calls)
	if snapshotIndex < 0 {
		return "", false
	}
	snapshot, ok := browserSnapshotPayload(calls[snapshotIndex].Result)
	if !ok || cleanOptionalString(snapshot["presentation"]) != string(app.BrowserPresentationVisible) {
		return "", false
	}
	for index := len(calls) - 1; index > snapshotIndex; index-- {
		call := calls[index]
		if call.Tool != toolspec.BrowserAssessGoal || !toolCallCompleted(call) {
			continue
		}
		assessment := browserOutcomePayload(call.Result)
		if strings.TrimSpace(stringValue(assessment["status"])) != "succeeded" ||
			!boolLikeValue(assessment["goal_satisfied"]) {
			continue
		}
		if snapshotID := cleanOptionalString(assessment["snapshot_id"]); snapshotID != "" && cleanOptionalString(snapshot["snapshot_id"]) == snapshotID {
			if resultURL := cleanOptionalString(snapshot["url"]); resultURL != "" {
				return browserResultAnswer(goal, resultURL, snapshot, calls[snapshotIndex].Result), true
			}
		}
	}
	return "", false
}

// Opening a destination finishes at the validated result snapshot; unlike an
// interaction, it does not call assess_goal. Use the workflow's accepted result,
// not an arbitrary successful snapshot or its requested presentation lane.
func WorkflowResultAnswer(goal string, run app.AgentRun, calls []app.ToolCall) (string, bool) {
	state := run.Workflow
	if state == nil || state.Status != app.WorkflowStatusSucceeded || state.Browser == nil || state.Browser.Result == nil ||
		(state.Plan.ProfileID != app.WorkflowBrowserAutomation && state.Plan.ProfileID != app.WorkflowBrowserInteraction) {
		return "", false
	}
	evidence := state.Browser.Result
	index := LatestResultSnapshot(calls)
	if index < 0 || evidence.VerifiedAt.IsZero() || evidence.VisibleSnapshotID == "" || evidence.VisibleSnapshotDigest == "" ||
		evidence.VisiblePageID == "" || evidence.VisibleSession.Generation == 0 || evidence.Target.CanonicalURL == "" {
		return "", false
	}
	call := calls[index]
	if call.RunID != run.ID || call.WorkflowID != state.Plan.ProfileID || !slices.Contains(evidence.SourceToolCallIDs, call.ID) {
		return "", false
	}
	snapshot, ok := browserSnapshotPayload(call.Result)
	if !ok || cleanOptionalString(snapshot["snapshot_id"]) != evidence.VisibleSnapshotID ||
		cleanOptionalString(snapshot["digest"]) != evidence.VisibleSnapshotDigest ||
		cleanOptionalString(snapshot["page_id"]) != evidence.VisiblePageID ||
		browserSessionGenerationString(snapshot["session_generation"]) != fmt.Sprint(evidence.VisibleSession.Generation) ||
		cleanOptionalString(snapshot["presentation"]) != string(app.BrowserPresentationVisible) ||
		cleanOptionalString(snapshot["owner_id"]) != evidence.VisibleSession.OwnerID ||
		cleanOptionalString(snapshot["profile_id"]) != evidence.VisibleSession.ProfileID ||
		cleanOptionalString(snapshot["provider_session_ref"]) != evidence.VisibleSession.ProviderSessionRef ||
		!BrowserLoginResumeURLUsable(cleanOptionalString(snapshot["url"])) ||
		BrowserSafeResultURL(evidence.Target, cleanOptionalString(snapshot["url"])) != evidence.Target.CanonicalURL {
		return "", false
	}
	answer := browserResultAnswer(goal, evidence.Target.CanonicalURL, snapshot, call.Result)
	if IsBrowserInteractionR4(state) {
		answer = InteractionR4Answer(goal, answer, state)
	}
	return answer, true
}

// InteractionR4Answer lists the performed actions in order, with
// filled values hidden, and says plainly when the action cap stopped the run
// before the goal was verified.
func InteractionR4Answer(goal, answer string, state *app.WorkflowState) string {
	cjk := textlang.DetectHan(goal) == textlang.UnifiedHan
	if state.Browser.Result != nil && state.Browser.Result.ActionLimitReached {
		limit := BrowserInteractionR4ActionCap(state)
		completed, prefix := "浏览器操作已完成，", fmt.Sprintf("已达到本次 %d 步操作上限，目标尚未确认完成。", limit)
		if !cjk {
			completed, prefix = "Browser automation completed. ", fmt.Sprintf("Reached the limit of %d actions before the goal was verified. ", limit)
		}
		// The completion sentence must not survive a partial result; the
		// limit sentence always leads.
		answer = strings.TrimSpace(strings.Replace(answer, completed, "", 1))
		if cjk && answer != "" {
			answer = prefix + "最后一次校验通过的" + answer
		} else if answer != "" {
			answer = prefix + "The last validated state: " + answer
		} else {
			answer = strings.TrimSpace(prefix)
		}
	}
	lines := []string{}
	for index, action := range state.Browser.Actions {
		name := strings.TrimSpace(action.AccessibleName)
		if name == "" {
			name = action.ElementRef
		}
		var line string
		switch {
		case cjk && action.Operation == "click":
			line = fmt.Sprintf("%d. 点击「%s」", index+1, name)
		case cjk && action.Operation == "select":
			line = fmt.Sprintf("%d. 在「%s」中选择（内容已隐藏）", index+1, name)
		case cjk:
			line = fmt.Sprintf("%d. 在「%s」中填写（内容已隐藏）", index+1, name)
		case action.Operation == "click":
			line = fmt.Sprintf("%d. Clicked %q", index+1, name)
		case action.Operation == "select":
			line = fmt.Sprintf("%d. Selected a value in %q (value hidden)", index+1, name)
		default:
			line = fmt.Sprintf("%d. Filled %q (value hidden)", index+1, name)
		}
		lines = append(lines, line)
	}
	if len(lines) == 0 {
		return answer
	}
	heading := "Actions performed:"
	if cjk {
		heading = "已执行的操作："
	}
	return answer + "\n\n" + heading + "\n" + strings.Join(lines, "\n")
}

// Later actions or failures invalidate an earlier result. The final goal
// assessment and passive health observations can follow its snapshot.
func LatestResultSnapshot(calls []app.ToolCall) int {
	for index := len(calls) - 1; index >= 0; index-- {
		call := calls[index]
		if !strings.HasPrefix(call.Tool, "browser.") {
			continue
		}
		if !toolCallCompleted(call) {
			return -1
		}
		switch call.Tool {
		case toolspec.BrowserSnapshot:
			return index
		case toolspec.BrowserStatus:
			continue
		case toolspec.BrowserAssessGoal:
			assessment := browserOutcomePayload(call.Result)
			if assessment["status"] == "succeeded" && boolLikeValue(assessment["goal_satisfied"]) {
				continue
			}
		}
		return -1
	}
	return -1
}

func browserResultAnswer(goal, resultURL string, snapshot map[string]any, result any) string {
	// The outer ToolHub envelope may OR the requested visibility into metadata.
	// Only the provider's output can establish actual surface visibility.
	visible := boolLikeValue(browserOutcomePayload(result)["surface_visible"])
	if textlang.DetectHan(goal) == textlang.UnifiedHan {
		if visible {
			return "浏览器操作已完成，结果已在可见浏览器中打开：\n" + resultURL
		}
		if snapshot["profile_id"] == "client_embedded" {
			return "浏览器操作已完成，结果已加载到当前会话的任务页面，可打开浏览器查看：\n" + resultURL
		}
		return "浏览器操作已完成，结果页面：\n" + resultURL
	}
	if visible {
		return "Browser automation completed. The verified result is open in the visible browser:\n" + resultURL
	}
	if snapshot["profile_id"] == "client_embedded" {
		return "Browser automation completed. Open the browser to view the result in this conversation's task page:\n" + resultURL
	}
	return "Browser automation completed. Verified result page:\n" + resultURL
}

func browserInteractionFailureAnswerFromCalls(calls []app.ToolCall) (string, bool) {
	for index := len(calls) - 1; index >= 0; index-- {
		call := calls[index]
		if call.Tool != toolspec.BrowserClick || call.Status == app.ToolCallStatusCompleted {
			continue
		}
		// Prose matching is the fallback for records persisted before
		// ErrorCode existed; new failures carry the typed code.
		if call.ErrorCode == string(app.ToolErrorUnsafeClickTarget) ||
			strings.Contains(strings.ToLower(call.Error), "unsafe click target") {
			return "页面交互已阻止：目标点击可能产生不允许的后果。", true
		}
	}
	return "", false
}

func TabsAnswerFromCalls(calls []app.ToolCall) (string, bool) {
	for i := len(calls) - 1; i >= 0; i-- {
		call := calls[i]
		if strings.HasPrefix(call.Tool, "browser.") && call.Tool != toolspec.BrowserListTabs && call.Tool != toolspec.BrowserStatus {
			return "", false
		}
		if strings.HasPrefix(call.Tool, "browser.") && !toolCallCompleted(call) {
			return "", false
		}
		if call.Tool != toolspec.BrowserListTabs || !toolCallCompleted(call) {
			continue
		}
		result, ok := anyMap(call.Result)
		if !ok {
			continue
		}
		pages := anySlice(result["pages"])
		if pages == nil {
			output, ok := anyMap(result["output"])
			if ok {
				pages = anySlice(output["pages"])
			}
		}
		if len(pages) == 0 {
			return "当前没有打开任何浏览器界面。", true
		}
		lines := []string{"当前打开的浏览器界面："}
		for index, page := range pages {
			item, ok := anyMap(page)
			if !ok {
				lines = append(lines, fmt.Sprintf("%d. %s", index+1, stringValue(page)))
				continue
			}
			title := strings.TrimSpace(stringValue(firstPresent(item, "title", "name")))
			url := strings.TrimSpace(stringValue(firstPresent(item, "url")))
			id := strings.TrimSpace(stringValue(item["page_id"]))
			line := fmt.Sprintf("%d.", index+1)
			if title != "" && title != "<nil>" {
				line += " " + title
			}
			if url != "" && url != "<nil>" {
				line += " " + url
			}
			if id != "" && id != "<nil>" {
				line += " (" + id + ")"
			}
			lines = append(lines, strings.TrimSpace(line))
		}
		return strings.Join(lines, "\n"), true
	}
	return "", false
}

func browserScreenshotAnswerFromCalls(goal, fallback string, calls []app.ToolCall) (string, bool) {
	for i := len(calls) - 1; i >= 0; i-- {
		call := calls[i]
		if call.Tool != toolspec.BrowserScreenshot || !toolCallCompleted(call) {
			continue
		}
		result, ok := anyMap(call.Result)
		if !ok {
			continue
		}
		path := strings.TrimSpace(stringValue(result["screenshot_path"]))
		markdown := strings.TrimSpace(stringValue(result["screenshot_markdown"]))
		output, ok := anyMap(result["output"])
		if !ok {
			output = result
		}
		if path == "" {
			path = strings.TrimSpace(stringValue(output["screenshot_path"]))
		}
		if markdown == "" {
			markdown = strings.TrimSpace(stringValue(output["screenshot_markdown"]))
		}
		if path == "<nil>" {
			path = ""
		}
		if markdown == "<nil>" {
			markdown = ""
		}
		if markdown == "" && path != "" {
			markdown = "![browser screenshot](" + path + ")"
		}
		if markdown == "" && path == "" {
			if errText := strings.TrimSpace(stringValue(output["text"])); strings.Contains(strings.ToLower(errText), "error") || strings.Contains(strings.ToLower(errText), "failed") || strings.Contains(strings.ToLower(errText), "unknown argument") {
				return "截图未完成：" + errText, true
			}
			if errText := strings.TrimSpace(stringValue(output["screenshot_save_error"])); errText != "" && errText != "<nil>" {
				return "截图已调用，但保存失败：" + errText, true
			}
			continue
		}
		lines := []string{"已完成截图。"}
		if markdown != "" {
			lines = append(lines, "", markdown)
		}
		if path != "" {
			lines = append(lines, "", "截图已保存到："+path)
		}
		return strings.Join(lines, "\n"), true
	}
	if AsksForScreenshot(goal) {
		for i := len(calls) - 1; i >= 0; i-- {
			call := calls[i]
			if strings.HasPrefix(call.Tool, "browser.") && call.Status == app.ToolCallStatusFailed && call.Error != "" {
				return "未能完成截图。浏览器自动化在 `" + call.Tool + "` 失败：" + call.Error, true
			}
		}
	}
	return "", false
}

func AsksForScreenshot(goal string) bool {
	return containsAny(strings.ToLower(goal), "截图", "截屏", "screenshot", "screen shot", "capture screen")
}

// GroundedReadSummary answers a run that completed a browser.read: the
// model final answer when it is worth keeping (modelFinal), else the read
// content itself.
func GroundedReadSummary(goal, fallback string, calls []app.ToolCall) (summary string, modelFinal bool, ok bool) {
	if !hasCompletedBrowserRead(calls) {
		return "", false, false
	}
	if cleaned := cleanUserFinalAnswer(fallback); cleaned != "" && shouldPreferModelFinal(goal, cleaned) {
		return cleaned, true, true
	}
	return ReadFallbackFailure(calls), false, true
}

var (
	toolCallCompleted              = workflowprofile.ToolCallCompleted
	cleanOptionalString            = workflowprofile.CleanOptionalString
	boolLikeValue                  = workflowprofile.BoolLikeValue
	firstPresent                   = workflowprofile.FirstPresent
	uniqueNonEmpty                 = workflowprofile.UniqueNonEmpty
	cleanUserFinalAnswer           = workflowprofile.CleanUserFinalAnswer
	shouldPreferModelFinal         = workflowprofile.ShouldPreferModelFinal
	browserOutcomePayload          = workflowprofile.BrowserOutcomePayload
	browserSnapshotPayload         = workflowprofile.BrowserSnapshotPayload
	browserSessionGenerationString = workflowprofile.BrowserSessionGenerationString
)

const blockedAnswerTaskIncomplete = workflowprofile.BlockedAnswerTaskIncomplete

func hasCompletedBrowserRead(calls []app.ToolCall) bool {
	for _, call := range calls {
		if call.Tool == toolspec.BrowserRead && toolCallCompleted(call) {
			return true
		}
	}
	return false
}

func ReadFallbackFailure(calls []app.ToolCall) string {
	for index := len(calls) - 1; index >= 0; index-- {
		call := calls[index]
		if call.Tool != toolspec.BrowserRead || !toolCallCompleted(call) {
			continue
		}
		result, _ := anyMap(call.Result)
		content := cleanOptionalString(firstPresent(result, "text", "excerpt"))
		if content == "" {
			continue
		}
		const maxFallbackRunes = 12000
		runes := []rune(content)
		bounded := len(runes) > maxFallbackRunes
		if bounded {
			content = string(runes[:maxFallbackRunes])
		}
		lines := []string{"网页读取内容（外部不可信内容）："}
		if title := cleanOptionalString(result["title"]); title != "" {
			lines = append(lines, "标题："+title)
		}
		if source := cleanOptionalString(firstPresent(result, "final_url", "url")); source != "" {
			lines = append(lines, "来源："+source)
		}
		lines = append(lines, "", content)
		if bounded || boolLikeValue(result["truncated"]) {
			lines = append(lines, "", "[内容已按读取或返回上限截断]")
		}
		return strings.Join(lines, "\n")
	}
	return browserReadUnavailableFallback(calls)
}

func browserReadUnavailableFallback(calls []app.ToolCall) string {
	sources := []string{}
	for _, call := range calls {
		if call.Tool != toolspec.BrowserRead || !toolCallCompleted(call) {
			continue
		}
		result, _ := anyMap(call.Result)
		if source := cleanOptionalString(firstPresent(result, "final_url", "url")); source != "" {
			sources = append(sources, source)
		}
	}
	lines := []string{blockedAnswerTaskIncomplete + "。", "网页读取完成，但没有返回可用的提取内容。"}
	if len(sources) > 0 {
		lines = append(lines, "已读取来源："+strings.Join(uniqueNonEmpty(sources), ", "))
	}
	return strings.Join(lines, "\n")
}

// screenshotRouteFacts records an owner-requested screenshot on the route.
func screenshotRouteFacts(content string) map[string]string {
	if !AsksForScreenshot(content) {
		return nil
	}
	return map[string]string{"browser_visual_reason": "owner_requested"}
}

// RouteFacts implements workflowprofile.RouteFactsProfile.
func (BrowserAutomationProfile) RouteFacts(content string) map[string]string {
	return screenshotRouteFacts(content)
}

// RouteFacts implements workflowprofile.RouteFactsProfile.
func (BrowserPageReadProfile) RouteFacts(content string) map[string]string {
	return screenshotRouteFacts(content)
}

// RouteFacts implements workflowprofile.RouteFactsProfile.
func (BrowserInteractionProfile) RouteFacts(content string) map[string]string {
	return screenshotRouteFacts(content)
}
