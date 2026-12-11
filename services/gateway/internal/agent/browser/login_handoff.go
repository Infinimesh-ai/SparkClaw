package browser

import (
	"encoding/json"
	"net/url"
	"strings"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/browserauth"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolspec"
)

// The managed browser Workflows pause for a browser login handoff
// (workflowprofile.LoginHandoffProfile).

func (BrowserAutomationProfile) LoginHandoffWorkflow()  {}
func (BrowserPageReadProfile) LoginHandoffWorkflow()    {}
func (BrowserInteractionProfile) LoginHandoffWorkflow() {}

// The owner's reply to a waiting browser login handoff.
const (
	BrowserLoginReplyCompleted = "completed"
	BrowserLoginReplyWrongPage = "wrong_page"
	BrowserLoginReplyCancel    = "cancel"
	BrowserLoginReplyAmbiguous = "ambiguous"
)

// loginToolResultMessage is the part of a tool call's observation summary
// (the core's tool result message) that a sign-in assessment reads.
type loginToolResultMessage struct {
	Summary    string         `json:"summary"`
	Structured map[string]any `json:"structured,omitempty"`
	Evidence   []struct {
		Text string `json:"text"`
	} `json:"evidence,omitempty"`
}

func BrowserToolMayCreateLoginBlock(tool string) bool {
	return tool == toolspec.BrowserRead || strings.HasPrefix(tool, "browser.")
}

func BrowserLoginToolFields(call app.ToolCall) map[string]any {
	fields := map[string]any{}
	mergeBrowserLoginFields(fields, call.Arguments, false)
	if output, ok := anyMap(call.Result); ok {
		mergeBrowserLoginFields(fields, output, true)
		if nested, ok := anyMap(output["output"]); ok {
			mergeBrowserLoginFields(fields, nested, true)
			if snapshot, ok := anyMap(nested["snapshot"]); ok {
				mergeBrowserLoginFields(fields, snapshot, true)
			}
		}
		if nestedArgs, ok := anyMap(output["arguments"]); ok {
			mergeBrowserLoginFields(fields, nestedArgs, false)
		}
	}
	if message := toolResultMessageFromSummary(call.ObservationSummary); message != nil {
		mergeBrowserLoginFields(fields, message.Structured, false)
	}
	normalizeBrowserLoginFieldsFromObservation(call, fields)
	return fields
}

func normalizeBrowserLoginFieldsFromObservation(call app.ToolCall, fields map[string]any) {
	if !browserToolCanInferLoginBlock(call.Tool) {
		return
	}
	assessment := AssessBrowserAuthentication(call, fields)
	addBrowserAuthAssessmentFields(fields, assessment)
	if assessment.State != browserauth.Challenged {
		return
	}
	fields["auth_challenge_detected"] = true
	fields["login_handoff_required"] = true
	fields["browser_auth_status"] = "handoff_waiting"
	if firstNonEmptyString(fields["auth_challenge_kind"]) == "" {
		fields["auth_challenge_kind"] = "login_or_verification"
	}
	if firstNonEmptyString(fields["login_surface"]) == "" {
		fields["login_surface"] = browserLoginSurfaceFromFields(fields)
	}
	targetURL := firstNonEmptyString(fields["login_handoff_url"], fields["final_url"], fields["url"], fields["current_url"], call.Arguments["url"])
	if targetURL == "" {
		return
	}
	if firstNonEmptyString(fields["url"]) == "" {
		fields["url"] = targetURL
	}
	if firstNonEmptyString(fields["final_url"]) == "" {
		fields["final_url"] = targetURL
	}
	if firstNonEmptyString(fields["login_handoff_url"]) == "" {
		fields["login_handoff_url"] = targetURL
	}
	if firstNonEmptyString(fields["auth_site_origin"]) == "" {
		fields["auth_site_origin"] = BrowserLoginURLOrigin(targetURL)
	}
}

func browserToolCanInferLoginBlock(tool string) bool {
	switch tool {
	case toolspec.BrowserRead, toolspec.BrowserOpen, toolspec.BrowserNavigate, toolspec.BrowserSnapshot, toolspec.BrowserWait, toolspec.BrowserClick, toolspec.BrowserType, toolspec.BrowserSelect, "browser.press":
		return true
	default:
		return false
	}
}

