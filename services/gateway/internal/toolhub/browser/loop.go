package browser

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/browsercontrol"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub/core"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolspec"
)

// The browser.interaction step loop (revision 5) ends with browser.finish or
// hands the next step to the owner with browser.request_user. Runtime turns
// a guard hit on an action into the same owner request: the action never
// reaches the page, and the run waits in the approval box instead of
// failing.

// BrowserNeedsOwnerStatus is the status of a result that hands the next
// step to the owner.
const BrowserNeedsOwnerStatus = "needs_owner"

func browserRequestUserReasons() []any {
	out := []any{}
	for _, reason := range app.BrowserHandoffReasons() {
		out = append(out, reason)
	}
	return out
}

// browserLoopRun reports a run of the browser.interaction step loop.
func browserLoopRun(run app.AgentRun) bool {
	return run.Workflow != nil && run.Workflow.Plan.ProfileID == app.WorkflowBrowserInteraction
}

// browserHandoffRun reports a run of a browser Workflow, whose owner steps
// and takeovers wait in the approval box.
func browserHandoffRun(run app.AgentRun) bool {
	if run.Workflow == nil {
		return false
	}
	switch run.Workflow.Plan.ProfileID {
	case app.WorkflowBrowserInteraction, app.WorkflowBrowserAutomation, app.WorkflowBrowserPageRead:
		return true
	}
	return false
}

func (h hub) finishBrowserInteraction(ctx context.Context, args map[string]any, sessionID, runID string) (core.Result, error) {
	snapshot, err := h.latestLoopSnapshot(ctx, args, sessionID, runID)
	if err != nil {
		return core.Result{}, err
	}
	output := map[string]any{
		"schema_version": 1, "status": "finished", "snapshot_id": snapshot.SnapshotID,
		"page_id": snapshot.PageID, "url": snapshot.URL, "session_generation": snapshot.Generation,
	}
	if answer := boundedBrowserVisualText(browserAutomationStringValue(args["answer"]), browserFinishAnswerMaxRunes); answer != "" {
		if refs, ok := browserFinishEvidence(snapshot, args["evidence_refs"]); ok {
			output["answer"], output["answer_status"], output["evidence_refs"] = answer, "grounded", refs
		} else {
			// An answer that cites no control of the latest snapshot with
			// text is not shown; the run still ends on the page.
			output["answer_status"] = "ungrounded"
		}
	}
	return core.Result{Output: output}, nil
}

// browserFinishAnswerMaxRunes bounds the answer a finishing step reads off
// the page.
const browserFinishAnswerMaxRunes = 600

// browserFinishEvidence resolves the cited refs (short or full) against the
// latest snapshot. Every cited ref must be one of its controls, and at least
// one of them must show text, so an answer always points at page content.
func browserFinishEvidence(snapshot browserSnapshotRecord, raw any) ([]string, bool) {
	full := map[string]string{}
	for ref, short := range snapshot.ShortRefs {
		full[ref] = ref
		if short != "" {
			full[short] = ref
		}
	}
	refs, withText := []string{}, false
	for _, value := range browserInteractionSlice(raw) {
		ref, ok := full[strings.TrimSpace(browserAutomationStringValue(value))]
		if !ok {
			return nil, false
		}
		if !slices.Contains(refs, ref) {
			refs = append(refs, ref)
		}
		withText = withText || strings.TrimSpace(snapshot.Labels[ref]) != "" || len(snapshot.Values[ref]) > 0
	}
	return refs, len(refs) > 0 && withText
}

