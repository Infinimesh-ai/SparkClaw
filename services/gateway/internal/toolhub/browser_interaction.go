package toolhub

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

type browserSnapshotRecord struct {
	CallID             string
	Index              int
	SnapshotID         string
	PreviousSnapshotID string
	PageID             string
	URL                string
	Digest             string
	ContentDigest      string
	Generation         uint64
	PageGeneration     uint64
	Refs               map[string]bool
	ClickableRefs      map[string]bool
	Labels             map[string]string
	Roles              map[string]string
	Containers         map[string]string
	ShortRefs          map[string]string
	OptionCounts       map[string]int
	// Values holds what each control shows: its text or value, and the
	// names of its selected options.
	Values map[string][]string
}

func (h *ToolHub) clickBrowserInteraction(ctx context.Context, args map[string]any, sessionID, runID string) (Result, error) {
	run, ok, err := h.store.GetRun(ctx, runID)
	if err != nil {
		return Result{}, errors.New("browser interaction workflow state is unavailable")
	}
	if ok && run.Workflow != nil && run.Workflow.Plan.ProfileID == app.WorkflowBrowserInteraction {
		snapshotID := strings.TrimSpace(browserAutomationStringValue(args["snapshot_id"]))
		elementRef := strings.TrimSpace(browserAutomationStringValue(args["uid"]))
		calls, err := h.store.ListToolCalls(ctx, sessionID)
		if err != nil {
			return Result{}, errors.New("browser interaction evidence is unavailable")
		}
		if snapshot, found := findBrowserSnapshotRecord(calls, runID, snapshotID); found {
			if label := strings.TrimSpace(snapshot.Labels[elementRef]); unsafeBrowserInteractionLabel(label) {
				return Result{}, &app.CodedToolError{
					Code: app.ToolErrorUnsafeClickTarget,
					Err:  fmt.Errorf("unsafe click target %q is outside the bounded browser.interaction contract", label),
				}
			}
			if repeatedValidatedBrowserSemanticAction(calls, runID, snapshot, elementRef) {
				if browserInteractionMergedRun(run) && BrowserActionFitsControl("browser.type", snapshot.Roles[elementRef], snapshot.OptionCounts[elementRef]) {
					// Clicking a validated text field again is a wrong next
					// step, not a stuck page: the model may still type.
					return Result{}, BrowserRepeatedFieldClickError(snapshot.ShortRefs[elementRef], snapshot.Roles[elementRef], snapshot.Labels[elementRef])
				}
				return Result{}, &app.CodedToolError{
					Code: app.ToolErrorBrowserInteractionLoop,
					Err:  errors.New("browser click repeats a semantic action whose state transition was already validated"),
				}
			}
		}
	}
	return h.browserAutomationTool(ctx, "browser.click", args, sessionID)
}