func browserLoginObservationText(call app.ToolCall, fields map[string]any) string {
	parts := []string{}
	appendText := func(value any) {
		text := strings.TrimSpace(stringValue(value))
		if text == "" || text == "<nil>" {
			return
		}
		parts = append(parts, text)
	}
	for _, key := range []string{"title", "text", "excerpt", "summary", "browser_snapshot_text", "snapshot_text", "current_title", "current_url"} {
		if value, ok := fields[key]; ok {
			appendText(value)
		}
	}
	if result, ok := anyMap(call.Result); ok {
		appendBrowserLoginObservationText(&parts, result, 0)
	}
	if message := toolResultMessageFromSummary(call.ObservationSummary); message != nil {
		appendText(message.Summary)
		for _, evidence := range message.Evidence {
			appendText(evidence.Text)
		}
	}
	return strings.Join(parts, "\n")
}

func appendBrowserLoginObservationText(parts *[]string, values map[string]any, depth int) {
	if depth > 3 || values == nil {
		return
	}
	for _, key := range []string{"title", "text", "excerpt", "summary", "message", "description", "current_title"} {
		text := strings.TrimSpace(stringValue(values[key]))
		if text != "" && text != "<nil>" {
			*parts = append(*parts, text)
		}
	}
	if content := ContentText(values); content != "" {
		*parts = append(*parts, content)
	}
	for _, key := range []string{"output", "result", "value", "data", "snapshot", "hidden_page_state"} {
		if nested, ok := anyMap(values[key]); ok {
			appendBrowserLoginObservationText(parts, nested, depth+1)
		}
	}
	if content, ok := values["content"].([]any); ok {
		for _, item := range content {
			if nested, ok := anyMap(item); ok {
				appendBrowserLoginObservationText(parts, nested, depth+1)
			}
		}
	}
}

func browserLoginSurfaceFromFields(fields map[string]any) string {
	mode := strings.ToLower(strings.TrimSpace(firstNonEmptyString(fields["browser_mode"])))
	presentation := strings.ToLower(strings.TrimSpace(firstNonEmptyString(fields["presentation"])))
	if mode == "collaborative" || presentation == "visible" || workflowprofile.BoolValue(fields["surface_visible"]) {
		return "collaborative_visible"
	}
	return "visible_handoff"
}

func BrowserLoginURLOrigin(raw string) string {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return ""
	}
	return strings.ToLower(parsed.Scheme + "://" + parsed.Host)
}

func mergeBrowserLoginFields(dst, src map[string]any, overwrite bool) {
	if src == nil {
		return
	}
	for key, value := range src {
		if _, ok := dst[key]; ok && !overwrite {
			continue
		}
		if strings.TrimSpace(stringValue(value)) == "" || stringValue(value) == "<nil>" {
			continue
		}
		dst[key] = value
	}
}

func BrowserOutputNeedsLoginBlock(output map[string]any) bool {
	status := strings.ToLower(strings.TrimSpace(stringValue(output["browser_auth_status"])))
	if status == "handoff_waiting" || status == "handoff_required" {
		return true
	}
	return workflowprofile.BoolValue(output["login_handoff_opened"]) ||
		(workflowprofile.BoolValue(output["auth_challenge_detected"]) && workflowprofile.BoolValue(output["login_handoff_required"]))
}

func BrowserHandoffVisibleEvidence(state *app.WorkflowState, block app.BrowserLoginBlock, call app.ToolCall, outcome app.ToolOutcome) (*app.BrowserResultEvidence, string) {
	if !toolCallCompleted(call) {
		return nil, "browser_login_visible_snapshot_failed"
	}
	page, snapshot, ok := BrowserSnapshotRefs(outcome.Refs)
	if !ok {
		return nil, "browser_login_visible_snapshot_missing"
	}
	target := block.Target
	if state != nil && state.Browser != nil {
		target = state.Browser.Target
		if _, reason := BrowserRevision2ValidatedSnapshot(state, outcome, app.BrowserPresentationVisible); reason != "" {
			return nil, "browser_login_visible_" + strings.TrimPrefix(reason, "browser_")
		}
	}
	generation := BrowserRefGeneration(snapshot)
	if generation == 0 {
		return nil, "browser_login_visible_generation_missing"
	}
	if snapshot.Attributes["presentation"] != "" && snapshot.Attributes["presentation"] != string(app.BrowserPresentationVisible) {
		return nil, "browser_login_visible_presentation_mismatch"
	}
	liveURL := page.Attributes["url"]
	safeURL := BrowserSafeHandoffURL(target, liveURL)
	target.CanonicalURL = safeURL
	target.RedactedURL = safeURL
	return &app.BrowserResultEvidence{
		ID:            "browser_handoff_visible_" + call.ID,
		SchemaVersion: app.BrowserHandoffSchemaVersion,
		Target:        target,
		VisibleSession: app.BrowserSessionRef{
			OwnerID: page.Attributes["owner_id"], ProfileID: page.Attributes["profile_id"],
			Presentation: app.BrowserPresentationVisible, Generation: generation,
			ProviderSessionRef: snapshot.Attributes["provider_session_ref"],
		},
		VisiblePageID: page.Ref, VisibleSnapshotID: snapshot.Ref,
		VisibleSnapshotDigest: snapshot.Attributes["digest"],
		SourceToolCallIDs:     []string{call.ID},
		VerifiedAt:            time.Now().UTC(),
	}, ""
}

