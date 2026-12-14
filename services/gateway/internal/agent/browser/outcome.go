package browser

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"

	toolbrowser "github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub/browser"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/browserauth"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolspec"
)

// OutcomeRefinements are the outcome adapters of the browser tools: each
// refines the generic outcome of a call with the tool's typed result. The
// composition file registers them with the core.
var OutcomeRefinements = map[app.ToolOutcomeAdapter]func(call app.ToolCall, outcome app.ToolOutcome) app.ToolOutcome{
	app.OutcomeAdapterBrowserEmailSend:    refineEmailSendOutcome,
	app.OutcomeAdapterBrowserPublicTarget: refinePublicTargetOutcome,
	app.OutcomeAdapterBrowserForm:         refineFormOutcome,
	app.OutcomeAdapterBrowserVisual:       refineVisualOutcome,
	app.OutcomeAdapterBrowserTabs:         refineTabsOutcome,
	app.OutcomeAdapterBrowserHealth:       refineHealthOutcome,
	app.OutcomeAdapterBrowserFocus:        refineFocusOutcome,
	app.OutcomeAdapterBrowserOpen:         refineOpenOutcome,
	app.OutcomeAdapterBrowserClose:        refineCloseOutcome,
	app.OutcomeAdapterBrowserNavigate:     refineNavigateOutcome,
	app.OutcomeAdapterBrowserWait:         refineWaitOutcome,
	app.OutcomeAdapterBrowserSnapshot:     refineSnapshotOutcome,
	app.OutcomeAdapterBrowserClick:        refineClickOutcome,
	app.OutcomeAdapterBrowserTransition:   refineTransitionOutcome,
	app.OutcomeAdapterBrowserGoal:         refineGoalOutcome,
	app.OutcomeAdapterBrowserLoopEnd:      refineLoopEndOutcome,
	app.OutcomeAdapterBrowserVisualLocate: refineVisualLocateOutcome,
}

func refineEmailSendOutcome(call app.ToolCall, outcome app.ToolOutcome) app.ToolOutcome {
	outcome.Retryable = false
	if !toolCallCompleted(call) {
		return outcome
	}
	output, ok := anyMap(call.Result)
	if !ok || firstNonEmptyString(output["status"]) != "sent" || firstNonEmptyString(output["provider"]) == "" ||
		firstNonEmptyString(output["recipient_digest"]) == "" || intLikeValue(output["browser_credential_generation"]) <= 0 || intLikeValue(output["script_revision"]) <= 0 {
		return outcome
	}
	outcome.Signals = []app.OutcomeSignal{app.OutcomeSignalEmailSent}
	outcome.Refs = []app.ResourceRef{{
		Kind: "email_send_receipt", Ref: call.ID, Provenance: call.ID,
		Attributes: map[string]string{
			"provider":                      firstNonEmptyString(output["provider"]),
			"recipient_digest":              firstNonEmptyString(output["recipient_digest"]),
			"provider_message_id":           firstNonEmptyString(output["provider_message_id"]),
			"browser_credential_generation": strings.TrimSpace(stringValue(output["browser_credential_generation"])),
			"send_script_revision":          strings.TrimSpace(stringValue(output["script_revision"])),
		},
	}}
	return outcome
}

func refinePublicTargetOutcome(call app.ToolCall, outcome app.ToolOutcome) app.ToolOutcome {
	if !toolCallCompleted(call) {
		outcome.Signals = []app.OutcomeSignal{app.OutcomeSignalPublicTargetUnavailable}
		return outcome
	}
	output, ok := anyMap(call.Result)
	if !ok || firstNonEmptyString(output["status"]) != "resolved" {
		outcome.Signals = []app.OutcomeSignal{app.OutcomeSignalPublicTargetUnavailable}
		return outcome
	}
	finalURL := workflowprofile.NormalizeBrowserURL(firstNonEmptyString(output["normalized_final_url"]))
	evidenceID := firstNonEmptyString(output["evidence_id"])
	if finalURL == "" || evidenceID == "" {
		outcome.Signals = []app.OutcomeSignal{app.OutcomeSignalPublicTargetUnavailable}
		return outcome
	}
	attributes := map[string]string{}
	for _, key := range []string{"resolution_source", "owner_target_phrase", "requested_surface_kind", "info_request_id", "info_source_id", "source_result_ref", "canonical_entry_url", "normalized_final_url", "safety_gate_status", "created_at"} {
		if value := firstNonEmptyString(output[key]); value != "" {
			attributes[key] = value
		}
	}
	attributes["info_result_index"] = strconv.Itoa(intLikeValue(output["info_result_index"]))
	outcome.Signals = []app.OutcomeSignal{app.OutcomeSignalPublicTargetResolved}
	outcome.Refs = []app.ResourceRef{
		{Kind: "public_target_evidence", Ref: evidenceID, Provenance: call.ID, Attributes: attributes},
		{Kind: "public_target_url", Ref: finalURL, Provenance: call.ID, Attributes: map[string]string{"evidence_id": evidenceID}},
	}
	return outcome
}

