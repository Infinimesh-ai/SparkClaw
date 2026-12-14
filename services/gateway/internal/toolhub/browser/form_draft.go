package browser

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"unicode"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub/core"
)

func (h hub) typeBrowserFormDraft(ctx context.Context, args map[string]any, sessionID, runID string) (core.Result, error) {
	return h.executeBrowserFormDraft(ctx, "browser.type", args, sessionID, runID)
}

func (h hub) selectBrowserFormDraft(ctx context.Context, args map[string]any, sessionID, runID string) (core.Result, error) {
	return h.executeBrowserFormDraft(ctx, "browser.select", args, sessionID, runID)
}

func (h hub) executeBrowserFormDraft(ctx context.Context, operation string, args map[string]any, sessionID, runID string) (core.Result, error) {
	run, ok, err := h.Repository().GetRun(ctx, runID)
	if err != nil {
		return core.Result{}, draftForbiddenError("browser form workflow state is unavailable")
	}
	loop := ok && browserLoopRun(run)
	if submit, present := args["submit"]; present && submit != false && (!loop || operation != "browser.type") {
		// Submitting an ordinary form needs no approval; only the step
		// loop's typing may press Enter.
		return core.Result{}, draftForbiddenError("browser form drafts cannot submit a form")
	}
	if !ok || run.SessionID != sessionID || !browserFormActionRun(run) {
		return core.Result{}, draftForbiddenError("browser form mutation is available only inside browser.interaction")
	}
	snapshotID := strings.TrimSpace(browserAutomationStringValue(args["snapshot_id"]))
	pageID := strings.TrimSpace(browserAutomationStringValue(args["page_id"]))
	elementRef := strings.TrimSpace(browserAutomationStringValue(args["uid"]))
	calls, err := h.Repository().ListToolCalls(ctx, sessionID)
	if err != nil {
		return core.Result{}, draftForbiddenError("browser form evidence is unavailable")
	}
	snapshot, found := findBrowserSnapshotRecord(calls, runID, snapshotID)
	latest, latestFound := latestBrowserSnapshotRecord(calls, runID)
	if !found || !latestFound || latest.SnapshotID != snapshotID || snapshot.PageID != pageID || !snapshot.Refs[elementRef] ||
		snapshot.Generation == 0 || snapshot.PageGeneration == 0 ||
		uint64(intLikeBrowserValue(args["session_generation"])) != snapshot.Generation ||
		uint64(intLikeBrowserValue(args["page_generation"])) != snapshot.PageGeneration {
		return core.Result{}, draftStaleError("browser form action is not bound to the latest page snapshot generation")
	}
	if run.Workflow.Browser != nil && !browserDraftTargetMatches(run.Workflow.Browser, snapshot.URL) {
		return core.Result{}, draftStaleError("browser form action target no longer matches the frozen browser target")
	}
	role := strings.ToLower(strings.TrimSpace(snapshot.Roles[elementRef]))
	label := strings.TrimSpace(snapshot.Labels[elementRef])
	container := strings.TrimSpace(snapshot.Containers[elementRef])
	if loop && forbiddenBrowserDraftControl(role, label, container) {
		// A password, code or payment field is the owner's to fill.
		return browserLoopNeedsOwner(operation, calls, snapshot, app.BrowserHandoffReasonSensitiveField, label), nil
	}
	if !BrowserDraftControlAllowed(operation, role, label, container) {
		if browserInteractionMergedRun(run) && label != "" && !forbiddenBrowserDraftControl(role, label, container) {
			return core.Result{}, BrowserActionTargetMismatchError(operation, snapshot.ShortRefs[elementRef], role, label, snapshot.OptionCounts[elementRef])
		}
		return core.Result{}, draftForbiddenError(fmt.Sprintf("browser form control %q is not an ordinary reversible draft field", label))
	}
	if browserInteractionMergedRun(run) && !BrowserActionFitsControl(operation, role, snapshot.OptionCounts[elementRef]) {
		return core.Result{}, BrowserActionTargetMismatchError(operation, snapshot.ShortRefs[elementRef], role, label, snapshot.OptionCounts[elementRef])
	}
	valueKey := "text"
	if operation == "browser.select" {
		valueKey = "value"
	}
	value := strings.TrimSpace(browserAutomationStringValue(args[valueKey]))
	ownerRequest := strings.TrimSpace(run.Workflow.Route.Slots.Query)
	if !BrowserDraftValueAllowed(ownerRequest, value) && loop {
		// A value the request does not give is the owner's decision.
		return browserLoopNeedsOwner(operation, calls, snapshot, app.BrowserHandoffReasonOwnerDecision, label), nil
	}
	if !BrowserDraftValueAllowed(ownerRequest, value) {
		return core.Result{}, draftForbiddenError("browser form value is not an exact owner-supplied value from the frozen request")
	}

	result, err := h.browserAutomationTool(ctx, operation, args, sessionID)
	if err != nil {
		if app.ToolErrorCodeFrom(err) == app.ToolErrorSnapshotStale {
			return core.Result{}, draftStaleError(err.Error())
		}
		return core.Result{}, err
	}
	output, _ := browserInteractionMap(result.Output)
	if output == nil {
		output = map[string]any{}
	}
	digest := sha256.Sum256([]byte(value))
	output["draft_action_id"] = app.NewID("browser_draft")
	output["operation"] = strings.TrimPrefix(operation, "browser.")
	output["page_id"] = pageID
	output["snapshot_id"] = snapshotID
	output["session_generation"] = snapshot.Generation
	output["page_generation"] = snapshot.PageGeneration
	output["snapshot_digest"] = snapshot.Digest
	output["element_ref"] = elementRef
	output["role"] = role
	output["accessible_name"] = label
	output["form_context"] = container
	output["value_source"] = "owner_request"
	output["value_digest"] = hex.EncodeToString(digest[:])
	result.Output = output
	return result, nil
}

