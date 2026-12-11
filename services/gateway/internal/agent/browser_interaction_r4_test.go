package agent

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	browserworkflow "github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/browser"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/browserautomation"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/storetest"
)

// fakeFormBrowserAdapter is one ordinary form page: a name field and a Next
// button. A fill shows its value on the next snapshot and advances the page
// generation; a click replaces Next with Done.
type fakeFormBrowserAdapter struct {
	snapshots      int
	lastSnapshotID string
	pageGeneration int
	filled         string
	clicked        bool
	actions        []string
	controls       func(a *fakeFormBrowserAdapter, snapshotID string) []any
	// dropValue makes the page ignore fills, so the fresh snapshot never
	// shows the requested value.
	dropValue bool
}

const fakeFormURL = "https://example.com/form"

func (a *fakeFormBrowserAdapter) Health(context.Context, map[string]any) (browserautomation.Result, error) {
	return browserautomation.Result{
		Tool: "browser.status",
		Output: map[string]any{
			"ok": true, "status": "ok", "provider": "playwright-extension",
			"visible_environment_ready": true, "session_generation": 1,
		},
		SessionGeneration: 1, Presentation: "hidden", Untrusted: true, Provider: "playwright-extension",
	}, nil
}

func (a *fakeFormBrowserAdapter) Close() error { return nil }

func (a *fakeFormBrowserAdapter) ReadPage(context.Context, string, map[string]any) (browserautomation.PageReadResult, error) {
	return browserautomation.PageReadResult{}, errors.New("browser.read is outside browser.interaction")
}

func (a *fakeFormBrowserAdapter) Call(_ context.Context, tool string, args map[string]any) (browserautomation.Result, error) {
	generation, presentation := fakeBrowserIdentity(args)
	identity := func(result browserautomation.Result) browserautomation.Result {
		result.Tool, result.Arguments, result.Untrusted, result.Provider = tool, args, true, "fake-form-browser"
		result.SessionGeneration, result.Presentation = generation, presentation
		return result
	}
	switch tool {
	case "browser.list_tabs", "browser.focus", "browser.open":
		pages := []any{fakeBrowserPage("page_1", fakeFormURL, args)}
		result := identity(browserautomation.Result{Output: map[string]any{"pages": pages}, Pages: pages, Text: "* page_1: Form (" + fakeFormURL + ")"})
		switch tool {
		case "browser.focus":
			result.RawTool = "select_page"
		case "browser.open":
			result.RawTool = "agent_browser_tab_new"
		}
		return result, nil
	case "browser.wait":
		return identity(browserautomation.Result{
			RawTool: "agent_browser_stable_state",
			Output: map[string]any{
				"status": "stable", "reason_code": "browser_target_settled", "page_id": "page_1", "url": fakeFormURL,
				"state_digest": fmt.Sprintf("stable-%d-%d", generation, a.pageGeneration), "state_changed": true,
				"session_generation": generation, "presentation": presentation, "provider_session_ref": "fake-" + presentation,
			},
			Text: "browser page reached a stable observable state",
		}), nil
	case "browser.snapshot":
		a.snapshots++
		snapshotID := fmt.Sprintf("snapshot_form_%d", a.snapshots)
		previousID := a.lastSnapshotID
		a.lastSnapshotID = snapshotID
		if a.pageGeneration == 0 {
			a.pageGeneration = 1
		}
		digest := "form-before"
		if a.clicked {
			digest = "form-after-click"
		}
		controls := a.defaultControls(snapshotID)
		if a.controls != nil {
			controls = a.controls(a, snapshotID)
		}
		snapshot := map[string]any{
			"schema_version": "browser_interaction_snapshot_v1", "snapshot_id": snapshotID,
			"previous_snapshot_id": previousID, "page_id": "page_1", "url": fakeFormURL,
			"title": "Form", "digest": digest, "content_digest": digest, "repeated": false,
			"session_generation": generation, "page_generation": a.pageGeneration, "presentation": presentation,
			"provider_session_ref": "fake-" + presentation, "owner_id": app.DefaultOwnerID, "profile_id": "default",
			"controls_total": len(controls), "controls_returned": len(controls), "truncated": false, "controls": controls, "refs": controls,
		}
		return identity(browserautomation.Result{
			RawTool: "agent_browser_snapshot",
			Output:  map[string]any{"snapshot_id": snapshotID, "page_id": "page_1", "digest": digest, "snapshot": snapshot},
			Text:    "snapshot " + snapshotID,
		}), nil
	case "browser.type", "browser.select":
		if !strings.HasPrefix(workflowprofile.StringValue(args["uid"]), a.lastSnapshotID+":") {
			return browserautomation.Result{}, fmt.Errorf("fill was not bound to the latest snapshot: %#v", args)
		}
		a.filled = workflowprofile.FirstNonEmptyString(args["text"], args["value"])
		a.pageGeneration++
		a.actions = append(a.actions, tool)
		return identity(browserautomation.Result{RawTool: "agent_browser_fill", Output: map[string]any{"filled": args["uid"], "page_id": "page_1", "url": fakeFormURL}}), nil
	case "browser.click":
		if !strings.HasPrefix(workflowprofile.StringValue(args["uid"]), a.lastSnapshotID+":") {
			return browserautomation.Result{}, fmt.Errorf("click was not bound to the latest snapshot: %#v", args)
		}
		a.clicked = true
		a.pageGeneration++
		a.actions = append(a.actions, tool)
		return identity(browserautomation.Result{RawTool: "agent_browser_click", Output: map[string]any{"clicked": args["uid"], "page_id": "page_1", "url": fakeFormURL}}), nil
	case "browser.close":
		return identity(browserautomation.Result{RawTool: "agent_browser_tab_close", Output: map[string]any{"pages": []any{}}, Pages: []any{}}), nil
	default:
		return browserautomation.Result{}, fmt.Errorf("unexpected browser.interaction tool %q", tool)
	}
}