func refineFormOutcome(call app.ToolCall, outcome app.ToolOutcome) app.ToolOutcome {
	if !toolCallCompleted(call) {
		switch app.ToolErrorCode(call.ErrorCode) {
		case app.ToolErrorDraftActionStale:
			outcome.Signals = []app.OutcomeSignal{app.OutcomeSignalSnapshotStale}
		case app.ToolErrorDraftForbiddenControl:
			outcome.Signals = []app.OutcomeSignal{app.OutcomeSignalDraftActionForbidden}
		case app.ToolErrorBrowserActionTargetMismatch:
			outcome = browserActionTargetMismatchOutcome(outcome, call)
		}
		return outcome
	}
	if needsOwner, ok := browserNeedsOwnerOutcome(call, outcome); ok {
		return needsOwner
	}
	operation := strings.TrimPrefix(call.Tool, "browser.")
	elementRef := firstNonEmptyString(call.Arguments["uid"])
	payload := browserDraftOutcomePayload(call.Result)
	sessionGeneration := browserSessionGenerationString(payload["session_generation"])
	if sessionGeneration == "" {
		sessionGeneration = browserSessionGenerationString(call.Arguments["session_generation"])
	}
	pageGeneration := browserSessionGenerationString(payload["page_generation"])
	if pageGeneration == "" {
		pageGeneration = browserSessionGenerationString(call.Arguments["page_generation"])
	}
	outcome.Signals = []app.OutcomeSignal{app.OutcomeSignalDraftActionCompleted}
	outcome.Refs = []app.ResourceRef{{Kind: "browser_draft", Ref: elementRef, Provenance: call.ID, Attributes: map[string]string{
		"action_id": firstNonEmptyString(payload["draft_action_id"], call.ID),
		"operation": operation, "page_id": firstNonEmptyString(payload["page_id"], call.Arguments["page_id"]), "snapshot_id": firstNonEmptyString(payload["snapshot_id"], call.Arguments["snapshot_id"]),
		"session_generation": sessionGeneration,
		"page_generation":    pageGeneration,
		"snapshot_digest":    firstNonEmptyString(payload["snapshot_digest"]), "role": firstNonEmptyString(payload["role"]),
		"name": firstNonEmptyString(payload["accessible_name"]), "container": firstNonEmptyString(payload["form_context"]),
		"value_source": firstNonEmptyString(payload["value_source"]), "value_digest": firstNonEmptyString(payload["value_digest"]),
	}}}
	return outcome
}

// browserActionTargetMismatchOutcome marks an action Runtime refused before
// dispatch because its control does not accept it. Nothing reached the page,
// so the action stage may choose again within its correction bound.
func browserActionTargetMismatchOutcome(outcome app.ToolOutcome, call app.ToolCall) app.ToolOutcome {
	outcome.Signals = []app.OutcomeSignal{app.OutcomeSignalActionTargetMismatch}
	outcome.Retryable = false
	outcome.Refs = []app.ResourceRef{{
		Kind: "browser_action_rejection", Ref: firstNonEmptyString(call.Arguments["uid"]), Provenance: call.ID,
		Attributes: map[string]string{
			"operation":   strings.TrimPrefix(call.Tool, "browser."),
			"snapshot_id": firstNonEmptyString(call.Arguments["snapshot_id"]),
		},
	}}
	return outcome
}

func browserDraftOutcomePayload(value any) map[string]any {
	outer, ok := anyMap(value)
	if !ok {
		return map[string]any{}
	}
	if firstNonEmptyString(outer["draft_action_id"]) != "" {
		return outer
	}
	return BrowserOutcomePayload(value)
}

