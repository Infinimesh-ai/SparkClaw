package agent

import (
	"bytes"
	"context"
	"encoding/base64"
	"image"
	"image/png"
	"slices"
	"strings"
	"testing"

	browserworkflow "github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/browser"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/browserautomation"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/config"
)

// fakeVisualBrowserAdapter is the form page plus a screenshot (1000×800 CSS
// pixels, scrolled 120 px down) and position clicks.
type fakeVisualBrowserAdapter struct {
	fakeFormBrowserAdapter
	screenshots int
	points      []map[string]any
	boxesAsked  bool
	noSurface   bool
}

func (a *fakeVisualBrowserAdapter) Call(ctx context.Context, tool string, args map[string]any) (browserautomation.Result, error) {
	switch tool {
	case "browser.snapshot":
		a.boxesAsked = a.boxesAsked || args["boxes"] == true
		result, err := a.fakeFormBrowserAdapter.Call(ctx, tool, args)
		if err != nil {
			return result, err
		}
		// The adapter lists clickable controls in action_refs.
		output, _ := result.Output.(map[string]any)
		snapshot, _ := output["snapshot"].(map[string]any)
		actionRefs := []any{}
		for _, raw := range snapshot["controls"].([]any) {
			control := raw.(map[string]any)
			if control["role"] == "button" || control["role"] == "link" {
				actionRefs = append(actionRefs, control["ref"])
			}
		}
		snapshot["action_refs"] = actionRefs
		if args["boxes"] == true {
			// A canvas the accessibility tree does not describe.
			snapshot["control_boxes"] = "viewport_css"
			if !a.noSurface {
				snapshot["visual_surfaces"] = []any{map[string]any{"kind": "canvas", "box": []any{0.0, 0.0, 1000.0, 600.0}}}
			}
		}
		return result, nil
	case "browser.screenshot":
		a.screenshots++
		var encoded bytes.Buffer
		_ = png.Encode(&encoded, image.NewRGBA(image.Rect(0, 0, 1000, 800)))
		return browserautomation.Result{Tool: tool, RawTool: "fake." + tool, Arguments: args, Provider: "fake", Untrusted: true, Output: map[string]any{
			"content":  []any{map[string]any{"type": "image", "mimeType": "image/png", "data": base64.StdEncoding.EncodeToString(encoded.Bytes())}},
			"viewport": map[string]any{"width": 1000.0, "height": 800.0, "scroll_x": 0.0, "scroll_y": 120.0, "page_width": 1000.0, "page_height": 800.0, "device_pixel_ratio": 2.0},
		}}, nil
	case "browser.click_point":
		if args["snapshot_id"] != a.lastSnapshotID {
			return browserautomation.Result{}, context.Canceled
		}
		a.points = append(a.points, args)
		a.clicked = true
		a.pageGeneration++
		a.actions = append(a.actions, tool)
		return browserautomation.Result{Tool: tool, RawTool: "fake." + tool, Arguments: args, Provider: "fake", Untrusted: true, Output: map[string]any{
			"clicked_point": true, "snapshot_id": args["snapshot_id"], "page_id": "page_1", "url": fakeFormURL,
			"point": map[string]any{"tag": "canvas", "canvas": true},
		}}, nil
	}
	return a.fakeFormBrowserAdapter.Call(ctx, tool, args)
}

func newVisualLoopRuntime(t *testing.T, adapter *fakeVisualBrowserAdapter) (Runtime, func() []app.ToolCall, func(string) []app.Approval, app.Session, func()) {
	t.Helper()
	runtime, st, session, closeRuntime := newWorkflowE2ERuntime(t, func(cfg *testRuntimeConfig) {
		cfg.config.Tools.BrowserAutomation.Enabled = true
		cfg.browserAdapter = adapter
		cfg.config.Model.Fast.ContextTokens = 262144
		cfg.config.Model.Deep.ContextTokens = 262144
		cfg.config.Model.Fast.VisionPoints = config.VisionPointSpace{Kind: config.VisionPointsNormalized, Scale: 1000}
	})
	calls := func() []app.ToolCall { return testListToolCalls(st, session.ID) }
	approvals := func(runID string) []app.Approval { return browserHandoffApprovalsFor(t, st, runID) }
	return runtime, calls, approvals, session, closeRuntime
}

func visualTestControl(snapshotID, short, role, name string, box []any) map[string]any {
	control := map[string]any{
		"ref": snapshotID + ":" + short + ":" + strings.Repeat(short[1:], 16)[:16], "short_ref": short, "role": role, "accessible_name": name,
		"visible": true, "enabled": true, "in_viewport": true, "fingerprint": strings.Repeat(short[1:], 32)[:32],
	}
	if box != nil {
		control["box"] = box
	}
	return control
}

