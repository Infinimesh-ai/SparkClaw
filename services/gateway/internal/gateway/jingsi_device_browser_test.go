package gateway

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/browserautomation"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/browserhost"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/config"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/jingsiruntime"
	"github.com/Chiiz0/SparkClaw/services/link/contract"
	"github.com/Chiiz0/SparkClaw/services/link/linkclient"
)

const jingSiPageURL = "https://example.com/form"

// jingSiPage is a desktop's browser showing one page with one button. Every
// adapter opened on it shares the page, as the leases of one desktop do.
type jingSiPage struct {
	mu        sync.Mutex
	button    string
	done      bool // the button was used; the page shows another one
	gone      bool // the desktop left
	snapshots int
	last      string
	clicks    int
	tasks     []jingSiDeviceTask
	places    []jingsiruntime.BrowserPlacement
}

func (p *jingSiPage) open(placement jingsiruntime.BrowserPlacement, task jingSiDeviceTask) browserautomation.Adapter {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.tasks, p.places = append(p.tasks, task), append(p.places, placement)
	if p.gone {
		return nil
	}
	return p
}

func (p *jingSiPage) set(change func()) { p.mu.Lock(); change(); p.mu.Unlock() }

func (p *jingSiPage) Close() error { return nil }

func (p *jingSiPage) Health(context.Context, map[string]any) (browserautomation.Result, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.gone {
		return browserautomation.Result{}, browserhost.ErrUnavailable
	}
	return browserautomation.Result{Tool: "browser.status", SessionGeneration: 1, Presentation: "hidden", Untrusted: true, Provider: "browser_host", Output: map[string]any{
		"ok": true, "status": "ok", "provider": "browser_host", "visible_environment_ready": true, "session_generation": 1,
	}}, nil
}

func (p *jingSiPage) ReadPage(context.Context, string, map[string]any) (browserautomation.PageReadResult, error) {
	return browserautomation.PageReadResult{}, browserhost.ErrUnavailable
}

func (p *jingSiPage) Call(_ context.Context, tool string, args map[string]any) (browserautomation.Result, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.gone {
		return browserautomation.Result{}, browserhost.ErrUnavailable
	}
	presentation, _ := args["presentation"].(string)
	presentation = cmp.Or(presentation, "hidden")
	generation := uint64(1)
	if presentation == "visible" {
		generation = 2
	}
	pageID, _ := args["page_id"].(string)
	pageID = cmp.Or(pageID, "page_1")
	identity := map[string]any{"page_id": pageID, "url": jingSiPageURL, "session_generation": generation, "presentation": presentation,
		"provider_session_ref": "page-" + presentation, "owner_id": app.DefaultOwnerID, "profile_id": "default"}
	result := browserautomation.Result{Tool: tool, Arguments: args, Untrusted: true, Provider: "browser_host", SessionGeneration: generation, Presentation: presentation}
	switch tool {
	case "browser.list_tabs", "browser.focus", "browser.open":
		identity["title"], identity["selected"] = "Form", true
		result.Pages = []any{identity}
		result.Output, result.Text = map[string]any{"pages": result.Pages}, "* page_1: Form ("+jingSiPageURL+")"
		if tool == "browser.focus" {
			result.RawTool = "select_page"
		}
	case "browser.wait":
		result.RawTool = "agent_browser_stable_state"
		identity["status"], identity["reason_code"], identity["state_changed"] = "stable", "browser_target_settled", true
		identity["state_digest"] = fmt.Sprintf("stable-%d-%t", generation, p.done)
		result.Output, result.Text = identity, "stable"
	case "browser.snapshot":
		p.snapshots++
		id, label := fmt.Sprintf("snapshot_%d", p.snapshots), p.button
		if p.done {
			label = "返回首页"
		}
		controls := []any{map[string]any{
			"ref": id + ":e1:dddddddddddddddd", "short_ref": "e1", "role": "button", "accessible_name": label, "visible": true, "enabled": true,
			"container": "表单", "in_viewport": true, "ordinal": 1, "fingerprint": strings.Repeat("d", 32),
		}}
		digest := "page-" + label
		for key, value := range map[string]any{
			"schema_version": "browser_interaction_snapshot_v1", "snapshot_id": id, "previous_snapshot_id": p.last, "title": "Form", "digest": digest,
			"content_digest": digest, "repeated": false, "page_generation": 1 + p.clicks, "controls_total": 1, "controls_returned": 1, "truncated": false,
			"controls": controls, "refs": controls,
		} {
			identity[key] = value
		}
		p.last, result.RawTool, result.Text = id, "agent_browser_snapshot", "snapshot "+id
		result.Output = map[string]any{"snapshot_id": id, "page_id": pageID, "digest": digest, "snapshot": identity}
	case "browser.click":
		p.clicks, p.done, result.RawTool = p.clicks+1, true, "agent_browser_click"
		result.Output = map[string]any{"clicked": args["uid"], "page_id": pageID, "url": jingSiPageURL}
	default:
		return browserautomation.Result{}, errors.New("unexpected tool " + tool)
	}
	return result, nil
}

