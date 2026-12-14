package browser

import (
	"context"
	"errors"
	"strings"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub/core"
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
	return run.Workflow != nil && run.Workflow.Plan.ProfileID == app.WorkflowBrowserInteraction &&
		run.Workflow.Plan.ProfileRevision >= app.BrowserWorkflowRevision5
}

func (h hub) finishBrowserInteraction(ctx context.Context, args map[string]any, sessionID, runID string) (core.Result, error) {
	snapshot, err := h.latestLoopSnapshot(ctx, args, sessionID, runID)
	if err != nil {
		return core.Result{}, err
	}
	return core.Result{Output: map[string]any{
		"schema_version": 1, "status": "finished", "snapshot_id": snapshot.SnapshotID,
		"page_id": snapshot.PageID, "url": snapshot.URL, "session_generation": snapshot.Generation,
	}}, nil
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