func (h hub) requestBrowserOwner(ctx context.Context, args map[string]any, sessionID, runID string) (core.Result, error) {
	reason := strings.TrimSpace(browserAutomationStringValue(args["reason"]))
	known := false
	for _, candidate := range app.BrowserHandoffReasons() {
		known = known || candidate == reason
	}
	if !known {
		return core.Result{}, errors.New("browser.request_user reason is unsupported")
	}
	snapshot, err := h.latestLoopSnapshot(ctx, args, sessionID, runID)
	if err != nil {
		return core.Result{}, err
	}
	calls, err := h.Repository().ListToolCalls(ctx, sessionID)
	if err != nil {
		return core.Result{}, errors.New("browser interaction evidence is unavailable")
	}
	return core.Result{Output: browserNeedsOwnerOutput(calls, snapshot, reason, "", strings.TrimSpace(browserAutomationStringValue(args["message"])))}, nil
}

// latestLoopSnapshot is the snapshot a loop end names, which must be the
// run's latest one.
func (h hub) latestLoopSnapshot(ctx context.Context, args map[string]any, sessionID, runID string) (browserSnapshotRecord, error) {
	run, ok, err := h.Repository().GetRun(ctx, runID)
	if err != nil || !ok || run.SessionID != sessionID || !browserLoopRun(run) {
		return browserSnapshotRecord{}, errors.New("the browser step loop is available only inside browser.interaction")
	}
	calls, err := h.Repository().ListToolCalls(ctx, sessionID)
	if err != nil {
		return browserSnapshotRecord{}, errors.New("browser interaction evidence is unavailable")
	}
	snapshotID := strings.TrimSpace(browserAutomationStringValue(args["snapshot_id"]))
	latest, found := latestBrowserSnapshotRecord(calls, runID)
	if !found || latest.SnapshotID != snapshotID {
		return browserSnapshotRecord{}, &app.CodedToolError{Code: app.ToolErrorSnapshotStale, Err: errors.New("the browser step loop must end on the latest page snapshot")}
	}
	return latest, nil
}

// browserNeedsOwnerOutput is the result that hands the next step to the
// owner on snapshot: the page, the reason, the control the step concerns
// (its accessible name; never a value) and the identity the handoff needs.
func browserNeedsOwnerOutput(calls []app.ToolCall, snapshot browserSnapshotRecord, reason, control, message string) map[string]any {
	output := map[string]any{
		"schema_version": 1, "status": BrowserNeedsOwnerStatus, "reason": reason,
		"message": message, "control": control, "snapshot_id": snapshot.SnapshotID,
		"page_id": snapshot.PageID, "url": snapshot.URL, "session_generation": snapshot.Generation,
	}
	if snapshot.CallID != "" {
		for _, call := range calls {
			if call.ID != snapshot.CallID {
				continue
			}
			for _, key := range []string{"owner_id", "browser_profile_id"} {
				if value := browserLoopIdentityValue(call, key); value != "" {
					output[key] = value
				}
			}
			// A snapshot names its profile as profile_id.
			if output["browser_profile_id"] == nil {
				if value := browserLoopIdentityValue(call, "profile_id"); value != "" {
					output["browser_profile_id"] = value
				}
			}
		}
	}
	return output
}

func browserLoopIdentityValue(call app.ToolCall, key string) string {
	if value := strings.TrimSpace(browserAutomationStringValue(call.Arguments[key])); value != "" {
		return value
	}
	result, ok := browserInteractionMap(call.Result)
	for depth := 0; ok && depth < 3; depth++ {
		if value := strings.TrimSpace(browserAutomationStringValue(result[key])); value != "" {
			return value
		}
		if snapshot, found := browserInteractionMap(result["snapshot"]); found {
			if value := strings.TrimSpace(browserAutomationStringValue(snapshot[key])); value != "" {
				return value
			}
		}
		result, ok = browserInteractionMap(result["output"])
	}
	return ""
}

// browserLoopNeedsOwner is the owner request that replaces a guarded page
// action in the step loop. It keeps the page action's result envelope, with
// the owner request as its output, and never touches the page.
func browserLoopNeedsOwner(tool string, calls []app.ToolCall, snapshot browserSnapshotRecord, reason, control string) core.Result {
	return core.Result{Output: map[string]any{
		"tool": tool, "raw_tool": "", "provider": "runtime", "untrusted": false,
		"output": browserNeedsOwnerOutput(calls, snapshot, reason, control, ""),
	}}
}