func (h *ToolHub) validateBrowserTransition(ctx context.Context, args map[string]any, sessionID, runID string) (Result, error) {
	beforeID := strings.TrimSpace(browserAutomationStringValue(args["before_snapshot_id"]))
	afterID := strings.TrimSpace(browserAutomationStringValue(args["after_snapshot_id"]))
	elementRef := strings.TrimSpace(browserAutomationStringValue(args["element_ref"]))
	if beforeID == "" || afterID == "" || beforeID == afterID {
		return Result{}, errors.New("browser.validate_transition requires two different snapshot IDs")
	}
	calls, err := h.store.ListToolCalls(ctx, sessionID)
	if err != nil {
		return Result{}, errors.New("browser transition evidence is unavailable")
	}
	before, beforeOK := findBrowserSnapshotRecord(calls, runID, beforeID)
	after, afterOK := findBrowserSnapshotRecord(calls, runID, afterID)
	if !beforeOK || !afterOK || before.Index >= after.Index {
		return Result{}, errors.New("browser.validate_transition snapshots are unavailable or out of order in the current run")
	}
	action, actionIndex, ok := findBrowserActionBetween(calls, runID, before.Index, after.Index, beforeID, elementRef)
	if !ok || !before.Refs[elementRef] {
		return Result{}, errors.New("browser.validate_transition could not bind one action to the before snapshot")
	}
	if action.Tool == "browser.type" || action.Tool == "browser.select" {
		return validateBrowserFillTransition(calls, runID, before, after, action, elementRef)
	}
	click, clickIndex := action, actionIndex
	if after.PreviousSnapshotID != "" && after.PreviousSnapshotID != beforeID {
		return Result{}, errors.New("browser.validate_transition after snapshot does not follow the bound click snapshot")
	}
	if clicked := browserClickOutputRef(click); clicked != "" && clicked != elementRef {
		return Result{}, errors.New("browser.validate_transition click result does not match the selected snapshot element")
	}
	if before.Generation == 0 || after.Generation == 0 || before.Generation != after.Generation {
		return Result{}, errors.New("browser.validate_transition snapshots do not share the current session generation")
	}
	stateChanged := before.ContentDigest != "" && after.ContentDigest != "" && before.ContentDigest != after.ContentDigest
	if !stateChanged || priorValidatedBrowserState(calls, runID, clickIndex, after.ContentDigest) {
		return Result{}, errors.New("browser.validate_transition detected no new page state")
	}
	return Result{Output: map[string]any{
		"schema_version":     2,
		"status":             "validated",
		"code":               "ok",
		"before_snapshot_id": beforeID,
		"after_snapshot_id":  afterID,
		"page_id":            after.PageID,
		"element_ref":        elementRef,
		"session_generation": after.Generation,
		"state_changed":      true,
		"before_digest":      before.ContentDigest,
		"after_digest":       after.ContentDigest,
		"click_count":        completedBrowserClickCount(calls, runID, after.Index),
	}}, nil
}

func (h *ToolHub) assessBrowserGoal(ctx context.Context, args map[string]any, sessionID, runID string) (Result, error) {
	snapshotID := strings.TrimSpace(browserAutomationStringValue(args["snapshot_id"]))
	verdict := strings.ToLower(strings.TrimSpace(browserAutomationStringValue(args["verdict"])))
	evidenceRefs := browserInteractionStringSlice(args["evidence_refs"])
	if verdict != "satisfied" && verdict != "success" && verdict != "succeeded" && verdict != "progress" && verdict != "failure" {
		return Result{}, errors.New("browser.assess_goal verdict is unsupported")
	}
	if len(evidenceRefs) == 0 {
		return Result{}, errors.New("browser.assess_goal requires current after-snapshot evidence citations")
	}
	calls, err := h.store.ListToolCalls(ctx, sessionID)
	if err != nil {
		return Result{}, errors.New("browser goal evidence is unavailable")
	}
	snapshot, ok := findBrowserSnapshotRecord(calls, runID, snapshotID)
	if !ok {
		return Result{}, errors.New("browser.assess_goal snapshot is unavailable in the current run")
	}
	for _, ref := range evidenceRefs {
		if !snapshot.Refs[ref] {
			return Result{}, fmt.Errorf("browser.assess_goal evidence ref %q is foreign to the current snapshot", ref)
		}
	}
	draftProfile, merged := false, false
	if run, found, err := h.store.GetRun(ctx, runID); err != nil {
		return Result{}, errors.New("browser interaction workflow state is unavailable")
	} else if found && run.Workflow != nil {
		draftProfile = run.Workflow.Plan.ProfileID == app.WorkflowBrowserFormDraft
		merged = browserInteractionMergedRun(run)
	}
	actionCount := completedBrowserClickCount(calls, runID, snapshot.Index)
	actionLimit := 3
	actionOnlyEvidence := browserGoalEvidenceOnlyOffersActions(snapshot, evidenceRefs)
	if draftProfile {
		actionCount = completedBrowserDraftCount(calls, runID, snapshot.Index)
		actionLimit = app.BrowserFormDraftMaxActions
		actionOnlyEvidence = browserGoalEvidenceOnlyOffersControls(snapshot, evidenceRefs)
	}
	if merged {
		// Clicks and fills share one cap, which Runtime enforces from the
		// frozen plan; progress at the cap presents the last validated state.
		actionCount += completedBrowserDraftCount(calls, runID, snapshot.Index)
		actionLimit = int(^uint(0) >> 1)
	}
	if (verdict == "satisfied" || verdict == "success" || verdict == "succeeded") &&
		actionCount == 0 && actionOnlyEvidence {
		verdict = "progress"
	}
	status, code := verdict, "ok"
	if verdict == "satisfied" || verdict == "success" || verdict == "succeeded" {
		status = "succeeded"
	}
	if verdict == "failure" {
		status, code = "failed", "interaction_goal_failed"
	} else if verdict == "progress" && actionCount >= actionLimit {
		status, code = "failed", "interaction_attempt_limit"
	} else if verdict == "progress" && actionCount == 0 && actionOnlyEvidence {
		code = "action_required"
	}
	return Result{Output: map[string]any{
		"schema_version":     2,
		"status":             status,
		"code":               code,
		"snapshot_id":        snapshotID,
		"page_id":            snapshot.PageID,
		"session_generation": snapshot.Generation,
		"goal_satisfied":     status == "succeeded",
		"evidence_refs":      evidenceRefs,
		"reason_code":        code,
		"click_count":        completedBrowserClickCount(calls, runID, snapshot.Index),
		"draft_action_count": completedBrowserDraftCount(calls, runID, snapshot.Index),
	}}, nil
}