func (a *fakeFormBrowserAdapter) defaultControls(snapshotID string) []any {
	field := map[string]any{
		"ref": snapshotID + ":e1:aaaaaaaaaaaaaaaa", "short_ref": "e1", "role": "textbox", "accessible_name": "姓名",
		"visible": true, "enabled": true, "container": "报名表", "in_viewport": true, "ordinal": 1,
		"fingerprint": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
	}
	if a.filled != "" && !a.dropValue {
		field["value"] = a.filled
	}
	button := "下一步"
	if a.clicked {
		button = "完成"
	}
	return []any{field, map[string]any{
		"ref": snapshotID + ":e2:bbbbbbbbbbbbbbbb", "short_ref": "e2", "role": "button", "accessible_name": button,
		"visible": true, "enabled": true, "container": "报名表", "nearby_text": button, "in_viewport": true, "ordinal": 2,
		"fingerprint": "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
	}}
}

func TestBrowserInteractionR4FillsThenClicksWithoutApproval(t *testing.T) {
	adapter := &fakeFormBrowserAdapter{}
	runtime, st, session, closeRuntime := newWorkflowE2ERuntime(t, func(cfg *testRuntimeConfig) {
		cfg.config.Tools.BrowserAutomation.Enabled = true
		cfg.browserAdapter = adapter
		// A Qwen4-size window: the action cap is above one, so the run
		// can fill and then click.
		cfg.config.Model.Fast.ContextTokens = 262144
		cfg.config.Model.Deep.ContextTokens = 262144
	})
	if cap := browserworkflow.BrowserInteractionActionCap(workflowCapacityFromConfig(runtime.tools.Config())); cap < 2 {
		t.Fatalf("test window must allow at least two actions, cap = %d", cap)
	}
	defer closeRuntime()

	result, err := runtime.HandleMessage(context.Background(), session.ID, "在当前页面的姓名栏填写 张三，然后点击下一步按钮")
	if err != nil {
		t.Fatal(err)
	}
	calls := toolCallsForRun(testListToolCalls(st, session.ID), result.Run.ID)
	if result.Run.Workflow == nil || result.Run.Workflow.Plan.ProfileID != app.WorkflowBrowserInteraction ||
		result.Run.Workflow.Plan.ProfileRevision != app.BrowserWorkflowRevision4 || result.Run.Workflow.Status != app.WorkflowStatusSucceeded {
		t.Fatalf("mixed fill and click did not complete under browser.interaction r4: run=%#v calls=%s message=%q", result.Run.Workflow, workflowCallDebug(calls), result.Message.Content)
	}
	if strings.Join(adapter.actions, ",") != "browser.type,browser.click" || adapter.filled != "张三" {
		t.Fatalf("actions did not run in the owner's order: %#v", adapter)
	}
	if len(result.Approvals) != 0 || len(storetest.MustListApprovals(t, st, "")) != 0 {
		t.Fatalf("merged interaction asked for an approval: %#v", result.Approvals)
	}
	validated := 0
	for _, call := range calls {
		if call.Tool == "browser.validate_transition" && call.Status == app.ToolCallStatusCompleted {
			validated++
		}
	}
	if validated != 2 {
		t.Fatalf("each action needs its own validated transition, got %d: %s", validated, workflowCallDebug(calls))
	}
	actions := result.Run.Workflow.Browser.Actions
	if len(actions) != 2 || actions[0].Operation != "type" || actions[1].Operation != "click" || !actions[0].Validated || !actions[1].Validated {
		t.Fatalf("run did not record both validated actions: %#v", actions)
	}
	if actions[0].ValueDigest == "" || strings.Contains(fmt.Sprintf("%#v", actions), "张三") {
		t.Fatalf("action record lost the value digest or leaked the value: %#v", actions)
	}
}