// browserFormActionRun reports a run whose action stage may type and select:
// the merged browser.interaction revision 4.
func browserFormActionRun(run app.AgentRun) bool {
	return browserInteractionMergedRun(run)
}

func browserInteractionMergedRun(run app.AgentRun) bool {
	return run.Workflow != nil && run.Workflow.Plan.ProfileID == app.WorkflowBrowserInteraction &&
		run.Workflow.Plan.ProfileRevision >= app.BrowserWorkflowRevision4
}

func latestBrowserSnapshotRecord(calls []app.ToolCall, runID string) (browserSnapshotRecord, bool) {
	for index := len(calls) - 1; index >= 0; index-- {
		call := calls[index]
		if call.RunID != runID || call.Tool != "browser.snapshot" || call.Status != app.ToolCallStatusCompleted {
			continue
		}
		snapshot, ok := browserSnapshotMap(call.Result)
		if !ok {
			continue
		}
		return findBrowserSnapshotRecord(calls, runID, strings.TrimSpace(browserAutomationStringValue(snapshot["snapshot_id"])))
	}
	return browserSnapshotRecord{}, false
}

func BrowserDraftControlAllowed(operation, role, label, container string) bool {
	if strings.TrimSpace(label) == "" || forbiddenBrowserDraftControl(role, label, container) {
		return false
	}
	role = strings.ToLower(strings.TrimSpace(role))
	switch operation {
	case "browser.type":
		return role == "textbox" || role == "searchbox" || role == "combobox"
	case "browser.select":
		return role == "combobox" || role == "listbox"
	default:
		return false
	}
}

func BrowserDraftValueAllowed(ownerRequest, value string) bool {
	ownerRequest = strings.TrimSpace(ownerRequest)
	value = strings.TrimSpace(value)
	return ownerRequest != "" && value != "" && strings.Contains(ownerRequest, value)
}

func forbiddenBrowserDraftControl(role, label, container string) bool {
	lower := strings.ToLower(strings.TrimSpace(strings.Join([]string{role, label, container}, " ")))
	for _, marker := range []string{
		"password", "passkey", "passcode", "credential", "secret", "token", "one time", "otp", "captcha", "verification code",
		"payment", "card number", "bank", "purchase", "checkout", "delete", "remove", "submit", "send", "publish", "upload",
		"密码", "口令", "密钥", "令牌", "验证码", "校验码", "支付", "付款", "银行卡", "购买", "下单", "删除", "移除", "提交", "发送", "发布", "上传",
	} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	normalized := " " + strings.Join(strings.FieldsFunc(lower, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsNumber(r)
	}), " ") + " "
	for _, marker := range []string{"pin", "cvv", "cvc"} {
		if strings.Contains(normalized, " "+marker+" ") {
			return true
		}
	}
	return false
}

// browserDraftTargetMatches accepts a page on the frozen target's site or,
// once an earlier action of the run was validated, on the site that action
// reached (a followed link or a submitted search).
func browserDraftTargetMatches(browser *app.BrowserWorkflowState, candidate string) bool {
	parsed, err := url.Parse(strings.TrimSpace(candidate))
	if err != nil || parsed.Hostname() == "" || parsed.Scheme != "http" && parsed.Scheme != "https" {
		return false
	}
	target := browser.Target
	if target.TargetKind == app.BrowserTargetCurrentTab || strings.TrimSpace(target.CanonicalURL) == "" {
		return true
	}
	if app.BrowserRouteStaysOnSite(target.CanonicalURL, candidate) {
		return true
	}
	for index := len(browser.Actions) - 1; index >= 0; index-- {
		if action := browser.Actions[index]; action.Validated && action.RouteOrigin != "" {
			return app.BrowserRouteStaysOnSite(action.RouteOrigin, candidate)
		}
	}
	return false
}

func draftStaleError(message string) error {
	return &app.CodedToolError{Code: app.ToolErrorDraftActionStale, Err: errors.New(message)}
}

func draftForbiddenError(message string) error {
	return &app.CodedToolError{Code: app.ToolErrorDraftForbiddenControl, Err: errors.New(message)}
}