func refineVisualOutcome(call app.ToolCall, outcome app.ToolOutcome) app.ToolOutcome {
	if !toolCallCompleted(call) {
		if app.ToolErrorCode(call.ErrorCode) == app.ToolErrorVisualEvidenceStale {
			outcome.Signals = []app.OutcomeSignal{app.OutcomeSignalVisualEvidenceStale}
		}
		return outcome
	}
	output, ok := anyMap(call.Result)
	if !ok || firstNonEmptyString(output["status"]) != "completed" || firstNonEmptyString(output["evidence_id"]) == "" {
		return outcome
	}
	attributes := map[string]string{}
	for _, key := range []string{"reason", "page_id", "snapshot_id", "snapshot_digest", "normalized_url", "screenshot_ref", "screenshot_digest", "summary", "model", "profile", "lane", "created_at"} {
		if value := firstNonEmptyString(output[key]); value != "" {
			attributes[key] = value
		}
	}
	attributes["session_generation"] = browserSessionGenerationString(output["session_generation"])
	attributes["page_generation"] = browserSessionGenerationString(output["page_generation"])
	outcome.Signals = []app.OutcomeSignal{app.OutcomeSignalVisualEvidenceAvailable}
	outcome.Refs = []app.ResourceRef{{Kind: "browser_visual_evidence", Ref: firstNonEmptyString(output["evidence_id"]), Provenance: call.ID, Attributes: attributes}}
	return outcome
}

func refineTabsOutcome(call app.ToolCall, outcome app.ToolOutcome) app.ToolOutcome {
	if !toolCallCompleted(call) {
		return outcome
	}
	outcome.Signals = []app.OutcomeSignal{app.OutcomeSignalTabsScanned}
	for _, raw := range browserOutcomePages(call.Result) {
		page, ok := anyMap(raw)
		if !ok {
			continue
		}
		pageID := firstNonEmptyString(page["page_id"])
		pageURL := workflowprofile.NormalizeBrowserURL(firstNonEmptyString(page["url"], page["final_url"]))
		if pageID == "" || pageURL == "" {
			continue
		}
		attributes := browserOutcomeIdentityAttributes(page, map[string]string{"url": pageURL})
		if workflowprofile.BoolValue(page["selected"]) {
			attributes["selected"] = "true"
		}
		outcome.Refs = append(outcome.Refs, app.ResourceRef{Kind: "browser_tab", Ref: pageID, Provenance: call.ID, Attributes: attributes})
	}
	return outcome
}

func refineHealthOutcome(call app.ToolCall, outcome app.ToolOutcome) app.ToolOutcome {
	if !toolCallCompleted(call) {
		outcome.Signals = []app.OutcomeSignal{app.OutcomeSignalBrowserUnavailable}
		return outcome
	}
	payload := BrowserOutcomePayload(call.Result)
	if browserHealthHealthy(payload) {
		outcome.Signals = []app.OutcomeSignal{app.OutcomeSignalBrowserHealthy}
	} else {
		outcome.Signals = []app.OutcomeSignal{app.OutcomeSignalBrowserUnavailable}
	}
	return outcome
}

func browserHealthHealthy(payload map[string]any) bool {
	if value, exists := payload["ok"]; exists {
		return workflowprofile.BoolValue(value)
	}
	return strings.EqualFold(strings.TrimSpace(stringValue(payload["status"])), "ok")
}

func refineFocusOutcome(call app.ToolCall, outcome app.ToolOutcome) app.ToolOutcome {
	if toolCallCompleted(call) {
		outcome.Signals = []app.OutcomeSignal{app.OutcomeSignalFocusCompleted}
		outcome.Refs = browserPageRefs(call.Result, call.ID)
		if len(outcome.Refs) == 0 {
			payload := BrowserOutcomePayload(call.Result)
			pageID := firstNonEmptyString(payload["page_id"], call.Arguments["page_id"])
			if pageID != "" {
				outcome.Refs = []app.ResourceRef{{
					Kind: "browser_page", Ref: pageID, Provenance: call.ID,
					Attributes: browserOutcomeIdentityAttributes(payload, map[string]string{
						"url": workflowprofile.NormalizeBrowserURL(firstNonEmptyString(payload["url"], payload["current_url"])),
					}),
				}}
			}
		}
	}
	return outcome
}

func refineOpenOutcome(call app.ToolCall, outcome app.ToolOutcome) app.ToolOutcome {
	if toolCallCompleted(call) {
		if browserToolOutcomeRequiresAuthBlock(call) {
			outcome.Signals = []app.OutcomeSignal{app.OutcomeSignalAuthenticationRequired}
			return outcome
		}
		outcome.Signals = []app.OutcomeSignal{app.OutcomeSignalOpenCompleted}
		outcome.Refs = browserPageRefs(call.Result, call.ID)
	}
	return outcome
}