func TestBrowserInteractionR4RejectsCredentialFieldFill(t *testing.T) {
	adapter := &fakeFormBrowserAdapter{controls: func(a *fakeFormBrowserAdapter, snapshotID string) []any {
		return []any{map[string]any{
			"ref": snapshotID + ":e1:cccccccccccccccc", "short_ref": "e1", "role": "textbox", "accessible_name": "密码",
			"visible": true, "enabled": true, "container": "登录", "in_viewport": true, "ordinal": 1,
			"fingerprint": "cccccccccccccccccccccccccccccccc",
		}}
	}}
	runtime, _, session, closeRuntime := newWorkflowE2ERuntime(t, func(cfg *testRuntimeConfig) {
		cfg.config.Tools.BrowserAutomation.Enabled = true
		cfg.browserAdapter = adapter
	})
	defer closeRuntime()

	result, err := runtime.HandleMessage(context.Background(), session.ID, "在当前页面的密码栏填写 hunter2")
	if err != nil {
		t.Fatal(err)
	}
	if len(adapter.actions) != 0 {
		t.Fatalf("a credential field reached the browser: %#v", adapter.actions)
	}
	if result.Run.Workflow != nil && result.Run.Workflow.Status == app.WorkflowStatusSucceeded {
		t.Fatalf("credential fill was reported as done: %#v", result.Run.Workflow)
	}
	if strings.Contains(result.Message.Content, "hunter2") {
		t.Fatalf("reply echoed the credential value: %q", result.Message.Content)
	}
}