func TestBrowserInteractionLoopClicksCanvasTargetByPosition(t *testing.T) {
	adapter := &fakeVisualBrowserAdapter{}
	adapter.controls = func(a *fakeFormBrowserAdapter, snapshotID string) []any {
		// The canvas menu is not in the snapshot; one unrelated link is.
		return []any{visualTestControl(snapshotID, "e1", "link", "帮助", []any{10.0, 10.0, 40.0, 20.0})}
	}
	runtime, calls, approvals, session, closeRuntime := newVisualLoopRuntime(t, adapter)
	defer closeRuntime()

	result, err := runtime.HandleMessage(context.Background(), session.ID, "点击当前页面画布上的“设置”菜单")
	if err != nil {
		t.Fatal(err)
	}
	runCalls := toolCallsForRun(calls(), result.Run.ID)
	if result.Run.Workflow == nil || result.Run.Workflow.Status != app.WorkflowStatusSucceeded {
		t.Fatalf("canvas click did not complete: %#v calls=%s", result.Run.Workflow, workflowCallDebug(runCalls))
	}
	if strings.Join(adapter.actions, ",") != "browser.click_point" || len(adapter.points) != 1 || adapter.screenshots != 1 {
		t.Fatalf("the canvas target must be clicked once by position after one screenshot: actions=%v shots=%d", adapter.actions, adapter.screenshots)
	}
	point := adapter.points[0]
	// Normalized 500,500 on a 1000×800 CSS viewport scrolled 120 px.
	if point["x"] != 500.0 || point["y"] != 520.0 {
		t.Fatalf("point was not converted to document CSS pixels: %#v", point)
	}
	if viewport, _ := workflowprofile.AnyMap(point["viewport"]); viewport["scroll_y"] != 120.0 || viewport["width"] != 1000.0 {
		t.Fatalf("point click is not bound to the screenshot viewport: %#v", point)
	}
	if !adapter.boxesAsked {
		t.Fatal("loop snapshots must carry control boxes for the hit test")
	}
	actions := result.Run.Workflow.Browser.Actions
	if len(actions) != 1 || actions[0].Operation != "click_point" || actions[0].AccessibleName != "设置" || !actions[0].Validated {
		t.Fatalf("the position click was not recorded by what the screenshot showed: %#v", actions)
	}
	if !strings.Contains(result.Message.Content, "按画面位置点击「设置」") || strings.Contains(result.Message.Content, "填写") {
		t.Fatalf("the reply must name the position click as a click: %q", result.Message.Content)
	}
	if len(approvals(result.Run.ID)) != 0 {
		t.Fatal("an ordinary canvas click asked for approval")
	}
}

func TestBrowserInteractionLoopLocatedPointOnControlClicksByRef(t *testing.T) {
	adapter := &fakeVisualBrowserAdapter{}
	adapter.controls = func(a *fakeFormBrowserAdapter, snapshotID string) []any {
		return []any{
			// The point (500,400 in the viewport) is inside this button.
			visualTestControl(snapshotID, "e2", "button", "齿轮", []any{460.0, 380.0, 80.0, 40.0}),
			// A page-wide clickable wrapper also holds it and is skipped.
			visualTestControl(snapshotID, "e3", "button", "背景", []any{0.0, 0.0, 1000.0, 800.0}),
		}
	}
	runtime, calls, _, session, closeRuntime := newVisualLoopRuntime(t, adapter)
	defer closeRuntime()

	result, err := runtime.HandleMessage(context.Background(), session.ID, "点击当前页面画布上的“设置”图标")
	if err != nil {
		t.Fatal(err)
	}
	runCalls := toolCallsForRun(calls(), result.Run.ID)
	if result.Run.Workflow == nil || result.Run.Workflow.Status != app.WorkflowStatusSucceeded || strings.Join(adapter.actions, ",") != "browser.click" {
		t.Fatalf("a located point on a snapshot control must be clicked by its ref: actions=%v calls=%s", adapter.actions, workflowCallDebug(runCalls))
	}
	for _, call := range runCalls {
		if call.Tool == "browser.click" && !strings.Contains(workflowprofile.StringValue(call.Arguments["uid"]), ":e2:") {
			t.Fatalf("clicked the wrong control: %#v", call.Arguments)
		}
	}
}