func BrowserHandoffProfileRevisionSupported(id app.WorkflowID, revision int) bool {
	switch id {
	case app.WorkflowBrowserAutomation:
		return revision == app.BrowserWorkflowRevision3
	case app.WorkflowBrowserInteraction:
		return revision == BrowserInteractionRevision4
	case app.WorkflowBrowserPageRead:
		return revision == BrowserPageReadRevision1
	default:
		return false
	}
}

func BrowserHandoffResetStage(id app.WorkflowID) string {
	if id == app.WorkflowBrowserPageRead {
		return BrowserPageReadStageHealth
	}
	return BrowserStageScanTabs
}

func BrowserLoginReplyIntent(reply, replyURL string) string {
	lower := strings.ToLower(strings.TrimSpace(reply))
	if containsAny(lower, "cancel", "stop", "abort", "取消", "停止", "不继续", "不用了", "终止") {
		return BrowserLoginReplyCancel
	}
	if replyURL != "" || containsAny(lower, "wrong page", "not this page", "incorrect page", "页面错", "页面不对", "不是这个页面", "不是这个", "打开错", "找错", "链接错") {
		return BrowserLoginReplyWrongPage
	}
	if containsAny(lower, "logged in", "login completed", "login successful", "signed in", "done", "finished", "登录完成", "登录成功", "已经登录成功", "已登录", "登陆完成", "登陆成功", "已经登陆成功", "已登陆", "登好了", "登录好了", "登陆好了", "好了", "完成了") {
		return BrowserLoginReplyCompleted
	}
	return BrowserLoginReplyAmbiguous
}

func VisibleBrowserResumeArgs(block app.BrowserLoginBlock, reason string) map[string]any {
	args := map[string]any{
		"browser_mode":    "collaborative",
		"presentation":    "visible",
		"surface_visible": true,
		"reason":          reason,
	}
	if block.OwnerID != "" {
		args["owner_id"] = block.OwnerID
	}
	if block.BrowserProfileID != "" {
		args["browser_profile_id"] = block.BrowserProfileID
	}
	return args
}

func UpdateBrowserLoginBlockFromResumeCall(block app.BrowserLoginBlock, call app.ToolCall) app.BrowserLoginBlock {
	block.LastToolCallID = call.ID
	if call.Error != "" {
		block.LastError = call.Error
		return block
	}
	output, ok := anyMap(call.Result)
	if !ok {
		return block
	}
	if value := firstNonEmptyString(output["login_handoff_url"], output["final_url"], output["url"]); value != "" {
		block.LoginHandoffURL = value
	}
	if value := firstNonEmptyString(output["browser_auth_status"]); value != "" {
		block.BrowserAuthStatus = value
	}
	block.LastError = firstNonEmptyString(output["login_handoff_error"], output["browser_session_error"])
	return block
}

func BrowserListTabsReturnedNoPages(call app.ToolCall) bool {
	if call.Status != app.ToolCallStatusCompleted {
		return false
	}
	output, ok := anyMap(call.Result)
	if !ok {
		return false
	}
	pages, ok := output["pages"]
	if !ok {
		return false
	}
	return len(anySlice(pages)) == 0
}

func BrowserLoginStillWaitingMessage(block app.BrowserLoginBlock) string {
	target := firstNonEmptyString(block.LoginHandoffURL, block.ResumeArgs["url"], block.SiteOrigin)
	lines := []string{"我还没有验证到登录后的页面，原任务仍然暂停在浏览器登录步骤。"}
	if target != "" {
		lines = append(lines, "当前等待的页面："+target)
	}
	if block.LastError != "" {
		lines = append(lines, "原因："+block.LastError)
	}
	lines = append(lines, "请在可见浏览器里确认已经登录完成；如果页面不对，直接把正确链接发给我。")
	return strings.Join(lines, "\n")
}

