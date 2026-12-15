package agent

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	browserworkflow "github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/browser"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/storetest"
)

func newBrowserLoopRuntime(t *testing.T, adapter *fakeFormBrowserAdapter, wideWindow bool) (Runtime, *store.MemoryStore, app.Session, func()) {
	t.Helper()
	return newWorkflowE2ERuntime(t, func(cfg *testRuntimeConfig) {
		cfg.config.Tools.BrowserAutomation.Enabled = true
		cfg.browserAdapter = adapter
		if wideWindow {
			// A Qwen4-size window: the action cap is above one.
			cfg.config.Model.Fast.ContextTokens = 262144
			cfg.config.Model.Deep.ContextTokens = 262144
		}
	})
}

func browserHandoffApprovalsFor(t *testing.T, st *store.MemoryStore, runID string) []app.Approval {
	t.Helper()
	out := []app.Approval{}
	for _, approval := range storetest.MustListApprovals(t, st, "") {
		if approval.RunID == runID && BrowserHandoffApproval(approval) {
			out = append(out, approval)
		}
	}
	return out
}

func TestBrowserInteractionLoopFillsThenClicksWithoutApproval(t *testing.T) {
	adapter := &fakeFormBrowserAdapter{}
	runtime, st, session, closeRuntime := newBrowserLoopRuntime(t, adapter, true)
	defer closeRuntime()
	if cap := browserworkflow.BrowserInteractionActionCap(workflowCapacityFromConfig(runtime.tools.Config())); cap < 2 {
		t.Fatalf("test window must allow at least two actions, cap = %d", cap)
	}

	result, err := runtime.HandleMessage(context.Background(), session.ID, "在当前页面的姓名栏填写 张三，然后点击下一步按钮")
	if err != nil {
		t.Fatal(err)
	}
	calls := toolCallsForRun(testListToolCalls(st, session.ID), result.Run.ID)
	if result.Run.Workflow == nil || result.Run.Workflow.Plan.ProfileRevision != app.BrowserWorkflowRevision5 ||
		result.Run.Workflow.Status != app.WorkflowStatusSucceeded {
		t.Fatalf("mixed fill and click did not complete under browser.interaction r5: run=%#v calls=%s", result.Run.Workflow, workflowCallDebug(calls))
	}
	if strings.Join(adapter.actions, ",") != "browser.type,browser.click" || adapter.filled != "张三" {
		t.Fatalf("actions did not run in the owner's order: %#v", adapter)
	}
	if len(storetest.MustListApprovals(t, st, "")) != 0 {
		t.Fatal("an ordinary fill and click asked for an approval")
	}
	tools := []string{}
	for _, call := range calls {
		tools = append(tools, call.Tool)
	}
	if slices.Contains(tools, "browser.validate_transition") || slices.Contains(tools, "browser.assess_goal") ||
		!slices.Contains(tools, "browser.finish") {
		t.Fatalf("the loop must decide each step on the latest snapshot and end with browser.finish: %v", tools)
	}
	actions := result.Run.Workflow.Browser.Actions
	if len(actions) != 2 || actions[0].Operation != "type" || actions[1].Operation != "click" ||
		actions[0].Effect == "" || actions[1].Effect == "" || !actions[0].Validated {
		t.Fatalf("run did not record both actions with their observed effect: %#v", actions)
	}
	if actions[0].ValueDigest == "" || strings.Contains(fmt.Sprintf("%#v", actions), "张三") {
		t.Fatalf("action record lost the value digest or leaked the value: %#v", actions)
	}
	for _, call := range calls {
		if call.Tool == "browser.wait" && call.Arguments["allow_no_change"] == true {
			return
		}
	}
	t.Fatalf("the post-action settle must accept no visible change: %s", workflowCallDebug(calls))
}

func TestBrowserInteractionLoopAtTheCapAsksOnlyToFinish(t *testing.T) {
	adapter := &fakeFormBrowserAdapter{}
	runtime, st, session, closeRuntime := newBrowserLoopRuntime(t, adapter, false)
	defer closeRuntime()
	if cap := browserworkflow.BrowserInteractionActionCap(workflowCapacityFromConfig(runtime.tools.Config())); cap != 1 {
		t.Fatalf("test window must allow exactly one action, cap = %d", cap)
	}

	result, err := runtime.HandleMessage(context.Background(), session.ID, "点击当前页面的下一步按钮")
	if err != nil {
		t.Fatal(err)
	}
	calls := toolCallsForRun(testListToolCalls(st, session.ID), result.Run.ID)
	if result.Run.Workflow == nil || result.Run.Workflow.Status != app.WorkflowStatusSucceeded || strings.Join(adapter.actions, ",") != "browser.click" {
		t.Fatalf("one-click goal at the cap did not complete: run=%#v calls=%s", result.Run.Workflow, workflowCallDebug(calls))
	}
	if browserResult := result.Run.Workflow.Browser.Result; browserResult == nil {
		t.Fatalf("a goal finished at the cap must not be reported as partial: %#v", browserResult)
	}
}