func newJingSiDesktopFixture(t *testing.T, page *jingSiPage) *jingSiFixture {
	t.Helper()
	f := newJingSiFixtureWith(t, func(cfg *config.Config) { cfg.Tools.BrowserAutomation.Enabled = true }, nil)
	f.authorization.ToolScope = []string{
		"browser.status", "browser.list_tabs", "browser.open", "browser.focus", "browser.navigate", "browser.snapshot", "browser.wait", "browser.click",
		"browser.type", "browser.select", "browser.finish", "browser.request_user", "browser.read", "observation.read",
	}
	f.authorization.NetworkScope = []string{"external.interact", "external.read"}
	f.capabilities = []string{"approval", "browser_placement"}
	f.placement = &jingsiruntime.BrowserPlacement{Location: "desktop", DeviceID: "device_desk", ConversationRef: "session_1", TaskRef: "run_1"}
	f.budget = 40
	if page != nil {
		f.provider.Executor().(jingSiAgentExecutor).devices.bind(page.open)
	}
	return f
}

func pendingApproval(t *testing.T, status map[string]any) jingsiruntime.Approval {
	t.Helper()
	raw, _ := json.Marshal(status["approvals"])
	var approvals []jingsiruntime.Approval
	if err := json.Unmarshal(raw, &approvals); err != nil || len(approvals) != 1 {
		t.Fatalf("approvals = %s", raw)
	}
	return approvals[0]
}

func summaryCode(status map[string]any) any {
	return status["result"].(map[string]any)["summary_code"]
}

func TestJingSiDesktopTaskAsksBeforeSubmittingAndStaysOnTheDesktop(t *testing.T) {
	page := &jingSiPage{button: "提交"}
	f := newJingSiDesktopFixture(t, page)
	f.submit("点击当前页面的提交按钮", nil)
	approval := pendingApproval(t, f.wait("approval_required"))
	if approval.Kind != "" || approval.ToolName != "browser.click" || page.clicks != 0 {
		t.Fatalf("approval = %+v, clicks %d", approval, page.clicks)
	}
	f.resolve(approval.ID, "approve")
	f.wait("succeeded")
	if want := []jingSiDeviceTask{{id: "run_1"}, {id: "run_1"}}; page.clicks != 1 || !slices.Equal(page.tasks, want) || page.places[1] != *f.placement {
		t.Fatalf("clicks %d, bindings %+v", page.clicks, page.tasks)
	}
}

// 已完成 continues on the pages the desktop returned under the approval, and
// presses nothing itself.
func TestJingSiBrowserHandoffIsATypedToDo(t *testing.T) {
	page := &jingSiPage{button: "发送"}
	f := newJingSiDesktopFixture(t, page)
	f.submit("点击当前页面的发送按钮", nil)
	approval := pendingApproval(t, f.wait("approval_required"))
	var detail struct {
		Presentation struct{ Kind string }
	}
	_ = json.Unmarshal(approval.Detail, &detail)
	if approval.Kind != "browser_handoff" || detail.Presentation.Kind != "browser_handoff" || strings.Contains(string(approval.Detail), "session_id") {
		t.Fatalf("approval = %+v detail %s", approval, approval.Detail)
	}
	page.set(func() { page.done = true })
	f.resolve(approval.ID, "approve")
	f.wait("succeeded")
	if want := (jingSiDeviceTask{id: approval.ID, returned: true}); page.clicks != 0 || page.tasks[len(page.tasks)-1] != want {
		t.Fatalf("clicks %d, bindings %+v", page.clicks, page.tasks)
	}
}

func TestJingSiBrowserHandoffCancelEndsTheTask(t *testing.T) {
	page := &jingSiPage{button: "发送"}
	f := newJingSiDesktopFixture(t, page)
	f.submit("点击当前页面的发送按钮", nil)
	f.resolve(pendingApproval(t, f.wait("approval_required")).ID, "reject")
	f.wait("canceled")
	if page.clicks != 0 {
		t.Fatal("a canceled task acted on the page")
	}
}