func BrowserLoginExplicitConfirmationMessage(block app.BrowserLoginBlock) string {
	target := firstNonEmptyString(block.LoginHandoffURL, block.ResumeArgs["url"], block.SiteOrigin)
	lines := []string{
		"原浏览器任务仍在等待登录确认，本次回复没有触发任何浏览器检查或后续操作。",
	}
	if target != "" {
		lines = append(lines, "等待确认的页面："+target)
	}
	lines = append(lines, "完成登录并确认当前页面符合原任务后，请明确回复“登录完成”；要终止原任务，请回复“取消”。")
	return strings.Join(lines, "\n")
}

func BrowserLoginTargetMismatchMessage(expectedTarget, currentURL string) string {
	lines := []string{"我已检查登录后的浏览器页面，但当前页面不符合原任务要求，因此没有切回隐藏模式，也没有继续执行后续操作。"}
	if expectedTarget != "" {
		lines = append(lines, "原任务目标："+expectedTarget)
	}
	if currentURL != "" {
		lines = append(lines, "当前页面："+currentURL)
	} else {
		lines = append(lines, "当前没有唯一可确认的登录后任务页面。")
	}
	lines = append(lines, "请在可见浏览器中切换到原任务需要的页面，然后回复“登录完成”；如果原目标本身不对，请直接发送正确链接。")
	return strings.Join(lines, "\n")
}

func BrowserLoginReopenedMessage(block app.BrowserLoginBlock, target string) string {
	if target == "" {
		return strings.Join([]string{
			"原任务仍然暂停在浏览器登录步骤，但我没有可用的登录交接页面可以重新打开。",
			"请把正确的登录页面链接发给我，或在可见浏览器中打开正确页面后回复“登录完成”。",
		}, "\n")
	}
	return strings.Join([]string{
		"原任务仍然暂停在浏览器登录步骤，我已经重新打开登录交接页面：",
		target,
		"请在可见浏览器里完成登录。完成后回复“登录完成”；如果这仍然不是正确页面，请发正确链接。",
	}, "\n")
}

type BrowserTabTarget struct {
	URL    string
	PageID string
}

func BrowserSelectedTabTarget(call app.ToolCall, preferredPageIDs ...string) (BrowserTabTarget, bool) {
	if (call.Tool != toolspec.BrowserListTabs && call.Tool != toolspec.BrowserOpen) || !toolCallCompleted(call) {
		return BrowserTabTarget{}, false
	}
	result, ok := anyMap(call.Result)
	if !ok {
		return BrowserTabTarget{}, false
	}
	pages := anySlice(result["pages"])
	if len(pages) == 0 {
		if output, ok := anyMap(result["output"]); ok {
			pages = anySlice(output["pages"])
		}
	}
	candidates := []BrowserTabTarget{}
	selectedTarget := BrowserTabTarget{}
	preferred := map[string]bool{}
	for _, pageID := range preferredPageIDs {
		if pageID = strings.TrimSpace(pageID); pageID != "" {
			preferred[pageID] = true
		}
	}
	for _, raw := range pages {
		item, ok := anyMap(raw)
		if !ok {
			continue
		}
		url := strings.TrimSpace(stringValue(item["url"]))
		if !BrowserLoginResumeURLUsable(url) {
			continue
		}
		pageID := strings.TrimSpace(stringValue(item["page_id"]))
		if pageID == "" || pageID == "<nil>" {
			continue
		}
		target := BrowserTabTarget{URL: url, PageID: pageID}
		if preferred[pageID] {
			return target, true
		}
		selected := workflowprofile.BoolValue(item["selected"])
		if selected {
			selectedTarget = target
		}
		candidates = append(candidates, target)
	}
	if selectedTarget.URL != "" {
		return selectedTarget, true
	}
	if len(candidates) == 1 {
		return candidates[0], true
	}
	return BrowserTabTarget{}, false
}

func toolResultMessageFromSummary(summary string) *loginToolResultMessage {
	summary = strings.TrimSpace(summary)
	if summary == "" || !strings.HasPrefix(summary, "{") {
		return nil
	}
	var message loginToolResultMessage
	if err := json.Unmarshal([]byte(summary), &message); err != nil {
		return nil
	}
	return &message
}

