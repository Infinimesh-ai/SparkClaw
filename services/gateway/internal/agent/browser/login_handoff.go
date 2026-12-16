package browser

import (
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/browserauth"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolspec"
)

// loginHandoff supplies what a browser sign-in looks like to the core's
// login handoff: the managed browser Profiles embed it.
type loginHandoff struct{}

func (loginHandoff) LoginChallenge(call app.ToolCall, planArgs map[string]any, earlier func() ([]app.ToolCall, error)) (app.AuditEvent, app.BrowserLoginBlock, bool, error) {
	if !browserToolMayCreateLoginBlock(call.Tool) {
		return app.AuditEvent{}, app.BrowserLoginBlock{}, false, nil
	}
	if payload := browserNeedsOwnerPayload(call); payload != nil {
		return browserOwnerRequestHandoff(call, payload)
	}
	output := browserLoginToolFields(call)
	assessment := app.AuditEvent{
		Type:    "browser_auth.assessed",
		Summary: firstNonEmptyString(output["auth_evidence_state"], "unknown"),
		Fields: map[string]any{
			"tool_call_id": call.ID,
			"tool":         call.Tool,
			"state":        output["auth_evidence_state"],
			"confidence":   output["auth_evidence_confidence"],
			"signals":      output["auth_evidence_signals"],
		},
	}
	if !browserOutputNeedsLoginBlock(output) {
		return assessment, app.BrowserLoginBlock{}, false, nil
	}
	resumeArgs := workflowprofile.ClonePlanArgs(planArgs)
	targetURL := firstNonEmptyString(resumeArgs["url"], output["url"], output["final_url"], output["login_handoff_url"])
	if targetURL == "" && earlier != nil {
		calls, err := earlier()
		if err != nil {
			return assessment, app.BrowserLoginBlock{}, true, err
		}
		targetURL = recentBrowserURL(calls, call.ID)
	}
	if targetURL == "" {
		return assessment, app.BrowserLoginBlock{}, true, nil
	}
	resumeArgs["url"] = targetURL
	for _, key := range []string{"url", "final_url", "login_handoff_url"} {
		if firstNonEmptyString(output[key]) == "" {
			output[key] = targetURL
		}
	}
	if firstNonEmptyString(output["auth_site_origin"]) == "" {
		output["auth_site_origin"] = browserLoginURLOrigin(targetURL)
	}
	return assessment, app.BrowserLoginBlock{
		ResumeTool:        toolspec.BrowserSnapshot,
		ResumeArgs:        resumeArgs,
		LoginHandoffURL:   firstNonEmptyString(output["login_handoff_url"], output["final_url"], output["url"], resumeArgs["url"]),
		OwnerID:           firstNonEmptyString(output["owner_id"], resumeArgs["owner_id"]),
		BrowserProfileID:  firstNonEmptyString(output["browser_profile_id"], resumeArgs["browser_profile_id"]),
		SiteOrigin:        firstNonEmptyString(output["auth_site_origin"]),
		SiteRealm:         firstNonEmptyString(output["auth_site_realm"], resumeArgs["site_realm"]),
		AccountHint:       firstNonEmptyString(output["account_hint"], resumeArgs["account_hint"]),
		BrowserAuthStatus: firstNonEmptyString(output["browser_auth_status"]),
		LastError:         firstNonEmptyString(output["login_handoff_error"], output["browser_session_error"]),
		SessionGeneration: uint64(intLikeValue(output["session_generation"])),
	}, true, nil
}

// recentBrowserURL is the page of the latest completed browser call before
// currentCallID.
func recentBrowserURL(calls []app.ToolCall, currentCallID string) string {
	for i := len(calls) - 1; i >= 0; i-- {
		call := calls[i]
		if call.ID == currentCallID || !toolCallCompleted(call) || !strings.HasPrefix(call.Tool, "browser.") {
			continue
		}
		fields := browserLoginToolFields(call)
		if target := firstNonEmptyString(call.Arguments["url"], fields["login_handoff_url"], fields["final_url"], fields["url"], fields["current_url"]); target != "" {
			return target
		}
	}
	return ""
}