func TestBrowserInteractionR4CapFinalizesWithLastValidatedState(t *testing.T) {
	cap := 1
	profile := browserworkflow.BrowserInteractionProfile{}
	_, plan, err := profile.ResolveWithCapacity(app.RouteDecision{Slots: app.RouteSlots{
		Operation: app.RouteOperationInteract, Query: "点击下一步",
		TargetKind: string(app.TargetKindBrowserCurrentTab), TargetRef: "selected",
	}}, "turn", workflowprofile.Capacity{})
	if err != nil {
		t.Fatal(err)
	}
	if got := browserworkflow.BrowserInteractionR4ActionCap(&app.WorkflowState{Plan: plan}); got != cap {
		t.Fatalf("zero capacity must freeze the minimum action cap, got %d", got)
	}
	state := &app.WorkflowState{
		Plan:  plan,
		Route: app.RouteDecision{Slots: app.RouteSlots{Query: "点击下一步"}},
		Browser: &app.BrowserWorkflowState{
			SchemaVersion: app.BrowserWorkflowStateSchemaVersion,
			Goal:          &app.BrowserGoalContract{MaxActions: cap},
			Actions:       []app.BrowserActionRecord{{Operation: "click", AccessibleName: "下一步", Validated: true}},
		},
		ActiveNodeIDs: []app.WorkflowNodeID{"browser_result"},
		Nodes: map[app.WorkflowNodeID]app.WorkflowNodeState{
			"browser_result": {Stage: browserworkflow.BrowserStageAssessGoalAfterAction, OutcomeRefs: []app.ResourceRef{
				{Kind: "browser_page", Ref: "page_1", Attributes: map[string]string{"url": "https://example.com/form", "session_generation": "1"}},
				{Kind: "browser_snapshot", Ref: "snapshot_2", Attributes: map[string]string{"digest": "d2", "content_digest": "c2", "session_generation": "1", "page_id": "page_1"}},
			}},
		},
	}
	assessment := profile.Assess(state, app.ToolOutcome{
		NodeID: "browser_result", Signals: []app.OutcomeSignal{app.OutcomeSignalInteractionProgress},
	})
	if assessment.Status != app.AssessmentNeedsMoreEvidence || assessment.ReasonCode != "present_visible" ||
		state.Browser.Result == nil || !state.Browser.Result.ActionLimitReached {
		t.Fatalf("progress at the cap must present the last validated state as partial: assessment=%#v result=%#v", assessment, state.Browser.Result)
	}
	answer := browserworkflow.InteractionR4Answer("点击下一步", "", state)
	if !strings.Contains(answer, "1 步操作上限") || !strings.Contains(answer, "点击「下一步」") {
		t.Fatalf("partial answer must name the limit and the executed actions: %q", answer)
	}
}

func TestBrowserInteractionR4CapScalesWithCapacity(t *testing.T) {
	for _, test := range []struct {
		compaction int
		want       int
	}{
		{compaction: 0, want: 1},
		{compaction: 32 * 1024 * 15 / 100 * 4, want: 1},
		{compaction: 110000, want: 11},
		{compaction: 10_000_000, want: app.BrowserInteractionActionCeiling},
	} {
		got := browserworkflow.BrowserInteractionActionCap(workflowprofile.Capacity{CompactionBytes: test.compaction})
		if got != test.want {
			t.Fatalf("compaction %d: cap = %d, want %d", test.compaction, got, test.want)
		}
		if budget := browserworkflow.BrowserInteractionR4Budget(got); budget != min(workflowprofile.MaxStageCap, 5*got+20) {
			t.Fatalf("cap %d: budget = %d", got, budget)
		}
	}
}

func TestBrowserInteractionR4UnconfirmedFillBlocksFurtherActions(t *testing.T) {
	adapter := &fakeFormBrowserAdapter{dropValue: true}
	runtime, st, session, closeRuntime := newWorkflowE2ERuntime(t, func(cfg *testRuntimeConfig) {
		cfg.config.Tools.BrowserAutomation.Enabled = true
		cfg.browserAdapter = adapter
		cfg.config.Model.Fast.ContextTokens = 262144
		cfg.config.Model.Deep.ContextTokens = 262144
	})
	defer closeRuntime()

	result, err := runtime.HandleMessage(context.Background(), session.ID, "在当前页面的姓名栏填写 张三，然后点击下一步按钮")
	if err != nil {
		t.Fatal(err)
	}
	calls := toolCallsForRun(testListToolCalls(st, session.ID), result.Run.ID)
	if strings.Join(adapter.actions, ",") != "browser.type" {
		t.Fatalf("an action ran after an unconfirmed fill: %#v calls=%s", adapter.actions, workflowCallDebug(calls))
	}
	if result.Run.Workflow == nil || result.Run.Workflow.Status == app.WorkflowStatusSucceeded {
		t.Fatalf("unconfirmed fill was reported as done: %#v", result.Run.Workflow)
	}
	last := calls[len(calls)-1]
	if last.Tool != "browser.validate_transition" || last.Status == app.ToolCallStatusCompleted {
		t.Fatalf("the run must stop at the failed fill validation: %s", workflowCallDebug(calls))
	}
}
