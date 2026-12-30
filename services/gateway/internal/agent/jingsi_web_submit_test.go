package agent

import (
	"context"
	"strings"
	"testing"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/jingsiscope"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/storetest"
)

// jingsiBrowserTools is what JingSi grants a task that may work on a page.
var jingsiBrowserTools = []string{
	"browser.status", "browser.list_tabs", "browser.open", "browser.focus", "browser.navigate", "browser.snapshot", "browser.wait",
	"browser.click", "browser.type", "browser.select", "browser.finish", "browser.request_user", "browser.visual_locate", "browser.click_point", "browser.read",
	"observation.read",
}

func runJingSiBrowserTask(t *testing.T, runtime Runtime, sessionID, content, approvalPolicy string, network ...string) Result {
	t.Helper()
	grant := jingsiscope.Grant{
		Tools: jingsiBrowserTools, ApprovalPolicy: approvalPolicy, MaxToolCalls: 40, NetworkScope: network, DataScope: []string{"local.read", "workspace.read"},
		Purpose: "task.execute", GrantID: "grant_demo", GrantVersion: "v1",
	}
	result, err := runtime.HandleMessageStreamWithIngressAndContext(context.Background(), sessionID, "execution_1:message", "execution_1", content, nil,
		app.MessageIngressContext{
			Source:  app.MessageSourceContext{Kind: app.MessageSourceThirdPartyDevice, Adapter: jingsiscope.AdapterID, NativeMessageID: "execution_1"},
			OwnerID: app.DefaultOwnerID, Authorization: app.MessageAuthorization{PrincipalID: "jingsi:space:task", Scope: grant.Scopes()},
			ReturnRoute: app.ReturnRoute{Mode: app.ReturnNowhere},
		}, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func submitButtonPage(a *fakeFormBrowserAdapter, snapshotID string) []any {
	label := "提交"
	if a.clicked {
		label = "返回首页"
	}
	return []any{map[string]any{
		"ref": snapshotID + ":e1:dddddddddddddddd", "short_ref": "e1", "role": "button", "accessible_name": label,
		"visible": true, "enabled": true, "container": "报名表", "in_viewport": true, "ordinal": 1,
		"fingerprint": "dddddddddddddddddddddddddddddddd",
	}}
}

// A JingSi task asks before each submission, and the approved click runs in
// the browser the decision carries.
func TestJingSiWebSubmitWaitsForTheOwner(t *testing.T) {
	device := &fakeFormBrowserAdapter{controls: submitButtonPage}
	runtime, st, session, closeRuntime := newBrowserLoopRuntime(t, device, true)
	defer closeRuntime()
	result := runJingSiBrowserTask(t, runtime, session.ID, "点击当前页面的提交按钮", jingsiscope.ApprovalAsk, "external.read", "external.interact")
	approvals := storetest.MustListApprovals(t, st, app.ApprovalStatusPending)
	if len(device.actions) != 0 || result.Run.State != "approval_pending" || len(approvals) != 1 || approvals[0].Tool != "browser.click" ||
		!strings.Contains(approvals[0].Summary, "提交") || !strings.Contains(approvals[0].Summary, "example.com") || BrowserHandoffApproval(approvals[0]) {
		t.Fatalf("a submission must wait for one approval: state=%q actions=%v approvals=%#v calls=%s", result.Run.State, device.actions, approvals,
			workflowCallDebug(toolCallsForRun(testListToolCalls(st, session.ID), result.Run.ID)))
	}

	resolved, err := st.ResolveApproval(t.Context(), approvals[0].ID, app.ApprovalStatusApproved, "")
	if err != nil {
		t.Fatal(err)
	}
	elsewhere := &fakeFormBrowserAdapter{controls: submitButtonPage}
	resident, ctx := runtime.WithBrowser(elsewhere), WithDeviceBrowser(t.Context(), device)
	call, err := resident.ExecuteApprovedToolCall(ctx, resolved)
	if err != nil || call.Status != app.ToolCallStatusCompletedAfterApproval {
		t.Fatalf("approved click = %+v, %v", call, err)
	}
	resumed, ok, err := resident.ResumeRunAfterApproval(ctx, session.ID, result.Run.ID)
	if err != nil || !ok || resumed.Run.State != "completed" {
		t.Fatalf("run after the approval: ok=%t err=%v state=%q calls=%s", ok, err, resumed.Run.State,
			workflowCallDebug(toolCallsForRun(testListToolCalls(st, session.ID), result.Run.ID)))
	}
	if strings.Join(device.actions, ",") != "browser.click" || elsewhere.snapshots != 0 || len(elsewhere.actions) != 0 {
		t.Fatalf("the approved action ran in the wrong browser: device=%v elsewhere=%v/%d", device.actions, elsewhere.actions, elsewhere.snapshots)
	}
}

func TestJingSiWebSubmitIsBlockedWhenTheTaskMayNotAsk(t *testing.T) {
	device := &fakeFormBrowserAdapter{controls: submitButtonPage}
	runtime, st, session, closeRuntime := newBrowserLoopRuntime(t, device, true)
	defer closeRuntime()
	result := runJingSiBrowserTask(t, runtime, session.ID, "点击当前页面的提交按钮", jingsiscope.ApprovalDeny, "external.read", "external.interact")
	if len(device.actions) != 0 || len(storetest.MustListApprovals(t, st, "")) != 0 || result.Run.State == "completed" {
		t.Fatalf("state=%q actions=%v", result.Run.State, device.actions)
	}
}

// Reading the web never carries the permission to act on a page.
func TestJingSiReadOnlyNetworkCannotClick(t *testing.T) {
	device := &fakeFormBrowserAdapter{controls: submitButtonPage}
	runtime, _, session, closeRuntime := newBrowserLoopRuntime(t, device, true)
	defer closeRuntime()
	result := runJingSiBrowserTask(t, runtime, session.ID, "点击当前页面的提交按钮", jingsiscope.ApprovalAsk, "external.read")
	if len(device.actions) != 0 {
		t.Fatalf("state=%q actions=%v", result.Run.State, device.actions)
	}
}