// ownerTakeoverAware lets a browser tool of a browser Workflow report the
// owner's takeover as an owner request. The browser's control swap button
// gives the page to the owner: the host refuses the run's next command
// before it reaches the page, and the run waits in the same approval box an
// owner step uses until the owner hands control back.
func ownerTakeoverAware(run core.Executor) core.Executor {
	if run == nil {
		return nil
	}
	return func(host core.Host, ctx context.Context, name string, args map[string]any, sessionID, runID string) (core.Result, error) {
		result, err := run(host, ctx, name, args, sessionID, runID)
		if browsercontrol.ErrorCode(err) != browsercontrol.CodeOwnerControl {
			return result, err
		}
		if taken, ok := hubOf(host).browserOwnerTakeover(ctx, name, args, sessionID, runID); ok {
			return taken, nil
		}
		return result, err
	}
}

// browserOwnerTakeover is the owner request of a browser Workflow run whose
// page the owner took: it names the run's latest snapshot page, else the
// page the refused command targeted, else the page the run last opened.
func (h hub) browserOwnerTakeover(ctx context.Context, tool string, args map[string]any, sessionID, runID string) (core.Result, bool) {
	run, ok, err := h.Repository().GetRun(ctx, runID)
	if err != nil || !ok || run.SessionID != sessionID || !browserHandoffRun(run) {
		return core.Result{}, false
	}
	calls, err := h.Repository().ListToolCalls(ctx, sessionID)
	if err != nil {
		return core.Result{}, false
	}
	snapshot, found := latestBrowserSnapshotRecord(calls, runID)
	if !found {
		snapshot = browserSnapshotRecord{
			PageID: strings.TrimSpace(browserAutomationStringValue(args["page_id"])),
			URL:    strings.TrimSpace(browserAutomationStringValue(args["url"])),
		}
	}
	if snapshot.URL == "" {
		snapshot.PageID, snapshot.URL = latestBrowserRunPage(calls, runID)
	}
	if snapshot.URL == "" {
		return core.Result{}, false
	}
	return browserLoopNeedsOwner(tool, calls, snapshot, app.BrowserHandoffReasonOwnerTakeover, ""), true
}

// latestBrowserRunPage is the page the run's latest completed open, focus or
// navigation reached.
func latestBrowserRunPage(calls []app.ToolCall, runID string) (string, string) {
	for index := len(calls) - 1; index >= 0; index-- {
		call := calls[index]
		if call.RunID != runID || call.Status != app.ToolCallStatusCompleted {
			continue
		}
		switch call.Tool {
		case toolspec.BrowserOpen, toolspec.BrowserFocus, toolspec.BrowserNavigate:
		default:
			continue
		}
		output, ok := call.Result.(map[string]any)
		if !ok {
			continue
		}
		if nested, ok := output["output"].(map[string]any); ok {
			output = nested
		}
		candidates := []map[string]any{output}
		if pages, ok := output["pages"].([]any); ok {
			for _, page := range pages {
				if page, ok := page.(map[string]any); ok && page["selected"] == true {
					candidates = append([]map[string]any{page}, candidates...)
				}
			}
		}
		for _, page := range candidates {
			if url := strings.TrimSpace(browserAutomationStringValue(firstPresent(page, "final_url", "url"))); url != "" {
				return strings.TrimSpace(browserAutomationStringValue(page["page_id"])), url
			}
		}
	}
	return "", ""
}

func firstPresent(values map[string]any, keys ...string) any {
	for _, key := range keys {
		if value, ok := values[key]; ok && value != nil && browserAutomationStringValue(value) != "" {
			return value
		}
	}
	return nil
}