func TestBrowserInteractionLoopHandsIrreversibleCanvasTargetToOwner(t *testing.T) {
	adapter := &fakeVisualBrowserAdapter{}
	adapter.controls = func(a *fakeFormBrowserAdapter, snapshotID string) []any {
		return []any{visualTestControl(snapshotID, "e1", "link", "帮助", nil)}
	}
	runtime, calls, approvals, session, closeRuntime := newVisualLoopRuntime(t, adapter)
	defer closeRuntime()

	result, err := runtime.HandleMessage(context.Background(), session.ID, "点击当前页面画布上的“删除”按钮")
	if err != nil {
		t.Fatal(err)
	}
	if len(adapter.actions) != 0 || adapter.screenshots != 0 {
		t.Fatalf("an irreversible canvas target reached the page: actions=%v shots=%d", adapter.actions, adapter.screenshots)
	}
	pending := approvals(result.Run.ID)
	if len(pending) != 1 {
		t.Fatalf("the described target must go to the approval box: %#v calls=%s", pending, workflowCallDebug(toolCallsForRun(calls(), result.Run.ID)))
	}
	inputContext, _ := workflowprofile.AnyMap(pending[0].Arguments["input_context"])
	if inputContext["handoff_reason"] != app.BrowserHandoffReasonIrreversibleAction || !strings.Contains(pending[0].Summary, "删除") {
		t.Fatalf("handoff does not name the irreversible target: %#v", pending[0])
	}
}

func TestBrowserInteractionLoopMissingCanvasTargetGoesToOwnerWithoutClicking(t *testing.T) {
	adapter := &fakeVisualBrowserAdapter{}
	adapter.controls = func(a *fakeFormBrowserAdapter, snapshotID string) []any {
		return []any{visualTestControl(snapshotID, "e1", "link", "帮助", nil)}
	}
	runtime, calls, approvals, session, closeRuntime := newVisualLoopRuntime(t, adapter)
	defer closeRuntime()

	result, err := runtime.HandleMessage(context.Background(), session.ID, "点击当前页面画布上的“不存在”按钮")
	if err != nil {
		t.Fatal(err)
	}
	runCalls := toolCallsForRun(calls(), result.Run.ID)
	if len(adapter.actions) != 0 {
		t.Fatalf("a target the screenshot does not show must not be clicked: %v", adapter.actions)
	}
	pending := approvals(result.Run.ID)
	if len(pending) != 1 {
		t.Fatalf("a missing target must end in an owner request: %#v calls=%s", pending, workflowCallDebug(runCalls))
	}
	locates := 0
	for _, call := range runCalls {
		if call.Tool == "browser.visual_locate" {
			locates++
		}
	}
	if locates != 1 {
		t.Fatalf("the screenshot of one snapshot must be searched once, got %d", locates)
	}
}

// The fallback is on by default, also for a model that cannot read images:
// a lookup the model fails is no location, never a failed run.
func TestBrowserInteractionLoopFailedLookupGoesToOwnerWithoutClicking(t *testing.T) {
	adapter := &fakeVisualBrowserAdapter{}
	adapter.controls = func(a *fakeFormBrowserAdapter, snapshotID string) []any {
		return []any{visualTestControl(snapshotID, "e1", "link", "帮助", nil)}
	}
	runtime, calls, approvals, session, closeRuntime := newVisualLoopRuntime(t, adapter)
	defer closeRuntime()

	result, err := runtime.HandleMessage(context.Background(), session.ID, "点击当前页面画布上的“读不了图”按钮")
	if err != nil {
		t.Fatal(err)
	}
	runCalls := toolCallsForRun(calls(), result.Run.ID)
	if len(adapter.actions) != 0 {
		t.Fatalf("a failed lookup must not click: %v", adapter.actions)
	}
	if pending := approvals(result.Run.ID); len(pending) != 1 {
		t.Fatalf("a failed lookup must end in an owner request: %#v calls=%s", pending, workflowCallDebug(runCalls))
	}
	for _, call := range runCalls {
		if call.Tool != "browser.visual_locate" {
			continue
		}
		output, _ := workflowprofile.AnyMap(browserworkflow.BrowserOutcomePayload(call.Result))
		if call.Status != app.ToolCallStatusCompleted || output["status"] != "not_found" || output["model_error"] != true {
			t.Fatalf("a failed lookup must complete as not found: status=%s output=%#v", call.Status, output)
		}
		return
	}
	t.Fatalf("no lookup ran: %s", workflowCallDebug(runCalls))
}