func TestBrowserInteractionLoopHandsSensitiveFieldToOwnerThroughApprovalBox(t *testing.T) {
	adapter := &fakeFormBrowserAdapter{controls: func(a *fakeFormBrowserAdapter, snapshotID string) []any {
		return []any{map[string]any{
			"ref": snapshotID + ":e1:cccccccccccccccc", "short_ref": "e1", "role": "textbox", "accessible_name": "银行卡号",
			"visible": true, "enabled": true, "container": "付款信息", "in_viewport": true, "ordinal": 1,
			"fingerprint": "cccccccccccccccccccccccccccccccc",
		}}
	}}
	runtime, st, session, closeRuntime := newBrowserLoopRuntime(t, adapter, true)
	defer closeRuntime()

	// An ordinary request on a page whose only field is a payment card.
	result, err := runtime.HandleMessage(context.Background(), session.ID, "在当前页面的姓名栏填写 hunter2")
	if err != nil {
		t.Fatal(err)
	}
	if len(adapter.actions) != 0 {
		t.Fatalf("a credential field reached the browser: %#v", adapter.actions)
	}
	run, _ := testGetRun(st, result.Run.ID)
	approvals := browserHandoffApprovalsFor(t, st, run.ID)
	if run.State != "browser_login_blocked" || len(approvals) != 1 || approvals[0].Status != app.ApprovalStatusPending {
		t.Fatalf("a sensitive field must pause the run behind one handoff approval: state=%q approvals=%#v calls=%s",
			run.State, approvals, workflowCallDebug(toolCallsForRun(testListToolCalls(st, session.ID), run.ID)))
	}
	approval := approvals[0]
	inputContext, _ := workflowprofile.AnyMap(approval.Arguments["input_context"])
	if inputContext["handoff_reason"] != app.BrowserHandoffReasonSensitiveField || !strings.Contains(approval.Summary, "银行卡号") {
		t.Fatalf("handoff approval does not name the reason and the field: %#v", approval)
	}
	for _, text := range []string{result.Message.Content, approval.Summary, approval.Reason, fmt.Sprint(approval.Arguments)} {
		if strings.Contains(text, "hunter2") {
			t.Fatalf("the handoff echoed the credential value: %q", text)
		}
	}

	// Canceling in the approval box cancels the run.
	if _, err := st.ResolveApproval(t.Context(), approval.ID, app.ApprovalStatusRejected, "owner canceled"); err != nil {
		t.Fatal(err)
	}
	if err := runtime.CompleteRunIfApprovalsResolved(t.Context(), run.ID); err != nil {
		t.Fatal(err)
	}
	canceled, _ := testGetRun(st, run.ID)
	if canceled.State == "browser_login_blocked" || canceled.State == "completed" {
		t.Fatalf("a canceled handoff must end the run without success: %q", canceled.State)
	}
	if len(adapter.actions) != 0 {
		t.Fatalf("cancel touched the page: %#v", adapter.actions)
	}
}