func (loginHandoff) LoginPagePlan(block app.BrowserLoginBlock, pageID, reason, goal string, open bool) (string, map[string]any, string) {
	if open {
		target := firstNonEmptyString(block.LoginHandoffURL, block.ResumeArgs["url"])
		if target == "" {
			return "", nil, ""
		}
		return toolspec.BrowserOpen, map[string]any{
			"url":                target,
			"browser_mode":       "collaborative",
			"presentation":       "visible",
			"surface_visible":    true,
			"reason":             reason,
			"owner_id":           block.OwnerID,
			"browser_profile_id": block.BrowserProfileID,
		}, target
	}
	args := visibleBrowserResumeArgs(block, reason)
	if pageID == "" {
		return toolspec.BrowserListTabs, args, ""
	}
	args["page_id"] = pageID
	if strings.TrimSpace(goal) != "" {
		args["interaction_goal"] = goal
	}
	return toolspec.BrowserSnapshot, args, ""
}

func (loginHandoff) LoginPage(call app.ToolCall, preferredPageIDs ...string) (string, string, bool, bool) {
	target, found := browserSelectedTabTarget(call, preferredPageIDs...)
	return target.URL, target.PageID, browserListTabsReturnedNoPages(call), found
}

func (loginHandoff) LoginTarget(state *app.WorkflowState, block app.BrowserLoginBlock, url, pageID string) (string, string, bool, error) {
	safeURL := BrowserSafeHandoffURL(block.Target, url)
	if state == nil {
		return "", safeURL, true, nil
	}
	switch state.Route.Slots.TargetKind {
	case string(app.TargetKindBrowserCurrentTab):
		expectedPageID := firstNonEmptyString(block.LastVisiblePageID, block.LoginHandoffPageID)
		return "当前任务标签页", safeURL, expectedPageID == "" || pageID == expectedPageID, nil
	case "url":
		expected := NormalizeBrowserURL(state.Route.Slots.TargetRef)
		if !browserLoginResumeURLUsable(expected) {
			return expected, safeURL, false, errors.New("browser resume lost the frozen workflow target")
		}
		matches := BrowserTargetMatchesURL(expected, state.Route.Facts["browser_destination"], url) ||
			// A step other than a sign-in is done on the page the run had
			// reached, which may lie past the frozen start page.
			block.HandoffReason() != app.BrowserHandoffReasonLogin && BrowserPresentationURLMatchesRoute(state, url)
		return expected, safeURL, matches, nil
	default:
		return "", safeURL, false, errors.New("browser resume has an unsupported frozen workflow target")
	}
}

func (loginHandoff) LoginVisibleEvidence(state *app.WorkflowState, block app.BrowserLoginBlock, call app.ToolCall, outcome app.ToolOutcome) (app.AuditEvent, *app.BrowserResultEvidence, app.BrowserLoginBlock) {
	assessment := assessBrowserAuthentication(call, browserLoginToolFields(call))
	event := app.AuditEvent{
		Type:    "browser_auth.visible_confirmation",
		Summary: string(assessment.State),
		Fields: map[string]any{
			"phase":        "visible_snapshot",
			"tool_call_id": call.ID,
			"state":        string(assessment.State),
			"confidence":   assessment.Confidence,
			"signals":      assessment.Signals,
		},
	}
	evidence, reason := browserHandoffVisibleEvidence(state, block, call, outcome)
	if assessment.State == browserauth.Authenticated && reason == "" {
		return event, evidence, block
	}
	if block.HandoffReason() != app.BrowserHandoffReasonLogin && reason == "" {
		// The owner did a step other than a sign-in: the page state they
		// left decides what happens next, read on a fresh hidden snapshot.
		return event, evidence, block
	}
	block = updateBrowserLoginBlockFromResumeCall(block, call)
	block.Status = app.BrowserHandoffStatusWaitingOwner
	if block.LastError == "" {
		switch {
		case reason != "":
			block.LastError = reason
		case assessment.State == browserauth.Unknown:
			block.LastError = "browser_login_auth_evidence_inconclusive"
		default:
			block.LastError = "browser_login_block_still_unauthenticated"
		}
	}
	return event, nil, block
}