// A question is answered from the finished page: browser.finish carries the
// answer and the controls whose text shows it, and the reply leads with it.
// The page is handed back as it is (focused, never opened again), so the
// selected tab stays.
func TestBrowserInteractionLoopAnswersFromTheFinishedPage(t *testing.T) {
	adapter := &fakeFormBrowserAdapter{}
	adapter.controls = func(a *fakeFormBrowserAdapter, snapshotID string) []any {
		panel := visualTestControl(snapshotID, "e2", "tabpanel", "", nil)
		panel["text"] = "第一条评价：音质清晰，降噪效果超出预期。"
		return []any{visualTestControl(snapshotID, "e1", "tab", "评价", nil), panel}
	}
	runtime, st, session, closeRuntime := newWorkflowE2ERuntime(t, func(cfg *testRuntimeConfig) {
		cfg.config.Tools.BrowserAutomation.Enabled = true
		cfg.browserAdapter = adapter
	})
	defer closeRuntime()

	result, err := runtime.HandleMessage(context.Background(), session.ID, "点击当前页面的“评价”标签，看看第一条评价说了什么")
	if err != nil {
		t.Fatal(err)
	}
	runCalls := toolCallsForRun(testListToolCalls(st, session.ID), result.Run.ID)
	if result.Run.Workflow == nil || result.Run.Workflow.Status != app.WorkflowStatusSucceeded {
		t.Fatalf("question did not complete: %#v calls=%s", result.Run.Workflow, workflowCallDebug(runCalls))
	}
	if !strings.Contains(result.Message.Content, "页面上的答案：\n第一条评价：音质清晰，降噪效果超出预期。") ||
		!strings.Contains(result.Message.Content, "已执行的操作：") {
		t.Fatalf("the reply must lead with the answer read off the page: %q", result.Message.Content)
	}
	for _, call := range runCalls {
		if call.Tool == "browser.open" {
			t.Fatalf("the finished page must be handed back, not opened again: %s", workflowCallDebug(runCalls))
		}
	}
}

func TestBrowserInteractionLoopPointShowingOtherTextIsNotClicked(t *testing.T) {
	adapter := &fakeVisualBrowserAdapter{}
	adapter.controls = func(a *fakeFormBrowserAdapter, snapshotID string) []any {
		return []any{visualTestControl(snapshotID, "e1", "link", "首页", nil)}
	}
	runtime, calls, approvals, session, closeRuntime := newVisualLoopRuntime(t, adapter)
	defer closeRuntime()

	result, err := runtime.HandleMessage(context.Background(), session.ID, "点击当前页面画布上的“错位导出”按钮")
	if err != nil {
		t.Fatal(err)
	}
	runCalls := toolCallsForRun(calls(), result.Run.ID)
	if len(adapter.actions) != 0 {
		t.Fatalf("a point that shows other text must not be clicked: %v", adapter.actions)
	}
	if len(approvals(result.Run.ID)) != 1 {
		t.Fatalf("the step after the miss must hand the target to the owner: calls=%s", workflowCallDebug(runCalls))
	}
	state := result.Run.Workflow
	if state == nil || state.Browser == nil || len(state.Browser.VisualLocates) != 1 ||
		state.Browser.VisualLocates[0].Status != "not_found" || state.Browser.VisualLocates[0].Label != "帮助" {
		t.Fatalf("the miss must record the text the point showed: %#v", state)
	}
}

func TestBrowserInteractionLoopPageWithoutVisualSurfaceOffersNoLookup(t *testing.T) {
	adapter := &fakeVisualBrowserAdapter{noSurface: true}
	adapter.controls = func(a *fakeFormBrowserAdapter, snapshotID string) []any {
		return []any{visualTestControl(snapshotID, "e1", "link", "帮助", nil)}
	}
	runtime, calls, _, session, closeRuntime := newVisualLoopRuntime(t, adapter)
	defer closeRuntime()

	result, err := runtime.HandleMessage(context.Background(), session.ID, "点击当前页面画布上的“设置”菜单")
	if err != nil {
		t.Fatal(err)
	}
	for _, call := range toolCallsForRun(calls(), result.Run.ID) {
		if call.Tool == "browser.visual_locate" || call.Tool == "browser.click_point" {
			t.Fatalf("a snapshot without visual surfaces must not offer the screenshot lookup: %s", call.Tool)
		}
	}
	if adapter.screenshots != 0 {
		t.Fatalf("no screenshot may be taken on a page without visual surfaces, got %d", adapter.screenshots)
	}
}