func TestBrowserInteractionLoopResumesAfterOwnerDoesIrreversibleStep(t *testing.T) {
	sent := false
	adapter := &fakeFormBrowserAdapter{}
	adapter.controls = func(a *fakeFormBrowserAdapter, snapshotID string) []any {
		if sent {
			// The owner sent the message; the page now reports it.
			return []any{map[string]any{
				"ref": snapshotID + ":e2:eeeeeeeeeeeeeeee", "short_ref": "e2", "role": "link", "accessible_name": "返回收件箱",
				"visible": true, "enabled": true, "container": "已发送", "in_viewport": true, "ordinal": 1,
				"fingerprint": "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee",
			}}
		}
		return []any{map[string]any{
			"ref": snapshotID + ":e1:dddddddddddddddd", "short_ref": "e1", "role": "button", "accessible_name": "发送",
			"visible": true, "enabled": true, "container": "写信", "in_viewport": true, "ordinal": 1,
			"fingerprint": "dddddddddddddddddddddddddddddddd",
		}}
	}
	runtime, st, session, closeRuntime := newBrowserLoopRuntime(t, adapter, true)
	defer closeRuntime()

	result, err := runtime.HandleMessage(context.Background(), session.ID, "点击当前页面的发送按钮")
	if err != nil {
		t.Fatal(err)
	}
	if len(adapter.actions) != 0 {
		t.Fatalf("an action that cannot be undone reached the page: %#v", adapter.actions)
	}
	approvals := browserHandoffApprovalsFor(t, st, result.Run.ID)
	if len(approvals) != 1 {
		t.Fatalf("an irreversible click must become one handoff approval: %#v calls=%s", approvals,
			workflowCallDebug(toolCallsForRun(testListToolCalls(st, session.ID), result.Run.ID)))
	}
	inputContext, _ := workflowprofile.AnyMap(approvals[0].Arguments["input_context"])
	if inputContext["handoff_reason"] != app.BrowserHandoffReasonIrreversibleAction {
		t.Fatalf("handoff reason = %#v", inputContext)
	}

	// The owner clicks 发送 themselves and presses 已完成.
	sent = true
	resolved, err := st.ResolveApproval(t.Context(), approvals[0].ID, app.ApprovalStatusApproved, "owner did it")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := runtime.ExecuteApprovedToolCall(t.Context(), resolved); err != nil {
		t.Fatal(err)
	}
	resumed, ok, err := runtime.ResumeRunAfterApproval(t.Context(), session.ID, result.Run.ID)
	if err != nil || !ok {
		t.Fatalf("handoff approval did not resume the run: ok=%t err=%v", ok, err)
	}
	calls := toolCallsForRun(testListToolCalls(st, session.ID), result.Run.ID)
	if resumed.Run.State != "completed" || resumed.Run.Workflow == nil || resumed.Run.Workflow.Status != app.WorkflowStatusSucceeded {
		t.Fatalf("the run did not continue from a fresh snapshot after 已完成: node=%#v calls=%s", resumed.Run.Workflow.Nodes["browser_result"].LastAssessment, workflowCallDebug(calls))
	}
	if len(adapter.actions) != 0 {
		t.Fatalf("the resumed run repeated the owner's step: %#v", adapter.actions)
	}
	if steps := resumed.Run.Workflow.Browser.OwnerSteps; len(steps) != 1 || steps[0].Reason != app.BrowserHandoffReasonIrreversibleAction || steps[0].Detail != "发送" {
		t.Fatalf("the owner's step was not recorded for later steps: %#v", steps)
	}
}

// The owner takes the page with the browser's control swap button while
// the run is between steps: the run's next command is refused before it
// reaches the page, the run waits in the handoff approval box, and handing
// control back resumes it on a fresh snapshot of the page as the owner left
// it.
func TestBrowserInteractionLoopPausesWhileOwnerHoldsThePage(t *testing.T) {
	adapter := &fakeFormBrowserAdapter{}
	runtime, st, session, closeRuntime := newBrowserLoopRuntime(t, adapter, true)
	defer closeRuntime()
	snapshotsBefore := 0
	adapter.controls = func(a *fakeFormBrowserAdapter, snapshotID string) []any {
		if snapshotsBefore == 0 {
			// The first snapshot is the run's own; the owner takes the page
			// right after it, before the run's first action.
			snapshotsBefore = a.snapshots
			a.ownerHolds = true
		}
		return a.defaultControls(snapshotID)
	}

	result, err := runtime.HandleMessage(context.Background(), session.ID, "在当前页面的姓名栏填写 张三，然后点击下一步按钮")
	if err != nil {
		t.Fatal(err)
	}
	if len(adapter.actions) != 0 {
		t.Fatalf("an action reached the page the owner holds: %#v", adapter.actions)
	}
	approvals := browserHandoffApprovalsFor(t, st, result.Run.ID)
	run, _, _ := st.GetRun(t.Context(), result.Run.ID)
	if run.State != "browser_login_blocked" || len(approvals) != 1 || approvals[0].Status != app.ApprovalStatusPending {
		t.Fatalf("the owner's takeover must pause the run behind one handoff approval: state=%q approvals=%#v calls=%s",
			run.State, approvals, workflowCallDebug(toolCallsForRun(testListToolCalls(st, session.ID), result.Run.ID)))
	}
	inputContext, _ := workflowprofile.AnyMap(approvals[0].Arguments["input_context"])
	if inputContext["handoff_reason"] != app.BrowserHandoffReasonOwnerTakeover || !strings.Contains(approvals[0].Summary, "接管") {
		t.Fatalf("handoff approval does not say the owner took the page: summary=%q context=%#v", approvals[0].Summary, inputContext)
	}

	// The owner hands control back with the swap button.
	adapter.ownerHolds = false
	resolved, err := st.ResolveApproval(t.Context(), approvals[0].ID, app.ApprovalStatusApproved, "owner handed control back")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := runtime.ExecuteApprovedToolCall(t.Context(), resolved); err != nil {
		t.Fatal(err)
	}
	resumed, ok, err := runtime.ResumeRunAfterApproval(t.Context(), session.ID, result.Run.ID)
	if err != nil || !ok {
		t.Fatalf("handing control back did not resume the run: ok=%t err=%v", ok, err)
	}
	calls := toolCallsForRun(testListToolCalls(st, session.ID), result.Run.ID)
	if resumed.Run.State != "completed" || resumed.Run.Workflow == nil || resumed.Run.Workflow.Status != app.WorkflowStatusSucceeded {
		t.Fatalf("the run did not continue after control came back: calls=%s", workflowCallDebug(calls))
	}
	if strings.Join(adapter.actions, ",") != "browser.type,browser.click" || adapter.filled != "张三" {
		t.Fatalf("the resumed run did not finish the original request: %#v", adapter)
	}
}