func repeatedValidatedBrowserSemanticAction(calls []app.ToolCall, runID string, current browserSnapshotRecord, elementRef string) bool {
	currentKey := browserInteractionSemanticControlKey(current, elementRef)
	if currentKey == "" {
		return false
	}
	for index := len(calls) - 1; index >= 0; index-- {
		call := calls[index]
		if call.RunID != runID || call.Tool != "browser.validate_transition" || call.Status != app.ToolCallStatusCompleted {
			continue
		}
		payload, ok := browserInteractionMap(call.Result)
		if !ok || strings.TrimSpace(browserAutomationStringValue(payload["status"])) != "validated" {
			continue
		}
		beforeID := strings.TrimSpace(browserAutomationStringValue(payload["before_snapshot_id"]))
		priorRef := strings.TrimSpace(browserAutomationStringValue(payload["element_ref"]))
		before, found := findBrowserSnapshotRecord(calls, runID, beforeID)
		if found && browserInteractionSemanticControlKey(before, priorRef) == currentKey {
			return true
		}
	}
	return false
}

func browserInteractionSemanticControlKey(snapshot browserSnapshotRecord, ref string) string {
	role := strings.ToLower(strings.TrimSpace(snapshot.Roles[ref]))
	label := strings.ToLower(strings.TrimSpace(snapshot.Labels[ref]))
	container := strings.ToLower(strings.TrimSpace(snapshot.Containers[ref]))
	if role == "" && label == "" {
		return ""
	}
	return strings.Join([]string{role, label, container}, "\x00")
}

