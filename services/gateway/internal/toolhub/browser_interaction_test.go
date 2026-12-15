package toolhub

import (
	"context"
	"testing"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/browserautomation"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/config"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
	toolbrowser "github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub/browser"
)

func TestBrowserInteractionClickHandsUnsafeControlToOwner(t *testing.T) {
	st, hub := newBrowserVerificationHub()
	testSaveRun(st, app.AgentRun{
		ID: "run", SessionID: "session", StartedAt: browserVerificationCallTime(1),
		Workflow: &app.WorkflowState{Plan: app.WorkflowPlan{ProfileID: app.WorkflowBrowserInteraction}},
	})

	ref := browserVerificationRef(1)
	call := browserVerificationSnapshotCall("session", "run", 1, "", "state", "state", ref)
	result := call.Result.(browserautomation.Result)
	payload := result.Output.(map[string]any)["snapshot"].(map[string]any)
	payload["controls"] = []any{map[string]any{"ref": ref, "role": "button", "accessible_name": "Delete account"}}
	call.Result = result
	testSaveToolCall(st, call)

	executed, err := hub.Execute(context.Background(), "browser.click", map[string]any{
		"page_id": "page_1", "snapshot_id": "snapshot_1", "uid": ref,
	}, "session", "run")
	envelope, _ := executed.Output.(map[string]any)
	output, _ := envelope["output"].(map[string]any)
	if err != nil || output["status"] != toolbrowser.BrowserNeedsOwnerStatus || output["reason"] != app.BrowserHandoffReasonIrreversibleAction {
		t.Fatalf("a click that cannot be undone must go to the owner without reaching the page: err=%v output=%#v", err, executed.Output)
	}
}

func newBrowserVerificationHub() (*store.MemoryStore, *ToolHub) {
	cfg := config.Default()
	cfg.Tools.BrowserAutomation.Enabled = true
	st := store.NewMemoryStore()
	return st, New(cfg, st)
}

func browserVerificationSnapshotCall(sessionID, runID string, number int, previousID, digest, contentDigest, ref string) app.ToolCall {
	controls := []any{}
	if ref != "" {
		controls = append(controls, map[string]any{"ref": ref, "role": "button", "accessible_name": "Next"})
	}
	snapshotID := browserVerificationSnapshotID(number)
	return app.ToolCall{
		ID: "call_" + snapshotID, SessionID: sessionID, RunID: runID, Tool: "browser.snapshot", Status: app.ToolCallStatusCompleted,
		StartedAt: browserVerificationCallTime(number * 2),
		Result: browserautomation.Result{Output: map[string]any{"snapshot": map[string]any{
			"snapshot_id": snapshotID, "previous_snapshot_id": previousID, "page_id": "page_1",
			"digest": digest, "content_digest": contentDigest, "session_generation": uint64(7), "controls": controls,
		}}},
	}
}

func browserVerificationCallTime(order int) time.Time {
	return time.Unix(0, int64(order)*int64(time.Microsecond)).UTC()
}

func browserVerificationSnapshotID(number int) string {
	return "snapshot_" + browserAutomationStringValue(number)
}

func browserVerificationRef(snapshotNumber int) string {
	return browserVerificationSnapshotID(snapshotNumber) + ":e1:0123456789abcdef"
}