func TestBrowserInteractionLoopStageConstrainsRefsAtDecodingOnly(t *testing.T) {
	profile := browserworkflow.BrowserInteractionLoopProfile{}
	_, plan, err := profile.ResolveWithCapacity(app.RouteDecision{Slots: app.RouteSlots{
		Operation: app.RouteOperationInteract, Query: "在姓名栏填写 张三",
		TargetKind: string(app.TargetKindBrowserCurrentTab), TargetRef: "selected",
	}}, "turn", workflowprofile.Capacity{CompactionBytes: 1_000_000})
	if err != nil {
		t.Fatal(err)
	}
	snapshotCall := app.ToolCall{ID: "tc_snapshot", Tool: "browser.snapshot", Status: app.ToolCallStatusCompleted, Result: map[string]any{"output": map[string]any{
		"snapshot": map[string]any{
			"snapshot_id": "snapshot_1", "page_id": "page_1", "url": fakeFormURL, "session_generation": 1, "page_generation": 1,
			"controls": []any{
				map[string]any{"ref": "snapshot_1:e1:aaaa", "short_ref": "e1", "role": "textbox", "accessible_name": "姓名", "fingerprint": "aaaa"},
				map[string]any{"ref": "snapshot_1:e2:bbbb", "short_ref": "e2", "role": "button", "accessible_name": "下一步", "fingerprint": "bbbb"},
			},
		},
	}}}
	outcome := workflowOutcomeAdapters[app.OutcomeAdapterBrowserSnapshot](snapshotCall, "browser_result")
	state := &app.WorkflowState{
		Plan: plan, Route: app.RouteDecision{Slots: app.RouteSlots{Query: "在姓名栏填写 张三"}},
		Browser:       &app.BrowserWorkflowState{SchemaVersion: app.BrowserWorkflowStateSchemaVersion},
		ActiveNodeIDs: []app.WorkflowNodeID{"browser_result"},
		Nodes: map[app.WorkflowNodeID]app.WorkflowNodeState{
			"browser_result": {Status: app.WorkflowNodeActive, Stage: browserworkflow.BrowserStageAct, OutcomeRefs: outcome.Refs},
		},
	}
	context := profile.StageContext(state)
	if len(context.EvidenceRequirements) != 1 || context.EvidenceRequirements[0].ResourceKind != "browser_snapshot" {
		t.Fatalf("act stage must provision the latest snapshot: %#v", context.EvidenceRequirements)
	}
	for _, text := range []string{"browser.finish", "browser.request_user", "exact values from the owner request"} {
		if !strings.Contains(context.Reason, text) {
			t.Fatalf("act stage reason lacks %q: %s", text, context.Reason)
		}
	}
	if got := context.DecodingEnums["browser.click"]["uid"]; !slices.Equal(got, []string{"e1", "e2"}) {
		t.Fatalf("click must be decodable on every control: %#v", context.DecodingEnums)
	}
	if got := context.DecodingEnums["browser.type"]["uid"]; !slices.Equal(got, []string{"e1"}) {
		t.Fatalf("type must be decodable only on text fields: %#v", context.DecodingEnums)
	}
	if strings.Contains(context.Reason, "\"e1\"") {
		t.Fatalf("the prompt must not print the decoding enum: %s", context.Reason)
	}
}