// HandoffApproval words the approval box the owner answers.
func (loginHandoff) HandoffApproval(block app.BrowserLoginBlock) (string, string) {
	return BrowserHandoffApprovalSummary(block), BrowserHandoffApprovalReason(block)
}

func (loginHandoff) LoginMessage(kind string, block app.BrowserLoginBlock, target, current string) string {
	return browserHandoffApprovalMessage(kind, block, target, current)
}

// LoginHandoffReset restarts the interrupted node at its tab scan.
func (loginHandoff) LoginHandoffReset() (string, map[app.TransitionID]bool) {
	return BrowserStageScanTabs, BrowserHandoffPreservedTransitions
}

// LoginHandoffReset restarts a page read at its health check.
func (BrowserPageReadProfile) LoginHandoffReset() (string, map[app.TransitionID]bool) {
	return BrowserPageReadStageHealth, BrowserHandoffPreservedTransitions
}

// loginToolResultMessage is the part of a tool call's observation summary
// (the core's tool result message) that a sign-in assessment reads.
type loginToolResultMessage struct {
	Summary    string         `json:"summary"`
	Structured map[string]any `json:"structured,omitempty"`
	Evidence   []struct {
		Text string `json:"text"`
	} `json:"evidence,omitempty"`
}

func browserToolMayCreateLoginBlock(tool string) bool {
	return tool == toolspec.BrowserRead || strings.HasPrefix(tool, "browser.")
}