func findBrowserSnapshotRecord(calls []app.ToolCall, runID, snapshotID string) (browserSnapshotRecord, bool) {
	for index := len(calls) - 1; index >= 0; index-- {
		call := calls[index]
		if call.RunID != runID || call.Tool != "browser.snapshot" || call.Status != app.ToolCallStatusCompleted {
			continue
		}
		snapshot, ok := browserSnapshotMap(call.Result)
		if !ok || strings.TrimSpace(browserAutomationStringValue(snapshot["snapshot_id"])) != snapshotID {
			continue
		}
		record := browserSnapshotRecord{
			CallID: call.ID, Index: index, SnapshotID: snapshotID,
			PreviousSnapshotID: strings.TrimSpace(browserAutomationStringValue(snapshot["previous_snapshot_id"])),
			PageID:             strings.TrimSpace(browserAutomationStringValue(snapshot["page_id"])),
			URL:                strings.TrimSpace(browserAutomationStringValue(snapshot["url"])),
			Digest:             strings.TrimSpace(browserAutomationStringValue(snapshot["digest"])),
			ContentDigest:      strings.TrimSpace(browserAutomationStringValue(snapshot["content_digest"])),
			Generation:         uint64(intLikeBrowserValue(snapshot["session_generation"])),
			PageGeneration:     uint64(intLikeBrowserValue(snapshot["page_generation"])),
			Refs:               map[string]bool{},
			ClickableRefs:      map[string]bool{},
			Labels:             map[string]string{},
			Roles:              map[string]string{},
			Containers:         map[string]string{},
			ShortRefs:          map[string]string{},
			OptionCounts:       map[string]int{},
			Values:             map[string][]string{},
		}
		for _, raw := range browserInteractionSlice(firstBrowserValue(snapshot["controls"], snapshot["refs"])) {
			control, ok := browserInteractionMap(raw)
			if !ok {
				continue
			}
			if ref := strings.TrimSpace(firstBrowserString(control["ref"], control["element_ref"])); ref != "" {
				record.Refs[ref] = true
				record.Labels[ref] = strings.TrimSpace(firstBrowserString(control["accessible_name"], control["name"]))
				record.Roles[ref] = strings.TrimSpace(firstBrowserString(control["role"]))
				record.Containers[ref] = strings.TrimSpace(firstBrowserString(control["container"]))
				record.ShortRefs[ref] = strings.TrimSpace(firstBrowserString(control["short_ref"]))
				record.OptionCounts[ref] = browserControlOptionCount(control)
				record.Values[ref] = browserControlShownValues(control)
			}
		}
		for _, ref := range browserInteractionStringSlice(snapshot["action_refs"]) {
			if record.Refs[ref] {
				record.ClickableRefs[ref] = true
			}
		}
		return record, true
	}
	return browserSnapshotRecord{}, false
}

func browserControlShownValues(control map[string]any) []string {
	// Snapshot controls carry their semantic evidence flattened; older
	// projections nest it under "evidence".
	values := []string{}
	evidence, _ := browserInteractionMap(control["evidence"])
	for _, source := range []map[string]any{control, evidence} {
		if source == nil {
			continue
		}
		for _, key := range []string{"value", "text"} {
			if text := strings.TrimSpace(browserAutomationStringValue(source[key])); text != "" && text != "<nil>" {
				values = append(values, text)
			}
		}
	}
	options := control["options"]
	if options == nil && evidence != nil {
		options = evidence["options"]
	}
	if options != nil {
		for _, raw := range browserInteractionSlice(options) {
			option, ok := browserInteractionMap(raw)
			if !ok || option["selected"] != true {
				continue
			}
			if name := strings.TrimSpace(browserAutomationStringValue(option["name"])); name != "" {
				values = append(values, name)
			}
		}
	}
	return values
}

func browserGoalEvidenceOnlyOffersActions(snapshot browserSnapshotRecord, evidenceRefs []string) bool {
	if len(evidenceRefs) == 0 {
		return false
	}
	for _, ref := range evidenceRefs {
		if !snapshot.ClickableRefs[ref] {
			return false
		}
	}
	return true
}

func browserGoalEvidenceOnlyOffersControls(snapshot browserSnapshotRecord, evidenceRefs []string) bool {
	if len(evidenceRefs) == 0 {
		return false
	}
	for _, ref := range evidenceRefs {
		if !snapshot.Refs[ref] {
			return false
		}
	}
	return true
}

func intLikeBrowserValue(value any) int {
	switch typed := value.(type) {
	case int:
		return typed
	case int64:
		return int(typed)
	case float64:
		return int(typed)
	case json.Number:
		parsed, _ := typed.Int64()
		return int(parsed)
	default:
		var parsed int
		_, _ = fmt.Sscan(strings.TrimSpace(browserAutomationStringValue(value)), &parsed)
		return parsed
	}
}