func refineCloseOutcome(call app.ToolCall, outcome app.ToolOutcome) app.ToolOutcome {
	if toolCallCompleted(call) {
		outcome.Signals = []app.OutcomeSignal{app.OutcomeSignalCloseCompleted}
	}
	return outcome
}

func refineNavigateOutcome(call app.ToolCall, outcome app.ToolOutcome) app.ToolOutcome {
	if toolCallCompleted(call) {
		if browserToolOutcomeRequiresAuthBlock(call) {
			outcome.Signals = []app.OutcomeSignal{app.OutcomeSignalAuthenticationRequired}
			return outcome
		}
		outcome.Signals = []app.OutcomeSignal{app.OutcomeSignalNavigateCompleted}
		payload := BrowserOutcomePayload(call.Result)
		pageID := firstNonEmptyString(payload["page_id"], call.Arguments["page_id"])
		if pageID != "" {
			outcome.Refs = []app.ResourceRef{{
				Kind: "browser_page", Ref: pageID, Provenance: call.ID,
				Attributes: browserOutcomeIdentityAttributes(payload, map[string]string{
					"url": workflowprofile.NormalizeBrowserURL(firstNonEmptyString(payload["url"])),
				}),
			}}
		}
	}
	return outcome
}

func browserToolOutcomeRequiresAuthBlock(call app.ToolCall) bool {
	assessment := assessBrowserAuthentication(call, browserLoginToolFields(call))
	if assessment.State == browserauth.Challenged {
		return true
	}
	return assessment.State == browserauth.Unknown && slices.Contains(assessment.Signals, "untrusted_auth_text")
}

func refineWaitOutcome(call app.ToolCall, outcome app.ToolOutcome) app.ToolOutcome {
	if toolCallCompleted(call) {
		payload := BrowserOutcomePayload(call.Result)
		if strings.EqualFold(firstNonEmptyString(call.Arguments["mode"]), "stable_state") &&
			strings.EqualFold(firstNonEmptyString(payload["status"]), "stable") {
			outcome.Signals = []app.OutcomeSignal{app.OutcomeSignalTargetSettled}
			if pageID := firstNonEmptyString(payload["page_id"], call.Arguments["page_id"]); pageID != "" {
				outcome.Refs = []app.ResourceRef{{
					Kind:       "browser_page",
					Ref:        pageID,
					Provenance: call.ID,
					Attributes: browserOutcomeIdentityAttributes(payload, map[string]string{
						"url":          workflowprofile.NormalizeBrowserEvidenceURL(firstNonEmptyString(payload["url"])),
						"state_digest": firstNonEmptyString(payload["state_digest"]),
					}),
				}}
			}
		} else {
			outcome.Signals = []app.OutcomeSignal{app.OutcomeSignalWaitCompleted}
		}
	}
	return outcome
}

func refineSnapshotOutcome(call app.ToolCall, outcome app.ToolOutcome) app.ToolOutcome {
	if !toolCallCompleted(call) {
		return outcome
	}
	snapshot, ok := BrowserSnapshotPayload(call.Result)
	if !ok {
		return outcome
	}
	snapshotID := strings.TrimSpace(stringValue(snapshot["snapshot_id"]))
	pageID := strings.TrimSpace(stringValue(snapshot["page_id"]))
	if snapshotID == "" || pageID == "" {
		return outcome
	}
	outcome.Signals = []app.OutcomeSignal{app.OutcomeSignalSnapshotAvailable}
	if workflowprofile.BoolValue(snapshot["truncated"]) {
		outcome.Signals = append(outcome.Signals, app.OutcomeSignalSnapshotTruncated)
	}
	common := map[string]string{
		"page_id": pageID, "digest": strings.TrimSpace(stringValue(snapshot["digest"])),
		"content_digest":       strings.TrimSpace(stringValue(snapshot["content_digest"])),
		"previous_snapshot_id": strings.TrimSpace(stringValue(snapshot["previous_snapshot_id"])),
		"repeated":             strings.TrimSpace(stringValue(snapshot["repeated"])),
	}
	common = browserOutcomeIdentityAttributes(snapshot, common)
	if surfaces := browserSnapshotVisualSurfaces(snapshot); surfaces > 0 {
		common["visual_surfaces"] = strconv.Itoa(surfaces)
	}
	pageAttributes := browserOutcomeIdentityAttributes(snapshot, map[string]string{
		"url": workflowprofile.NormalizeBrowserEvidenceURL(firstNonEmptyString(snapshot["url"])),
	})
	outcome.Refs = append(outcome.Refs,
		app.ResourceRef{Kind: "browser_page", Ref: pageID, Provenance: call.ID, Attributes: pageAttributes},
		app.ResourceRef{Kind: "browser_snapshot", Ref: snapshotID, Provenance: call.ID, Attributes: common},
	)
	for _, raw := range anySlice(firstPresent(snapshot, "controls", "refs")) {
		control, ok := anyMap(raw)
		if !ok {
			continue
		}
		ref := firstNonEmptyString(control["ref"], control["element_ref"])
		if ref == "" {
			continue
		}
		attributes := map[string]string{
			"snapshot_id": snapshotID,
			"page_id":     pageID,
			"short_ref":   firstNonEmptyString(control["short_ref"]),
			"role":        firstNonEmptyString(control["role"]),
			"name":        firstNonEmptyString(control["accessible_name"], control["name"]),
			"container":   firstNonEmptyString(control["container"]),
			"fingerprint": firstNonEmptyString(control["fingerprint"]),
		}
		optionCount := browserControlOptionCount(control)
		attributes["option_count"] = strconv.Itoa(optionCount)
		attributes["accepts"] = strings.Join(toolbrowser.BrowserControlAccepts(attributes["role"], optionCount), ",")
		attributes = browserOutcomeIdentityAttributes(snapshot, attributes)
		outcome.Refs = append(outcome.Refs, app.ResourceRef{Kind: "browser_element", Ref: ref, Provenance: call.ID, Attributes: attributes})
	}
	return outcome
}