func browserLoginToolFields(call app.ToolCall) map[string]any {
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
	assessment := assessBrowserAuthentication(call, fields)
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
		fields["auth_site_origin"] = browserLoginURLOrigin(targetURL)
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

func browserLoginURLOrigin(raw string) string {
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

func browserOutputNeedsLoginBlock(output map[string]any) bool {
	status := strings.ToLower(strings.TrimSpace(stringValue(output["browser_auth_status"])))
	if status == "handoff_waiting" || status == "handoff_required" {
		return true
	}
	return workflowprofile.BoolValue(output["login_handoff_opened"]) ||
		(workflowprofile.BoolValue(output["auth_challenge_detected"]) && workflowprofile.BoolValue(output["login_handoff_required"]))
}

func browserHandoffVisibleEvidence(state *app.WorkflowState, block app.BrowserLoginBlock, call app.ToolCall, outcome app.ToolOutcome) (*app.BrowserResultEvidence, string) {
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
		if _, reason := BrowserValidatedSnapshot(state, outcome, app.BrowserPresentationVisible); reason != "" {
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

func visibleBrowserResumeArgs(block app.BrowserLoginBlock, reason string) map[string]any {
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

func updateBrowserLoginBlockFromResumeCall(block app.BrowserLoginBlock, call app.ToolCall) app.BrowserLoginBlock {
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

func browserListTabsReturnedNoPages(call app.ToolCall) bool {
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

type browserTabTarget struct {
	URL, PageID, Title string
}

func browserSelectedTabTarget(call app.ToolCall, preferredPageIDs ...string) (browserTabTarget, bool) {
	if (call.Tool != toolspec.BrowserListTabs && call.Tool != toolspec.BrowserOpen) || !toolCallCompleted(call) {
		return browserTabTarget{}, false
	}
	pages := browserOutcomePages(call.Result)
	candidates := []browserTabTarget{}
	selectedTarget := browserTabTarget{}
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
		if !browserLoginResumeURLUsable(url) {
			continue
		}
		pageID := strings.TrimSpace(stringValue(item["page_id"]))
		if pageID == "" || pageID == "<nil>" {
			continue
		}
		target := browserTabTarget{URL: url, PageID: pageID, Title: stringValue(item["title"])}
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
	return browserTabTarget{}, false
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

func assessBrowserAuthentication(call app.ToolCall, fields map[string]any) browserauth.Assessment {
	status := strings.ToLower(strings.TrimSpace(stringValue(fields["browser_auth_status"])))
	pageState := strings.ToLower(strings.TrimSpace(stringValue(fields["browser_page_auth_state"])))
	pageConfidence := strings.TrimSpace(stringValue(fields["browser_page_auth_confidence"]))
	pageSignals := workflowprofile.StringSliceValue(fields["browser_page_auth_signals"])
	if pageState == string(browserauth.Challenged) {
		return browserauth.Assessment{State: browserauth.Challenged, Confidence: firstNonEmptyString(pageConfidence, "provider"), Signals: append([]string(nil), pageSignals...)}
	}
	if pageState == string(browserauth.Authenticated) {
		return browserauth.Assessment{State: browserauth.Authenticated, Confidence: firstNonEmptyString(pageConfidence, "provider"), Signals: append([]string(nil), pageSignals...)}
	}
	if status == "handoff_waiting" || status == "handoff_required" || workflowprofile.BoolValue(fields["auth_challenge_detected"]) || workflowprofile.BoolValue(fields["login_handoff_required"]) {
		return browserauth.Assessment{State: browserauth.Challenged, Confidence: "provider", Signals: []string{"structured_auth_challenge"}}
	}
	if status == "profile_verified" || status == "authenticated" || status == "verified" || status == "signed_in" {
		return browserauth.Assessment{State: browserauth.Authenticated, Confidence: "provider", Signals: []string{"structured_" + status}}
	}
	// An open that arrived at a sign-in page instead of the page asked for.
	if page, ok := browserSelectedTabTarget(call); ok && call.Tool == toolspec.BrowserOpen {
		if redirect := browserauth.ClassifyRedirect(stringValue(call.Arguments["url"]), page.URL, page.Title); redirect.State == browserauth.Challenged {
			return redirect
		}
	}
	if pageState == string(browserauth.Unknown) || status == "profile_inconclusive" {
		return browserauth.Assessment{State: browserauth.Unknown, Confidence: firstNonEmptyString(pageConfidence, "insufficient"), Signals: append([]string(nil), pageSignals...)}
	}
	if browserauth.TitleChallenge(firstNonEmptyString(fields["title"], fields["current_title"])) {
		return browserauth.Assessment{State: browserauth.Challenged, Confidence: "structured_title", Signals: []string{"structured_auth_title"}}
	}

	text := browserLoginObservationText(call, fields)
	challenge := browserauth.ObservationChallenge(text)
	authenticated := browserauth.ObservationSignedIn(text)
	if challenge && authenticated {
		return browserauth.Assessment{State: browserauth.Unknown, Confidence: "conflicting", Signals: []string{"visible_auth_challenge", "visible_authenticated_control"}}
	}
	if challenge {
		if call.Tool == toolspec.BrowserOpen || call.Tool == toolspec.BrowserNavigate {
			return browserauth.Assessment{State: browserauth.Unknown, Confidence: "untrusted_page_text", Signals: []string{"untrusted_auth_text"}}
		}
		return browserauth.Assessment{State: browserauth.Challenged, Confidence: "visible_ui", Signals: []string{"visible_auth_challenge"}}
	}
	if authenticated {
		return browserauth.Assessment{State: browserauth.Authenticated, Confidence: "visible_ui", Signals: []string{"visible_authenticated_control"}}
	}
	if value, ok := fields["auth_challenge_detected"]; ok && !workflowprofile.BoolValue(value) && (workflowprofile.BoolValue(fields["rendered"]) || status != "") {
		return browserauth.Assessment{State: browserauth.Authenticated, Confidence: "provider_negative", Signals: []string{"structured_no_auth_challenge"}}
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

func browserLoginResumeURLUsable(raw string) bool {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Hostname() == "" {
		return false
	}
	return parsed.Scheme == "http" || parsed.Scheme == "https"
}