func unsafeBrowserInteractionLabel(label string) bool {
	lower := strings.ToLower(strings.TrimSpace(label))
	if lower == "" {
		return false
	}
	for _, term := range []string{"删除", "移除", "发布", "发送", "购买", "付款", "支付", "下单", "确认订单", "退出登录", "注销", "授权"} {
		if strings.Contains(lower, term) {
			return true
		}
	}
	normalized := " " + strings.Join(strings.FieldsFunc(lower, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsNumber(r)
	}), " ") + " "
	for _, term := range []string{"delete", "remove", "publish", "send", "buy", "purchase", "pay", "checkout", "place order", "confirm order", "log out", "logout", "sign out", "authorize", "grant access"} {
		if strings.Contains(normalized, " "+term+" ") {
			return true
		}
	}
	return false
}

func findBrowserClickBetween(calls []app.ToolCall, runID string, beforeIndex, afterIndex int, snapshotID, elementRef string) (app.ToolCall, int, bool) {
	for index := beforeIndex + 1; index < afterIndex && index < len(calls); index++ {
		call := calls[index]
		if call.RunID != runID || call.Tool != "browser.click" || !browserInteractionToolCallCompleted(call) {
			continue
		}
		if strings.TrimSpace(browserAutomationStringValue(call.Arguments["snapshot_id"])) == snapshotID &&
			strings.TrimSpace(browserAutomationStringValue(call.Arguments["uid"])) == elementRef {
			return call, index, true
		}
	}
	return app.ToolCall{}, 0, false
}

// findBrowserActionBetween binds the one click, type or select between two
// snapshots to the element of the before snapshot.
func findBrowserActionBetween(calls []app.ToolCall, runID string, beforeIndex, afterIndex int, snapshotID, elementRef string) (app.ToolCall, int, bool) {
	for index := beforeIndex + 1; index < afterIndex && index < len(calls); index++ {
		call := calls[index]
		if call.RunID != runID || !browserInteractionToolCallCompleted(call) ||
			call.Tool != "browser.click" && call.Tool != "browser.type" && call.Tool != "browser.select" {
			continue
		}
		if strings.TrimSpace(browserAutomationStringValue(call.Arguments["snapshot_id"])) == snapshotID &&
			strings.TrimSpace(browserAutomationStringValue(call.Arguments["uid"])) == elementRef {
			return call, index, true
		}
	}
	return app.ToolCall{}, 0, false
}

// validateBrowserFillTransition verifies typing and selection. Filled values
// are omitted from the rendered-content digest, so the proof is the snapshot
// lineage (same session, the after snapshot follows the bound one, a newer
// page generation) plus the same control showing the requested value.
func validateBrowserFillTransition(calls []app.ToolCall, runID string, before, after browserSnapshotRecord, action app.ToolCall, elementRef string) (Result, error) {
	if before.Generation == 0 || before.Generation != after.Generation {
		return Result{}, errors.New("browser.validate_transition snapshots do not share the current session generation")
	}
	if after.PreviousSnapshotID != before.SnapshotID {
		return Result{}, errors.New("browser.validate_transition after snapshot does not follow the filled snapshot")
	}
	if before.PageGeneration == 0 || after.PageGeneration <= before.PageGeneration {
		return Result{}, errors.New("browser.validate_transition fill did not advance the page generation")
	}
	valueKey := "text"
	if action.Tool == "browser.select" {
		valueKey = "value"
	}
	requested := strings.TrimSpace(browserAutomationStringValue(action.Arguments[valueKey]))
	key := browserInteractionSemanticControlKey(before, elementRef)
	confirmed := false
	for ref := range after.Refs {
		if key == "" || browserInteractionSemanticControlKey(after, ref) != key {
			continue
		}
		for _, shown := range after.Values[ref] {
			if requested != "" && strings.TrimSpace(shown) == requested {
				confirmed = true
			}
		}
	}
	if !confirmed {
		return Result{}, errors.New("browser.validate_transition fresh snapshot does not show the requested value")
	}
	return Result{Output: map[string]any{
		"schema_version":     2,
		"status":             "validated",
		"code":               "ok",
		"operation":          strings.TrimPrefix(action.Tool, "browser."),
		"before_snapshot_id": before.SnapshotID,
		"after_snapshot_id":  after.SnapshotID,
		"page_id":            after.PageID,
		"element_ref":        elementRef,
		"session_generation": after.Generation,
		"state_changed":      true,
		"value_confirmed":    true,
		"before_digest":      before.ContentDigest,
		"after_digest":       after.ContentDigest,
		"click_count":        completedBrowserClickCount(calls, runID, after.Index),
		"draft_action_count": completedBrowserDraftCount(calls, runID, after.Index),
	}}, nil
}