func refineClickOutcome(call app.ToolCall, outcome app.ToolOutcome) app.ToolOutcome {
	if !toolCallCompleted(call) {
		switch app.ToolErrorCode(call.ErrorCode) {
		case app.ToolErrorUnsafeClickTarget:
			outcome.Signals = []app.OutcomeSignal{app.OutcomeSignalUnsafeClickTarget}
		case app.ToolErrorSnapshotStale:
			outcome.Signals = []app.OutcomeSignal{app.OutcomeSignalSnapshotStale}
		case app.ToolErrorBrowserInteractionLoop:
			outcome.Signals = []app.OutcomeSignal{app.OutcomeSignalInteractionLoopDetected}
		case app.ToolErrorBrowserActionTargetMismatch:
			outcome = browserActionTargetMismatchOutcome(outcome, call)
		case "":
			// Fallback prose matching for tool calls persisted before
			// ErrorCode existed and for unclassified adapter errors.
			lowerError := strings.ToLower(call.Error)
			if strings.Contains(lowerError, "unsafe click target") {
				outcome.Signals = []app.OutcomeSignal{app.OutcomeSignalUnsafeClickTarget}
			} else if strings.Contains(lowerError, "stale") || strings.Contains(lowerError, "snapshot") {
				outcome.Signals = []app.OutcomeSignal{app.OutcomeSignalSnapshotStale}
			}
		}
		return outcome
	}
	if needsOwner, ok := browserNeedsOwnerOutcome(call, outcome); ok {
		return needsOwner
	}
	payload := BrowserOutcomePayload(call.Result)
	if call.Tool == toolspec.BrowserClickPoint {
		return refineClickPointOutcome(call, outcome, payload)
	}
	ref := firstNonEmptyString(payload["clicked"], call.Arguments["uid"])
	outcome.Signals = []app.OutcomeSignal{app.OutcomeSignalClickCompleted}
	outcome.Refs = []app.ResourceRef{{Kind: "browser_click", Ref: ref, Provenance: call.ID, Attributes: map[string]string{
		"snapshot_id":     firstNonEmptyString(payload["snapshot_id"], call.Arguments["snapshot_id"]),
		"page_id":         firstNonEmptyString(payload["page_id"], call.Arguments["page_id"]),
		"expected_effect": firstNonEmptyString(call.Arguments["expected_effect"]),
	}}}
	return outcome
}