// A handoff decided on a desktop resumes in that desktop's browser, which the
// decision carries on its context, whatever browser the runtime that
// receives the decision drives by default (production wires the approval
// service with the resident runtime, whose default browser is elsewhere).
func TestBrowserHandoffApprovalResumesInTheDeviceBrowserTheDecisionCarries(t *testing.T) {
	sent := false
	device := &fakeFormBrowserAdapter{}
	device.controls = func(a *fakeFormBrowserAdapter, snapshotID string) []any {
		if sent {
			return []any{map[string]any{
				"ref": snapshotID + ":e2:eeeeeeeeeeeeeeee", "short_ref": "e2", "role": "link", "accessible_name": "返回收件箱",
				"visible": true, "enabled": true, "container": "已发送", "in_viewport": true, "ordinal": 1,
				"fingerprint": "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee",
			}}
		}
		return []any{map[string]any{
			"ref": snapshotID + ":e1:dddddddddddddddd", "short_ref": "e1", "role": "button", "accessible_name": "发送",
			"visible": true, "enabled": true, "container": "写信", "in_viewport": true, "ordinal": 1,
			"fingerprint": "dddddddddddddddddddddddddddddddd",
		}}
	}
	runtime, st, session, closeRuntime := newBrowserLoopRuntime(t, device, true)
	defer closeRuntime()
	result, err := runtime.HandleMessage(context.Background(), session.ID, "点击当前页面的发送按钮")
	if err != nil {
		t.Fatal(err)
	}
	approvals := browserHandoffApprovalsFor(t, st, result.Run.ID)
	if len(approvals) != 1 {
		t.Fatalf("an irreversible click must become one handoff approval: %#v", approvals)
	}

	sent = true
	resolved, err := st.ResolveApproval(t.Context(), approvals[0].ID, app.ApprovalStatusApproved, "owner did it")
	if err != nil {
		t.Fatal(err)
	}
	elsewhere := &fakeFormBrowserAdapter{controls: device.controls}
	resident := runtime.WithBrowser(elsewhere)
	if _, err := resident.ExecuteApprovedToolCall(t.Context(), resolved); err != nil {
		t.Fatal(err)
	}
	before := device.snapshots
	resumed, ok, err := resident.ResumeRunAfterApproval(WithDeviceBrowser(t.Context(), device), session.ID, result.Run.ID)
	if err != nil || !ok {
		t.Fatalf("handoff approval did not resume the run: ok=%t err=%v", ok, err)
	}
	if elsewhere.snapshots != 0 || device.snapshots == before {
		t.Fatalf("the resume read the wrong browser: device=%d->%d elsewhere=%d", before, device.snapshots, elsewhere.snapshots)
	}
	if resumed.Run.State != "completed" {
		t.Fatalf("the run did not continue on the device's page: %q calls=%s", resumed.Run.State,
			workflowCallDebug(toolCallsForRun(testListToolCalls(st, session.ID), result.Run.ID)))
	}
}

func TestBrowserInteractionLoopHandsBackItsOwnPageBesideAnotherTab(t *testing.T) {
	adapter := &fakeFormBrowserAdapter{staleTab: true}
	runtime, st, session, closeRuntime := newBrowserLoopRuntime(t, adapter, true)
	defer closeRuntime()

	result, err := runtime.HandleMessage(context.Background(), session.ID, "打开 https://example.com/form 并点击下一步按钮")
	if err != nil {
		t.Fatal(err)
	}
	calls := toolCallsForRun(testListToolCalls(st, session.ID), result.Run.ID)
	if result.Run.Workflow == nil || result.Run.Workflow.Status != app.WorkflowStatusSucceeded {
		t.Fatalf("a run beside an unrelated tab did not finish: calls=%s", workflowCallDebug(calls))
	}
	focused := ""
	for _, call := range calls {
		if call.Tool == "browser.focus" {
			focused, _ = call.Arguments["page_id"].(string)
		}
	}
	if focused != "page_1" {
		t.Fatalf("presentation must focus the run's own page, not the scanned tab: %q calls=%s", focused, workflowCallDebug(calls))
	}
}