func AssessBrowserAuthentication(call app.ToolCall, fields map[string]any) browserauth.Assessment {
	status := strings.ToLower(strings.TrimSpace(stringValue(fields["browser_auth_status"])))
	pageState := strings.ToLower(strings.TrimSpace(stringValue(fields["browser_page_auth_state"])))
	pageConfidence := strings.TrimSpace(stringValue(fields["browser_page_auth_confidence"]))
	pageSignals := workflowprofile.StringSliceValue(fields["browser_page_auth_signals"])
	if pageState == string(browserauth.Challenged) {
		return browserauth.Assessment{
			State:      browserauth.Challenged,
			Confidence: firstNonEmptyString(pageConfidence, "provider"),
			Signals:    append([]string(nil), pageSignals...),
		}
	}
	if pageState == string(browserauth.Authenticated) {
		return browserauth.Assessment{
			State:      browserauth.Authenticated,
			Confidence: firstNonEmptyString(pageConfidence, "provider"),
			Signals:    append([]string(nil), pageSignals...),
		}
	}
	if status == "handoff_waiting" || status == "handoff_required" || workflowprofile.BoolValue(fields["auth_challenge_detected"]) || workflowprofile.BoolValue(fields["login_handoff_required"]) {
		return browserauth.Assessment{
			State:      browserauth.Challenged,
			Confidence: "provider",
			Signals:    []string{"structured_auth_challenge"},
		}
	}
	if status == "profile_verified" || status == "authenticated" || status == "verified" || status == "signed_in" {
		return browserauth.Assessment{
			State:      browserauth.Authenticated,
			Confidence: "provider",
			Signals:    []string{"structured_" + status},
		}
	}
	if pageState == string(browserauth.Unknown) || status == "profile_inconclusive" {
		return browserauth.Assessment{
			State:      browserauth.Unknown,
			Confidence: firstNonEmptyString(pageConfidence, "insufficient"),
			Signals:    append([]string(nil), pageSignals...),
		}
	}
	if browserauth.TitleChallenge(firstNonEmptyString(fields["title"], fields["current_title"])) {
		return browserauth.Assessment{
			State:      browserauth.Challenged,
			Confidence: "structured_title",
			Signals:    []string{"structured_auth_title"},
		}
	}

	text := browserLoginObservationText(call, fields)
	challenge := browserauth.ObservationChallenge(text)
	authenticated := browserauth.ObservationSignedIn(text)
	if challenge && authenticated {
		return browserauth.Assessment{
			State:      browserauth.Unknown,
			Confidence: "conflicting",
			Signals:    []string{"visible_auth_challenge", "visible_authenticated_control"},
		}
	}
	if challenge {
		if call.Tool == toolspec.BrowserOpen || call.Tool == toolspec.BrowserNavigate {
			return browserauth.Assessment{
				State:      browserauth.Unknown,
				Confidence: "untrusted_page_text",
				Signals:    []string{"untrusted_auth_text"},
			}
		}
		return browserauth.Assessment{
			State:      browserauth.Challenged,
			Confidence: "visible_ui",
			Signals:    []string{"visible_auth_challenge"},
		}
	}
	if authenticated {
		return browserauth.Assessment{
			State:      browserauth.Authenticated,
			Confidence: "visible_ui",
			Signals:    []string{"visible_authenticated_control"},
		}
	}
	if value, ok := fields["auth_challenge_detected"]; ok && !workflowprofile.BoolValue(value) && (workflowprofile.BoolValue(fields["rendered"]) || status != "") {
		return browserauth.Assessment{
			State:      browserauth.Authenticated,
			Confidence: "provider_negative",
			Signals:    []string{"structured_no_auth_challenge"},
		}
	}
	return browserauth.Assessment{State: browserauth.Unknown, Confidence: "insufficient"}
}

func addBrowserAuthAssessmentFields(fields map[string]any, assessment browserauth.Assessment) {
	fields["auth_evidence_state"] = string(assessment.State)
	fields["auth_evidence_confidence"] = assessment.Confidence
	if len(assessment.Signals) > 0 {
		fields["auth_evidence_signals"] = append([]string(nil), assessment.Signals...)
	}
}

// ContentText is the text of a browser tool result: its text, or the text
// of its content items.
func ContentText(result map[string]any) string {
	if text := strings.TrimSpace(stringValue(result["text"])); text != "" && text != "<nil>" {
		return text
	}
	content, ok := result["content"].([]any)
	if !ok {
		return ""
	}
	parts := []string{}
	for _, item := range content {
		obj, ok := anyMap(item)
		if !ok {
			continue
		}
		if text := strings.TrimSpace(stringValue(obj["text"])); text != "" && text != "<nil>" {
			parts = append(parts, text)
		}
	}
	return strings.Join(parts, "\n")
}
