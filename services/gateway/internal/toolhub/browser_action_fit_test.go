package toolhub

import (
	"strings"
	"testing"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/browserautomation"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/config"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
)

func TestBrowserControlAcceptsFollowsRoleAndOptionList(t *testing.T) {
	for _, test := range []struct {
		role    string
		options int
		want    string
	}{
		{"textbox", 0, "type,click"},
		{"searchbox", 0, "type,click"},
		{"combobox", 0, "type,click"},    // editable autocomplete field
		{"combobox", 12, "select,click"}, // native <select>
		{"listbox", 3, "select,click"},
		{"listbox", 0, "click"},
		{"button", 0, "click"},
		{"link", 0, "click"},
	} {
		if got := strings.Join(BrowserControlAccepts(test.role, test.options), ","); got != test.want {
			t.Fatalf("%s with %d options accepts %q, want %q", test.role, test.options, got, test.want)
		}
	}
}

// 2026-12-09 Mac retest: on wikipedia the action step typed into
// <select id="searchLanguage"> (a combobox with options) and the fill failed
// in the browser. The merged interaction now refuses it before dispatch with
// a correctable code that names what the control accepts.
func TestMergedInteractionRefusesTypingIntoOptionListBeforeDispatch(t *testing.T) {
	st, hub, adapter := newMergedBrowserActionHub(t, "https://www.wikipedia.org/", "在搜索框输入 SparkClaw")
	ref := "snapshot_1:e57:0123456789abcdef"
	seedMergedBrowserSnapshot(st, "snapshot_1", "https://www.wikipedia.org/", []any{map[string]any{
		"ref": ref, "short_ref": "e57", "role": "combobox", "accessible_name": "Search language", "container": "search",
		"options": []any{map[string]any{"name": "English", "selected": true}, map[string]any{"name": "Deutsch"}},
	}})
	_, err := hub.Execute(t.Context(), "browser.type", browserFormDraftArgs(ref, "text", "SparkClaw"), "session", "run")
	if app.ToolErrorCodeFrom(err) != app.ToolErrorBrowserActionTargetMismatch || adapter.calls != 0 {
		t.Fatalf("typing into an option list was not refused before dispatch: err=%v calls=%d", err, adapter.calls)
	}
	if !strings.Contains(err.Error(), "e57") || !strings.Contains(err.Error(), "accepts only select, click") {
		t.Fatalf("refusal does not tell the model how to correct it: %v", err)
	}

	textbox := "snapshot_1:e1:0123456789abcdef"
	seedMergedBrowserSnapshot(st, "snapshot_1", "https://www.wikipedia.org/", []any{map[string]any{
		"ref": textbox, "short_ref": "e1", "role": "textbox", "accessible_name": "Search Wikipedia", "container": "search",
	}})
	_, err = hub.Execute(t.Context(), "browser.select", browserFormDraftArgs(textbox, "value", "SparkClaw"), "session", "run")
	if app.ToolErrorCodeFrom(err) != app.ToolErrorBrowserActionTargetMismatch || adapter.calls != 0 {
		t.Fatalf("selecting in a text field was not refused before dispatch: err=%v calls=%d", err, adapter.calls)
	}
	if _, err := hub.Execute(t.Context(), "browser.type", browserFormDraftArgs(textbox, "text", "SparkClaw"), "session", "run"); err != nil || adapter.calls != 1 {
		t.Fatalf("typing into the text field must reach the browser: err=%v calls=%d", err, adapter.calls)
	}
}

// 2026-12-09 Mac retest: on python.org the click on the search field was
// validated, then the model clicked it again and the run ended as a loop.
// For a text field the second click is now a correctable refusal pointing
// at browser.type; other controls still end as a loop.
func TestMergedInteractionRepeatedFieldClickIsCorrectable(t *testing.T) {
	for _, test := range []struct {
		role string
		want app.ToolErrorCode
	}{
		{"searchbox", app.ToolErrorBrowserActionTargetMismatch},
		{"textbox", app.ToolErrorBrowserActionTargetMismatch},
		{"button", app.ToolErrorBrowserInteractionLoop},
	} {
		t.Run(test.role, func(t *testing.T) {
			st, hub := newBrowserVerificationHub()
			testSaveRun(st, app.AgentRun{
				ID: "run", SessionID: "session", StartedAt: browserVerificationCallTime(1),
				Workflow: &app.WorkflowState{Plan: app.WorkflowPlan{ProfileID: app.WorkflowBrowserInteraction, ProfileRevision: app.BrowserWorkflowRevision4}},
			})
			snapshot := func(number int, previous, digest string) app.ToolCall {
				call := browserVerificationSnapshotCall("session", "run", number, previous, digest, digest, browserVerificationRef(number))
				result := call.Result.(browserautomation.Result)
				control := result.Output.(map[string]any)["snapshot"].(map[string]any)["controls"].([]any)[0].(map[string]any)
				control["role"], control["accessible_name"], control["short_ref"] = test.role, "Search", "e22"
				return call
			}
			testSaveToolCall(st, snapshot(1, "", "before"))
			testSaveToolCall(st, app.ToolCall{
				ID: "click_1", SessionID: "session", RunID: "run", Tool: "browser.click", Status: app.ToolCallStatusCompleted,
				Arguments: map[string]any{"snapshot_id": "snapshot_1", "uid": browserVerificationRef(1), "page_id": "page_1"},
				Result:    browserautomation.Result{Output: map[string]any{"snapshot_id": "snapshot_1", "clicked": browserVerificationRef(1), "page_id": "page_1"}},
				StartedAt: browserVerificationCallTime(3),
			})
			testSaveToolCall(st, snapshot(2, "snapshot_1", "after"))
			validation, err := hub.Execute(t.Context(), "browser.validate_transition", map[string]any{
				"before_snapshot_id": "snapshot_1", "after_snapshot_id": "snapshot_2", "element_ref": browserVerificationRef(1),
			}, "session", "run")
			if err != nil {
				t.Fatal(err)
			}
			testSaveToolCall(st, app.ToolCall{
				ID: "validate_1", SessionID: "session", RunID: "run", Tool: "browser.validate_transition", Status: app.ToolCallStatusCompleted,
				Result: validation.Output, StartedAt: browserVerificationCallTime(10),
			})
			_, err = hub.Execute(t.Context(), "browser.click", map[string]any{
				"page_id": "page_1", "snapshot_id": "snapshot_2", "uid": browserVerificationRef(2),
			}, "session", "run")
			if code := app.ToolErrorCodeFrom(err); code != test.want {
				t.Fatalf("second click on a validated %s: code=%q err=%v", test.role, code, err)
			}
			if test.want == app.ToolErrorBrowserActionTargetMismatch && !strings.Contains(err.Error(), "browser.type") {
				t.Fatalf("refusal must point at browser.type: %v", err)
			}
		})
	}
}

