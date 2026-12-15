package browser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub/core"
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
	// Boxes holds each control's box in viewport CSS pixels when the
	// snapshot was taken with boxes (x, y, width, height).
	Boxes map[string][4]float64
}

func (h hub) clickBrowserInteraction(ctx context.Context, args map[string]any, sessionID, runID string) (core.Result, error) {
	run, ok, err := h.Repository().GetRun(ctx, runID)
	if err != nil {
		return core.Result{}, errors.New("browser interaction workflow state is unavailable")
	}
	if ok && browserLoopRun(run) {
		snapshotID := strings.TrimSpace(browserAutomationStringValue(args["snapshot_id"]))
		elementRef := strings.TrimSpace(browserAutomationStringValue(args["uid"]))
		calls, err := h.Repository().ListToolCalls(ctx, sessionID)
		if err != nil {
			return core.Result{}, errors.New("browser interaction evidence is unavailable")
		}
		if snapshot, found := findBrowserSnapshotRecord(calls, runID, snapshotID); found {
			if label := strings.TrimSpace(snapshot.Labels[elementRef]); unsafeBrowserInteractionLabel(label) {
				// The step loop hands a click that cannot be undone to the
				// owner instead of failing the run.
				return browserLoopNeedsOwner("browser.click", calls, snapshot, app.BrowserHandoffReasonIrreversibleAction, label), nil
			}
		}
	}
	return h.browserAutomationTool(ctx, "browser.click", args, sessionID)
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
			Boxes:              map[string][4]float64{},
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
				if box, ok := browserControlBox(control["box"]); ok {
					record.Boxes[ref] = box
				}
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
func browserInteractionToolCallCompleted(call app.ToolCall) bool {
	return call.Status.Completed()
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