func refineTransitionOutcome(call app.ToolCall, outcome app.ToolOutcome) app.ToolOutcome {
	if !toolCallCompleted(call) {
		outcome.Signals = []app.OutcomeSignal{app.OutcomeSignalInteractionVerificationFailed}
		return outcome
	}
	payload, _ := anyMap(call.Result)
	if strings.TrimSpace(stringValue(payload["status"])) != "validated" || !workflowprofile.BoolValue(payload["state_changed"]) {
		outcome.Signals = []app.OutcomeSignal{app.OutcomeSignalInteractionVerificationFailed}
		return outcome
	}
	outcome.Signals = []app.OutcomeSignal{app.OutcomeSignalTargetValidated}
	outcome.Refs = []app.ResourceRef{{
		Kind: "browser_transition", Ref: call.ID, Provenance: call.ID,
		Attributes: map[string]string{
			"before_snapshot_id": strings.TrimSpace(stringValue(payload["before_snapshot_id"])),
			"after_snapshot_id":  strings.TrimSpace(stringValue(payload["after_snapshot_id"])),
			"after_digest":       strings.TrimSpace(stringValue(payload["after_digest"])),
			"session_generation": browserSessionGenerationString(payload["session_generation"]),
			"state_changed":      strconv.FormatBool(workflowprofile.BoolValue(payload["state_changed"])),
			"settled":            "true",
			"route_consistent":   "true",
			"same_session":       "true",
		},
	}}
	return outcome
}

func refineGoalOutcome(call app.ToolCall, outcome app.ToolOutcome) app.ToolOutcome {
	if !toolCallCompleted(call) {
		outcome.Signals = []app.OutcomeSignal{app.OutcomeSignalInteractionVerificationFailed}
		return outcome
	}
	payload, _ := anyMap(call.Result)
	status := strings.TrimSpace(stringValue(payload["status"]))
	code := strings.TrimSpace(stringValue(payload["code"]))
	switch {
	case status == "succeeded" && workflowprofile.BoolValue(payload["goal_satisfied"]):
		outcome.Signals = []app.OutcomeSignal{app.OutcomeSignalInteractionGoalSatisfied}
	case status == "progress":
		outcome.Signals = []app.OutcomeSignal{app.OutcomeSignalInteractionProgress}
	case code == "interaction_attempt_limit":
		outcome.Signals = []app.OutcomeSignal{app.OutcomeSignalInteractionAttemptLimit}
	default:
		outcome.Signals = []app.OutcomeSignal{app.OutcomeSignalInteractionVerificationFailed}
	}
	evidenceRefs := workflowprofile.StringSliceValue(payload["evidence_refs"])
	outcome.Refs = []app.ResourceRef{{
		Kind: "browser_goal_assessment", Ref: call.ID, Provenance: call.ID,
		Attributes: map[string]string{
			"status":        status,
			"code":          code,
			"snapshot_id":   strings.TrimSpace(stringValue(payload["snapshot_id"])),
			"evidence_refs": strings.Join(evidenceRefs, ","),
			"reason_code":   strings.TrimSpace(stringValue(payload["reason_code"])),
		},
	}}
	return outcome
}

func browserOutcomePages(value any) []any {
	outer, _ := anyMap(value)
	if pages := anySlice(outer["pages"]); len(pages) > 0 {
		return pages
	}
	return anySlice(BrowserOutcomePayload(value)["pages"])
}

func browserPageRefs(value any, provenance string) []app.ResourceRef {
	refs := []app.ResourceRef{}
	for _, raw := range browserOutcomePages(value) {
		page, ok := anyMap(raw)
		if !ok || !workflowprofile.BoolValue(page["selected"]) {
			continue
		}
		pageID := firstNonEmptyString(page["page_id"])
		if pageID != "" {
			refs = append(refs, app.ResourceRef{
				Kind:       "browser_page",
				Ref:        pageID,
				Provenance: provenance,
				Attributes: browserOutcomeIdentityAttributes(page, map[string]string{
					"url": workflowprofile.NormalizeBrowserURL(firstNonEmptyString(page["url"])),
				}),
			})
		}
	}
	return refs
}

func browserOutcomeIdentityAttributes(payload map[string]any, attributes map[string]string) map[string]string {
	if attributes == nil {
		attributes = map[string]string{}
	}
	if generation := browserSessionGenerationString(payload["session_generation"]); generation != "" {
		attributes["session_generation"] = generation
	}
	for _, key := range []string{
		"provider_session_ref", "presentation", "page_generation",
		"owner_id", "profile_id", "browser_profile_id",
	} {
		if value := firstNonEmptyString(payload[key]); value != "" {
			attributes[key] = value
		}
	}
	if attributes["profile_id"] == "" {
		attributes["profile_id"] = attributes["browser_profile_id"]
	}
	delete(attributes, "browser_profile_id")
	return attributes
}