func TestBrowserInteractionLoopPlanWithoutPointSpaceIsUnchanged(t *testing.T) {
	profile := browserworkflow.BrowserInteractionLoopProfile{}
	route := app.RouteDecision{Slots: app.RouteSlots{
		Operation: app.RouteOperationInteract, Query: "点击下一步",
		TargetKind: string(app.TargetKindBrowserCurrentTab), TargetRef: "selected",
	}}
	_, plain, err := profile.ResolveWithCapacity(route, "turn", workflowprofile.Capacity{CompactionBytes: 1_000_000})
	if err != nil {
		t.Fatal(err)
	}
	_, visual, err := profile.ResolveWithCapacity(route, "turn", workflowprofile.Capacity{CompactionBytes: 1_000_000, VisualPointing: true})
	if err != nil {
		t.Fatal(err)
	}
	stageCapabilities := func(plan app.WorkflowPlan, stage string) []string {
		for _, rule := range plan.Nodes[0].StageCapabilities {
			if rule.Stage == stage {
				return rule.Capabilities
			}
		}
		return nil
	}
	if slices.Contains(stageCapabilities(plain, browserworkflow.BrowserStageAct), app.ToolCapabilityBrowserVisualLocate) ||
		stageCapabilities(plain, browserworkflow.BrowserStageClickLocatedPoint) != nil || stageCapabilities(plain, browserworkflow.BrowserStageActVisual) != nil {
		t.Fatal("a plan without an image point space must not offer the screenshot fallback")
	}
	if !slices.Equal(stageCapabilities(visual, browserworkflow.BrowserStageAct), stageCapabilities(plain, browserworkflow.BrowserStageAct)) {
		t.Fatal("the plain act step must keep its tools in a plan with the screenshot fallback")
	}
	if !slices.Equal(stageCapabilities(visual, browserworkflow.BrowserStageActVisual),
		append(append([]string{}, stageCapabilities(plain, browserworkflow.BrowserStageAct)...), app.ToolCapabilityBrowserVisualLocate)) ||
		!slices.Equal(stageCapabilities(visual, browserworkflow.BrowserStageClickLocatedPoint), []string{app.ToolCapabilityBrowserClickPoint}) {
		t.Fatal("a plan with an image point space must offer the screenshot fallback on snapshots with visual surfaces")
	}
	visualState := &app.WorkflowState{Plan: visual, Route: route, ActiveNodeIDs: []app.WorkflowNodeID{visual.Nodes[0].ID},
		Nodes:   map[app.WorkflowNodeID]app.WorkflowNodeState{visual.Nodes[0].ID: {Stage: browserworkflow.BrowserStageAct, Status: app.WorkflowNodeActive}},
		Browser: &app.BrowserWorkflowState{}}
	plainReason := profile.StageContext(&app.WorkflowState{Plan: plain, Route: route, ActiveNodeIDs: []app.WorkflowNodeID{plain.Nodes[0].ID},
		Nodes:   map[app.WorkflowNodeID]app.WorkflowNodeState{plain.Nodes[0].ID: {Stage: browserworkflow.BrowserStageAct, Status: app.WorkflowNodeActive}},
		Browser: &app.BrowserWorkflowState{}}).Reason
	if reason := profile.StageContext(visualState).Reason; reason != plainReason {
		t.Fatalf("the plain act step prompt must not change with the fallback:\n%s\n%s", reason, plainReason)
	}
	afterLocate := stageCapabilities(visual, browserworkflow.BrowserStageActAfterLocate)
	if !slices.Equal(afterLocate, stageCapabilities(visual, browserworkflow.BrowserStageActAtLimit)) {
		t.Fatalf("the step after a missed lookup may only finish or ask the owner: %v", afterLocate)
	}
	plainState := &app.WorkflowState{Plan: plain, Route: route, ActiveNodeIDs: []app.WorkflowNodeID{plain.Nodes[0].ID},
		Nodes:   map[app.WorkflowNodeID]app.WorkflowNodeState{plain.Nodes[0].ID: {Stage: browserworkflow.BrowserStageAct, Status: app.WorkflowNodeActive}},
		Browser: &app.BrowserWorkflowState{}}
	if reason := profile.StageContext(plainState).Reason; strings.Contains(reason, "visual_locate") {
		t.Fatalf("the plain step prompt changed: %s", reason)
	}
	if args := profile.DirectStageArguments(&app.WorkflowState{Plan: plain, ActiveNodeIDs: []app.WorkflowNodeID{plain.Nodes[0].ID},
		Nodes: map[app.WorkflowNodeID]app.WorkflowNodeState{plain.Nodes[0].ID: {Stage: browserworkflow.BrowserStageSnapshotAfterAction}}}); args["boxes"] != nil {
		t.Fatalf("plain loop snapshots must not ask for boxes: %#v", args)
	}
}