func completedBrowserClickCount(calls []app.ToolCall, runID string, throughIndex int) int {
	count := 0
	for index, call := range calls {
		if index > throughIndex {
			break
		}
		if call.RunID == runID && call.Tool == "browser.click" && browserInteractionToolCallCompleted(call) {
			count++
		}
	}
	return count
}

func completedBrowserDraftCount(calls []app.ToolCall, runID string, throughIndex int) int {
	count := 0
	for index, call := range calls {
		if index > throughIndex {
			break
		}
		if call.RunID == runID && (call.Tool == "browser.type" || call.Tool == "browser.select") && browserInteractionToolCallCompleted(call) {
			count++
		}
	}
	return count
}

func browserInteractionToolCallCompleted(call app.ToolCall) bool {
	return call.Status.Completed()
}

func priorValidatedBrowserState(calls []app.ToolCall, runID string, beforeIndex int, digest string) bool {
	if digest == "" {
		return false
	}
	for index, call := range calls {
		if index >= beforeIndex {
			break
		}
		if call.RunID != runID || call.Tool != "browser.validate_transition" || call.Status != app.ToolCallStatusCompleted {
			continue
		}
		output, ok := browserInteractionMap(call.Result)
		if ok && strings.TrimSpace(browserAutomationStringValue(output["after_digest"])) == digest {
			return true
		}
	}
	return false
}

func browserSnapshotMap(value any) (map[string]any, bool) {
	outer, ok := browserInteractionMap(value)
	if !ok {
		return nil, false
	}
	payload := outer
	if nested, ok := browserInteractionMap(outer["output"]); ok {
		payload = nested
	}
	if snapshot, ok := browserInteractionMap(payload["snapshot"]); ok {
		return snapshot, true
	}
	if strings.TrimSpace(browserAutomationStringValue(payload["snapshot_id"])) != "" {
		return payload, true
	}
	return nil, false
}

func browserClickOutputRef(call app.ToolCall) string {
	outer, ok := browserInteractionMap(call.Result)
	if !ok {
		return ""
	}
	payload := outer
	if nested, ok := browserInteractionMap(outer["output"]); ok {
		payload = nested
	}
	return strings.TrimSpace(firstBrowserString(payload["clicked"], payload["element_ref"], payload["ref"]))
}

func browserInteractionMap(value any) (map[string]any, bool) {
	if value == nil {
		return nil, false
	}
	if mapped, ok := value.(map[string]any); ok {
		return mapped, true
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return nil, false
	}
	var mapped map[string]any
	if err := json.Unmarshal(raw, &mapped); err != nil {
		return nil, false
	}
	return mapped, true
}

func browserInteractionSlice(value any) []any {
	if values, ok := value.([]any); ok {
		return values
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return nil
	}
	var values []any
	if err := json.Unmarshal(raw, &values); err != nil {
		return nil
	}
	return values
}

func browserInteractionStringSlice(value any) []string {
	out := []string{}
	switch typed := value.(type) {
	case []string:
		for _, text := range typed {
			if text = strings.TrimSpace(text); text != "" {
				out = append(out, text)
			}
		}
	default:
		for _, raw := range browserInteractionSlice(value) {
			text := strings.TrimSpace(browserAutomationStringValue(raw))
			if text != "" && text != "<nil>" {
				out = append(out, text)
			}
		}
	}
	return out
}

func firstBrowserValue(values ...any) any {
	for _, value := range values {
		if value != nil {
			return value
		}
	}
	return nil
}

func firstBrowserString(values ...any) string {
	for _, value := range values {
		if text := strings.TrimSpace(browserAutomationStringValue(value)); text != "" && text != "<nil>" {
			return text
		}
	}
	return ""
}