// browserSessionGenerationString is a browser session generation as an
// exact positive integer string, or "".
func browserSessionGenerationString(value any) string {
	const maxExactJSONInteger = uint64(1<<53 - 1)
	var candidate string
	switch typed := value.(type) {
	case string:
		candidate = strings.TrimSpace(typed)
	case json.Number:
		candidate = typed.String()
	case uint64:
		if typed <= maxExactJSONInteger {
			return strconv.FormatUint(typed, 10)
		}
		return ""
	case uint:
		if uint64(typed) <= maxExactJSONInteger {
			return strconv.FormatUint(uint64(typed), 10)
		}
		return ""
	case int:
		if typed > 0 && uint64(typed) <= maxExactJSONInteger {
			return strconv.FormatUint(uint64(typed), 10)
		}
		return ""
	case int64:
		if typed > 0 && uint64(typed) <= maxExactJSONInteger {
			return strconv.FormatUint(uint64(typed), 10)
		}
		return ""
	case float64:
		if typed > 0 && typed <= float64(maxExactJSONInteger) && typed == float64(uint64(typed)) {
			return strconv.FormatUint(uint64(typed), 10)
		}
		return ""
	case float32:
		const maxExactFloat32Integer = uint64(1<<24 - 1)
		if typed > 0 && typed <= float32(maxExactFloat32Integer) && typed == float32(uint64(typed)) {
			return strconv.FormatUint(uint64(typed), 10)
		}
		return ""
	default:
		return ""
	}
	if parsed, err := strconv.ParseUint(candidate, 10, 64); err == nil && parsed <= maxExactJSONInteger {
		return strconv.FormatUint(parsed, 10)
	}
	parsed, err := strconv.ParseFloat(candidate, 64)
	if err != nil || parsed <= 0 || parsed > float64(maxExactJSONInteger) || parsed != float64(uint64(parsed)) {
		return ""
	}
	return strconv.FormatUint(uint64(parsed), 10)
}

// refineClickPointOutcome reads a position click of a located point. It
// counts as a click of the step loop; the action is named by what the
// screenshot showed at the point, since no control is there.
func refineClickPointOutcome(call app.ToolCall, outcome app.ToolOutcome, payload map[string]any) app.ToolOutcome {
	if payload["clicked_point"] != true {
		return outcome
	}
	snapshotID := firstNonEmptyString(payload["snapshot_id"], call.Arguments["snapshot_id"])
	point, _ := anyMap(payload["point"])
	outcome.Signals = []app.OutcomeSignal{app.OutcomeSignalClickCompleted}
	outcome.Refs = []app.ResourceRef{{Kind: "browser_click", Ref: "point:" + snapshotID, Provenance: call.ID, Attributes: map[string]string{
		"snapshot_id": snapshotID,
		"page_id":     firstNonEmptyString(payload["page_id"], call.Arguments["page_id"]),
		"operation":   "click_point",
		"canvas":      firstNonEmptyString(point["canvas"]),
	}}}
	return outcome
}

// refineVisualLocateOutcome reads browser.visual_locate: a point on a
// snapshot control, a point no control covers, or a target the screenshot
// does not show. The located point stays on its snapshot.
func refineVisualLocateOutcome(call app.ToolCall, outcome app.ToolOutcome) app.ToolOutcome {
	if !toolCallCompleted(call) {
		switch app.ToolErrorCode(call.ErrorCode) {
		case app.ToolErrorSnapshotStale, app.ToolErrorVisualEvidenceStale:
			outcome.Signals = []app.OutcomeSignal{app.OutcomeSignalSnapshotStale}
		}
		return outcome
	}
	if needsOwner, ok := browserNeedsOwnerOutcome(call, outcome); ok {
		return needsOwner
	}
	payload, _ := anyMap(call.Result)
	attributes := map[string]string{
		"status": firstNonEmptyString(payload["status"]), "target": firstNonEmptyString(payload["target"]),
		"label": firstNonEmptyString(payload["label"]), "snapshot_id": firstNonEmptyString(payload["snapshot_id"]),
		"hit_ref": firstNonEmptyString(payload["hit_ref"]),
	}
	outcome.Refs = []app.ResourceRef{{Kind: "browser_visual_point", Ref: call.ID, Provenance: call.ID, Attributes: attributes}}
	switch {
	case attributes["status"] == "located" && attributes["hit_ref"] != "":
		outcome.Signals = []app.OutcomeSignal{app.OutcomeSignalVisualTargetOnControl}
	case attributes["status"] == "located":
		outcome.Signals = []app.OutcomeSignal{app.OutcomeSignalVisualTargetLocated}
	case attributes["status"] == "not_found":
		outcome.Signals = []app.OutcomeSignal{app.OutcomeSignalVisualTargetMissing}
	}
	return outcome
}

