package browser

import (
	"strings"
	"unicode"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolspec"
)

// WebSubmit is the control a page action submits with. Control is empty when
// the page gives it no name.
type WebSubmit struct {
	Control string
	URL     string
}

// SubmitsToWebsite reports a page action that would submit something to a
// website, judged on the snapshot the action is bound to. It errs towards
// submitting: an action whose control cannot be read, a button without a
// name, and any button that is not known to be harmless once the run filled
// a field all count. An action the tool itself hands to the owner does not:
// it never reaches the page.
func SubmitsToWebsite(run app.AgentRun, calls []app.ToolCall, tool string, args map[string]any) (WebSubmit, bool) {
	snapshot, found := findBrowserSnapshotRecord(calls, run.ID, strings.TrimSpace(browserAutomationStringValue(args["snapshot_id"])))
	ref := strings.TrimSpace(browserAutomationStringValue(args["uid"]))
	switch tool {
	case toolspec.BrowserType:
		if args["submit"] != true {
			return WebSubmit{}, false
		}
		label, container := snapshot.Labels[ref], snapshot.Containers[ref]
		submit := WebSubmit{Control: label, URL: snapshot.URL}
		if !found || !snapshot.Refs[ref] {
			return submit, true
		}
		role := strings.ToLower(snapshot.Roles[ref])
		if forbiddenBrowserDraftControl(role, label, container) {
			return submit, false
		}
		return submit, role != "searchbox" && !searchBrowserLabel(label)
	case toolspec.BrowserClickPoint:
		located, ok := latestBrowserVisualLocated(calls, run.ID, snapshot.SnapshotID)
		if !found || !ok {
			return WebSubmit{URL: snapshot.URL}, true
		}
		label := strings.TrimSpace(browserAutomationStringValue(located["label"]))
		target := strings.TrimSpace(browserAutomationStringValue(located["target"]))
		submit := WebSubmit{Control: firstNonEmptyString(label, target), URL: snapshot.URL}
		if browserVisualGuardReason(label) != "" || browserVisualGuardReason(target) != "" {
			return submit, false
		}
		if submittingBrowserLabel(label) || submittingBrowserLabel(target) {
			return submit, true
		}
		return submit, label == "" || browserRunFilledField(calls, run.ID) && !harmlessBrowserLabel(label)
	case toolspec.BrowserClick:
		label := snapshot.Labels[ref]
		submit := WebSubmit{Control: label, URL: snapshot.URL}
		if !found || !snapshot.Refs[ref] {
			return submit, true
		}
		if unsafeBrowserInteractionLabel(label) {
			return submit, !browserLoopRun(run)
		}
		switch strings.ToLower(snapshot.Roles[ref]) {
		case "textbox", "searchbox", "combobox", "listbox":
			// The click only gives the field the focus.
			return submit, false
		case "button":
			if label == "" || browserRunFilledField(calls, run.ID) && !harmlessBrowserLabel(label) {
				return submit, true
			}
		}
		return submit, submittingBrowserLabel(label)
	}
	return WebSubmit{}, false
}

// browserRunFilledField reports a field, other than a search box, that the
// run typed into or chose from.
func browserRunFilledField(calls []app.ToolCall, runID string) bool {
	for _, call := range calls {
		if call.RunID != runID || !browserInteractionToolCallCompleted(call) || call.Tool != toolspec.BrowserType && call.Tool != toolspec.BrowserSelect {
			continue
		}
		output, _ := browserInteractionMap(call.Result)
		if output["status"] == BrowserNeedsOwnerStatus {
			continue
		}
		role := strings.ToLower(browserAutomationStringValue(output["role"]))
		if role == "searchbox" || searchBrowserLabel(browserAutomationStringValue(output["accessible_name"])) {
			continue
		}
		return true
	}
	return false
}

func searchBrowserLabel(label string) bool {
	return browserLabelHas(label, []string{"搜索", "搜一搜", "查询", "查找"}, []string{"search", "find", "query"})
}

func submittingBrowserLabel(label string) bool {
	return browserLabelHas(label, []string{
		"提交", "确认", "确定", "同意", "接受", "保存", "报名", "预约", "预订", "预定", "订阅", "注册", "申请", "登记", "签署", "签到",
		"投票", "评论", "回复", "转发", "分享", "点赞", "关注", "加入购物车", "结算", "领取", "上传", "绑定", "转账", "充值", "续费", "开通", "退款", "退订", "取消订单",
	}, []string{
		"submit", "confirm", "ok", "agree", "accept", "save", "apply", "register", "sign up", "book", "reserve", "subscribe", "unsubscribe",
		"post", "comment", "reply", "share", "like", "follow", "vote", "order", "add to cart", "claim", "upload", "transfer", "donate", "cancel order",
	})
}

func harmlessBrowserLabel(label string) bool {
	return searchBrowserLabel(label) || browserLabelHas(label, []string{
		"下一步", "上一步", "下一页", "上一页", "返回", "关闭", "取消", "展开", "收起", "更多", "筛选", "排序", "清空", "重置", "菜单",
	}, []string{"next", "previous", "back", "close", "cancel", "expand", "collapse", "more", "filter", "sort", "clear", "reset", "menu"})
}

func browserLabelHas(label string, chinese, english []string) bool {
	lower := strings.ToLower(strings.TrimSpace(label))
	for _, term := range chinese {
		if strings.Contains(lower, term) {
			return true
		}
	}
	normalized := " " + strings.Join(strings.FieldsFunc(lower, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsNumber(r)
	}), " ") + " "
	for _, term := range english {
		if strings.Contains(normalized, " "+term+" ") {
			return true
		}
	}
	return false
}