// A desktop that is gone fails the task, at the start and after an approval
// alike; the click the owner approved happens nowhere.
func TestJingSiDesktopUnavailableFailsTheTask(t *testing.T) {
	f := newJingSiDesktopFixture(t, &jingSiPage{button: "提交", gone: true})
	f.submit("点击当前页面的提交按钮", nil)
	if code := summaryCode(f.wait("failed")); code != "device_browser_unavailable" {
		t.Fatalf("summary code = %v", code)
	}
	page := &jingSiPage{button: "提交"}
	f = newJingSiDesktopFixture(t, page)
	f.submit("点击当前页面的提交按钮", nil)
	approval := pendingApproval(t, f.wait("approval_required"))
	page.set(func() { page.gone = true })
	f.resolve(approval.ID, "approve")
	if code := summaryCode(f.wait("failed")); code != "device_browser_unavailable" || page.clicks != 0 {
		t.Fatalf("summary code = %v, clicks %d", code, page.clicks)
	}
}

// Reading a page for a desktop never falls back to a fetch from this host.
func TestJingSiDesktopReadHasNoFallback(t *testing.T) {
	f := newJingSiDesktopFixture(t, &jingSiPage{gone: true})
	f.submit("读取 https://example.com/ 的正文并总结", nil)
	if code := summaryCode(f.wait("failed")); code != "device_browser_unavailable" {
		t.Fatalf("summary code = %v", code)
	}
}

func TestJingSiTaskWithoutABrowserNeedsNoDesktop(t *testing.T) {
	f := newJingSiDesktopFixture(t, &jingSiPage{gone: true})
	f.submit("你好", nil)
	f.wait("succeeded")
}

func TestJingSiPlacementIsValidated(t *testing.T) {
	desktop := jingsiruntime.BrowserPlacement{Location: "desktop", DeviceID: "device_desk", ConversationRef: "session_1", TaskRef: "run_1"}
	for name, change := range map[string]func(*jingSiFixture){
		"capability": func(f *jingSiFixture) { f.capabilities = []string{"approval"} },
		"location":   func(f *jingSiFixture) { f.placement.Location = "phone" },
		"device":     func(f *jingSiFixture) { f.placement.DeviceID = "" },
		"task":       func(f *jingSiFixture) { f.placement.TaskRef = "a b" },
		"backend":    func(f *jingSiFixture) { f.placement.Location = "backend" },
	} {
		f := newJingSiDesktopFixture(t, nil)
		placement := desktop
		f.placement = &placement
		change(f)
		if response := f.trySubmit("你好", nil); response.StatusCode != http.StatusBadRequest {
			t.Errorf("%s: status %d", name, response.StatusCode)
		}
	}
}

// Only the owner's connected desktop with a declared built-in browser is a
// place to run in.
func TestLinkDesktopWithBrowser(t *testing.T) {
	b := newLinkTestBackend(t)
	reverse := []string{"browser.controller.status"}
	surface := contract.Conditions{Screen: contract.ScreenLarge, BrowserSurface: true}
	desk, deskDevice, deskRecord, _ := newLinkTestDevice(t, b, contract.ClassDesktop, surface, reverse...)
	plain, plainDevice, plainRecord, _ := newLinkTestDevice(t, b, contract.ClassDesktop, contract.Conditions{Screen: contract.ScreenLarge})
	phone, phoneDevice, phoneRecord, _ := newLinkTestDevice(t, b, contract.ClassPhone, surface, reverse...)
	writeLinkDirectory(t, b.stateDir, deskRecord, plainRecord, phoneRecord)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	for _, client := range []*linkclient.Client{desk, plain, phone} {
		client.Start(ctx)
		defer client.Close()
		if err := client.WaitReady(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if p, ok := b.server.linkDesktopWithBrowser(deskDevice.Identity.DeviceID); !ok || p.DeviceID != deskDevice.Identity.DeviceID || p.ClientID == "" {
		t.Fatalf("desktop = %+v, %t", p, ok)
	}
	for name, id := range map[string]string{"no browser": plainDevice.Identity.DeviceID, "phone": phoneDevice.Identity.DeviceID, "unknown": "device_x", "empty": ""} {
		if _, ok := b.server.linkDesktopWithBrowser(id); ok {
			t.Errorf("%s was accepted", name)
		}
	}
	desk.Close()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if _, ok := b.server.linkDesktopWithBrowser(deskDevice.Identity.DeviceID); !ok {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("a disconnected desktop was accepted")
		}
	}
}