// refineLoopEndOutcome reads browser.finish and browser.request_user, the
// two ends of a browser.interaction step.
func refineLoopEndOutcome(call app.ToolCall, outcome app.ToolOutcome) app.ToolOutcome {
	if !toolCallCompleted(call) {
		if app.ToolErrorCode(call.ErrorCode) == app.ToolErrorSnapshotStale {
			outcome.Signals = []app.OutcomeSignal{app.OutcomeSignalSnapshotStale}
		}
		return outcome
	}
	if needsOwner, ok := browserNeedsOwnerOutcome(call, outcome); ok {
		return needsOwner
	}
	payload, _ := anyMap(call.Result)
	if strings.TrimSpace(stringValue(payload["status"])) != "finished" {
		return outcome
	}
	outcome.Signals = []app.OutcomeSignal{app.OutcomeSignalInteractionGoalSatisfied}
	outcome.Refs = []app.ResourceRef{{
		Kind: "browser_goal_assessment", Ref: call.ID, Provenance: call.ID,
		Attributes: map[string]string{
			"status": "succeeded", "code": "ok", "reason_code": "loop_finished",
			"snapshot_id": strings.TrimSpace(stringValue(payload["snapshot_id"])),
		},
	}}
	return outcome
}

// browserNeedsOwnerOutcome reads a completed browser call that hands the
// next step to the owner: browser.request_user, or an action a Runtime
// guard kept from the page.
func browserNeedsOwnerOutcome(call app.ToolCall, outcome app.ToolOutcome) (app.ToolOutcome, bool) {
	payload := browserNeedsOwnerPayload(call)
	if payload == nil {
		return outcome, false
	}
	outcome.Signals = []app.OutcomeSignal{app.OutcomeSignalInteractionNeedsOwner}
	outcome.Retryable = false
	outcome.Refs = []app.ResourceRef{{
		Kind: "browser_owner_request", Ref: call.ID, Provenance: call.ID,
		Attributes: map[string]string{
			"reason":      strings.TrimSpace(stringValue(payload["reason"])),
			"control":     strings.TrimSpace(stringValue(payload["control"])),
			"snapshot_id": strings.TrimSpace(stringValue(payload["snapshot_id"])),
			"page_id":     strings.TrimSpace(stringValue(payload["page_id"])),
		},
	}}
	return outcome, true
}

// browserNeedsOwnerPayload is the owner request a completed browser call
// carries, nil when it carries none.
func browserNeedsOwnerPayload(call app.ToolCall) map[string]any {
	if !toolCallCompleted(call) {
		return nil
	}
	// browser.request_user returns the request itself; a guarded page
	// action returns it as the output of its result envelope.
	payload, ok := anyMap(call.Result)
	for depth := 0; ok && depth < 3; depth++ {
		if strings.TrimSpace(stringValue(payload["status"])) == toolbrowser.BrowserNeedsOwnerStatus {
			return payload
		}
		payload, ok = anyMap(payload["output"])
	}
	return nil
}

// browserSnapshotVisualSurfaces counts what a snapshot cannot name: page areas
// the Controller reports (a canvas, an embedded object) and widgets (a
// button, a link, a tab, an image, ...) without an accessible name. Only a
// snapshot taken with control boxes reports either, so other snapshots count
// none.
func browserSnapshotVisualSurfaces(snapshot map[string]any) int {
	if strings.TrimSpace(stringValue(snapshot["control_boxes"])) == "" {
		return 0
	}
	count := len(anySlice(snapshot["visual_surfaces"]))
	for _, raw := range anySlice(firstPresent(snapshot, "controls", "refs")) {
		control, ok := anyMap(raw)
		if !ok {
			continue
		}
		role := strings.ToLower(firstNonEmptyString(control["role"]))
		if browserUnnamedWidgetRoles[role] && firstNonEmptyString(control["accessible_name"], control["name"]) == "" {
			count++
		}
	}
	return count
}

// browserUnnamedWidgetRoles are the roles whose control is a target in its
// own right, so a missing name leaves the target unnamed; containers and text
// (generic, group, heading, status, ...) are excluded.
var browserUnnamedWidgetRoles = map[string]bool{
	"button": true, "link": true, "menuitem": true, "menuitemcheckbox": true, "menuitemradio": true,
	"tab": true, "checkbox": true, "radio": true, "switch": true, "option": true, "treeitem": true,
	"slider": true, "img": true, "image": true,
}