// After a validated click follows a link to another site, typing on that
// site is the owner's progress, not a stale target.
func TestMergedInteractionTypesOnSiteReachedByValidatedAction(t *testing.T) {
	st, hub, adapter := newMergedBrowserActionHub(t, "https://example.org/", "点击 More information，然后在搜索框输入 domains")
	ref := "snapshot_1:e3:0123456789abcdef"
	seedMergedBrowserSnapshot(st, "snapshot_1", "https://www.iana.org/help/example-domains", []any{map[string]any{
		"ref": ref, "short_ref": "e3", "role": "searchbox", "accessible_name": "Search", "container": "header",
	}})
	if _, err := hub.Execute(t.Context(), "browser.type", browserFormDraftArgs(ref, "text", "domains"), "session", "run"); app.ToolErrorCodeFrom(err) != app.ToolErrorDraftActionStale || adapter.calls != 0 {
		t.Fatalf("without a validated action another site must stay stale: err=%v calls=%d", err, adapter.calls)
	}
	run, _, _ := st.GetRun(t.Context(), "run")
	run.Workflow.Browser.Actions = []app.BrowserActionRecord{{Operation: "click", Validated: true, RouteOrigin: "https://www.iana.org"}}
	testSaveRun(st, run)
	if _, err := hub.Execute(t.Context(), "browser.type", browserFormDraftArgs(ref, "text", "domains"), "session", "run"); err != nil || adapter.calls != 1 {
		t.Fatalf("typing on the validated action's site was refused: err=%v calls=%d", err, adapter.calls)
	}
}

func newMergedBrowserActionHub(t *testing.T, targetURL, ownerRequest string) (*store.MemoryStore, *ToolHub, *recordingBrowserDraftAdapter) {
	t.Helper()
	cfg := config.Default()
	cfg.Tools.BrowserAutomation.Enabled = true
	st := store.NewMemoryStore()
	testSaveRun(st, app.AgentRun{
		ID: "run", SessionID: "session", StartedAt: time.Now().UTC(),
		Workflow: &app.WorkflowState{
			Plan:  app.WorkflowPlan{ProfileID: app.WorkflowBrowserInteraction, ProfileRevision: app.BrowserWorkflowRevision4},
			Route: app.RouteDecision{Slots: app.RouteSlots{Query: ownerRequest}},
			Browser: &app.BrowserWorkflowState{Target: app.BrowserTargetDescriptor{
				TargetKind: app.BrowserTargetExplicitURL, CanonicalURL: targetURL,
			}},
		},
	})
	adapter := &recordingBrowserDraftAdapter{}
	hub := New(cfg, st).WithBrowserAutomationAdapter(adapter)
	t.Cleanup(func() { _ = hub.Close() })
	return st, hub, adapter
}

func seedMergedBrowserSnapshot(st *store.MemoryStore, snapshotID, pageURL string, controls []any) {
	testSaveToolCall(st, app.ToolCall{
		ID: app.NewID("snapshot_call"), SessionID: "session", RunID: "run",
		Tool: "browser.snapshot", Status: app.ToolCallStatusCompleted, StartedAt: time.Now().UTC(),
		Result: browserautomation.Result{Output: map[string]any{"snapshot": map[string]any{
			"snapshot_id": snapshotID, "page_id": "page_1", "url": pageURL,
			"digest": "digest-" + snapshotID, "content_digest": "content-" + snapshotID,
			"session_generation": uint64(7), "page_generation": uint64(9), "controls": controls,
		}}},
	})
}
