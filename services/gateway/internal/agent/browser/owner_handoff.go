package browser

import (
	"strings"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolspec"
)

// A browser step that needs the owner pauses the run in the same handoff a
// sign-in uses: the page is shown to the owner, the approval box asks them
// to do the step themselves, and its decision resumes the run on a fresh
// snapshot or cancels it. The block's reason says what the step is.

// browserOwnerRequestHandoff is the handoff of a call that asked for the
// owner: browser.request_user, or an action a Runtime guard kept from the
// page.
func browserOwnerRequestHandoff(call app.ToolCall, payload map[string]any) (app.AuditEvent, app.BrowserLoginBlock, bool, error) {
	reason := strings.TrimSpace(stringValue(payload["reason"]))
	if reason == "" {
		reason = app.BrowserHandoffReasonOwnerDecision
	}
	target := firstNonEmptyString(payload["url"])
	detail := firstNonEmptyString(payload["control"], payload["message"])
	event := app.AuditEvent{
		Type:    "browser_handoff.owner_requested",
		Summary: reason,
		Fields: map[string]any{
			"tool_call_id": call.ID, "tool": call.Tool, "reason": reason,
			"guarded": call.Tool != toolspec.BrowserRequestUser,
		},
	}
	if target == "" {
		return event, app.BrowserLoginBlock{}, true, nil
	}
	args := map[string]any{"url": target}
	if pageID := firstNonEmptyString(payload["page_id"]); pageID != "" {
		args["page_id"] = pageID
	}
	return event, app.BrowserLoginBlock{
		ResumeTool:        toolspec.BrowserSnapshot,
		ResumeArgs:        args,
		LoginHandoffURL:   target,
		OwnerID:           firstNonEmptyString(payload["owner_id"]),
		BrowserProfileID:  firstNonEmptyString(payload["browser_profile_id"]),
		SiteOrigin:        browserLoginURLOrigin(target),
		SessionGeneration: uint64(intLikeValue(payload["session_generation"])),
		Reason:            reason,
		Detail:            detail,
	}, true, nil
}

// BrowserHandoffApprovalSummary is the approval box title of a handoff.
func BrowserHandoffApprovalSummary(block app.BrowserLoginBlock) string {
	site := firstNonEmptyString(block.SiteOrigin, block.LoginHandoffURL)
	detail := strings.TrimSpace(block.Detail)
	switch block.HandoffReason() {
	case app.BrowserHandoffReasonLogin:
		return "请在浏览器中登录 " + site
	case app.BrowserHandoffReasonCaptcha:
		return "请在浏览器中完成验证"
	case app.BrowserHandoffReasonSensitiveField:
		if detail != "" {
			return "请在浏览器中自己填写“" + detail + "”"
		}
		return "请在浏览器中自己填写敏感信息"
	case app.BrowserHandoffReasonOwnerTakeover:
		return "你已接管浏览器页面"
	case app.BrowserHandoffReasonIrreversibleAction:
		if detail != "" {
			return "“" + detail + "”无法撤销，请在浏览器中自己操作"
		}
		return "下一步无法撤销，请在浏览器中自己操作"
	default:
		return "下一步需要你在浏览器中决定"
	}
}

// BrowserHandoffApprovalReason is the approval box body of a handoff.
func BrowserHandoffApprovalReason(block app.BrowserLoginBlock) string {
	lines := []string{}
	if target := firstNonEmptyString(block.LoginHandoffURL, block.ResumeArgs["url"]); target != "" {
		lines = append(lines, "页面："+target)
	}
	if block.HandoffReason() == app.BrowserHandoffReasonOwnerDecision && strings.TrimSpace(block.Detail) != "" {
		lines = append(lines, strings.TrimSpace(block.Detail))
	}
	if block.HandoffReason() == app.BrowserHandoffReasonOwnerTakeover {
		lines = append(lines, "页面由你操作，我已暂停。操作完后点浏览器里的“交还”或这里的“已完成”，我会重新读取页面再继续；不继续请点“取消”。")
		return strings.Join(lines, "\n")
	}
	lines = append(lines, "页面已在浏览器中打开。完成后点“已完成”，我会重新读取页面再继续；不继续请点“取消”。")
	return strings.Join(lines, "\n")
}

func browserHandoffApprovalMessage(kind string, block app.BrowserLoginBlock, target, current string) string {
	switch kind {
	case "canceled":
		return "已取消，原任务没有继续执行。浏览器页面保持打开。"
	case "rejected":
		lines := []string{"当前页面不是原任务的页面，我没有继续执行。"}
		if target != "" {
			lines = append(lines, "原任务页面："+target)
		}
		if current != "" {
			lines = append(lines, "当前页面："+current)
		}
		lines = append(lines, "请在浏览器中回到原任务页面，然后点“已完成”。")
		return strings.Join(lines, "\n")
	case "paused":
		message := "任务已暂停：" + BrowserHandoffApprovalSummary(block) + "。完成后点“已完成”，不继续请点“取消”。"
		if block.LastError == "browser_login_profile_continuity_lost" {
			message += "\n登录状态没有从可见浏览器连续传递到新的隐藏会话，因此我没有继续原任务。"
		}
		return message
	default:
		lines := []string{"任务仍在等待：" + BrowserHandoffApprovalSummary(block) + "。"}
		if block.HandoffReason() == app.BrowserHandoffReasonLogin && block.LastError != "" {
			lines = append(lines, "我还没有在页面上确认到登录状态。")
		}
		lines = append(lines, "完成后点“已完成”，不继续请点“取消”。")
		return strings.Join(lines, "\n")
	}
}
