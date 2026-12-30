package gateway

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/browserautomation"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/config"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/jingsiruntime"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
)

// jingSiHost is this host's browser: one session whose pages every caller
// shares, like the extension's.
type jingSiHost struct {
	jingSiPage
	session string
	opened  int
	open    []string
	front   string
	used    []string // tool and page of every call that names a page
}

func (h *jingSiHost) Call(ctx context.Context, tool string, args map[string]any) (browserautomation.Result, error) {
	page, _ := args["page_id"].(string)
	h.set(func() {
		if page != "" {
			h.used = append(h.used, tool+" "+page)
			h.front = page
		}
		switch tool {
		case "browser.open":
			h.opened++
			h.front = fmt.Sprintf("page_%d", h.opened)
			h.open = append(h.open, h.front)
		case "browser.close":
			h.open = slices.DeleteFunc(h.open, func(id string) bool { return id == page })
		}
	})
	if tool == "browser.screenshot" {
		var raw bytes.Buffer
		_ = png.Encode(&raw, image.NewGray(image.Rect(0, 0, 4, 3)))
		return browserautomation.Result{Tool: tool, ProviderSessionRef: h.session, Output: map[string]any{
			"content": []any{map[string]any{"type": "image", "mimeType": "image/png", "data": base64.StdEncoding.EncodeToString(raw.Bytes())}},
		}}, nil
	}
	forward := tool
	if tool == "browser.close" {
		forward = "browser.list_tabs"
	}
	result, err := h.jingSiPage.Call(ctx, forward, args)
	result.Tool, result.ProviderSessionRef = tool, h.session
	if result.RawTool == "" {
		result.RawTool = tool
	}
	if err == nil && slices.Contains([]string{"browser.list_tabs", "browser.open", "browser.close"}, tool) {
		template := result.Pages[0].(map[string]any)
		pages := []any{}
		h.set(func() {
			for _, id := range h.open {
				entry := map[string]any{}
				for key, value := range template {
					entry[key] = value
				}
				entry["page_id"], entry["selected"] = id, id == h.front
				pages = append(pages, entry)
			}
		})
		result.Pages, result.Output = pages, browserautomation.PagesOutput(pages)
	}
	return result, err
}

func (h *jingSiHost) pages() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.open)
}

func (h *jingSiHost) waitPages(t *testing.T, want ...string) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if slices.Equal(h.pages(), want) {
			return
		}
	}
	t.Fatalf("open pages = %v, want %v", h.pages(), want)
}

func newJingSiHostFixture(t *testing.T, host *jingSiHost) *jingSiFixture {
	t.Helper()
	host.session = "session-a"
	f := newJingSiFixtureWith(t, func(cfg *config.Config) { cfg.Tools.BrowserAutomation.Enabled = true }, nil,
		func(runtime agent.Runtime, _ *store.MemoryStore) agent.Runtime { return runtime.WithBrowser(host) })
	desktop := newJingSiDesktopFixture(t, nil)
	f.authorization.ToolScope, f.authorization.NetworkScope = desktop.authorization.ToolScope, desktop.authorization.NetworkScope
	f.capabilities, f.budget = []string{"approval", "browser_placement", "result_screenshot"}, 40
	return f
}

func (f *jingSiFixture) ask(key, conversation, goal string) {
	f.Helper()
	f.requestKey = key
	f.submit(goal, &jingsiruntime.ContextPackage{SessionRef: conversation, ClientTimezone: "Asia/Shanghai"})
}

const jingSiHostGoal = "打开 " + jingSiPageURL + " 并点击提交按钮"

// A second conversation never works on, or sees, a page of the first one,
// even at the same address; a rejected task leaves no page.
func TestJingSiHostPagesStayInTheirConversation(t *testing.T) {
	host := &jingSiHost{jingSiPage: jingSiPage{button: "提交"}}
	f := newJingSiHostFixture(t, host)
	f.ask("one", "session_a", jingSiHostGoal)
	first := pendingApproval(t, f.wait("approval_required"))
	host.waitPages(t, "page_1")
	firstExecution := f.executionID

	f.ask("two", "session_b", jingSiHostGoal)
	second := pendingApproval(t, f.wait("approval_required"))
	host.waitPages(t, "page_1", "page_2")
	host.set(func() {
		if index := slices.Index(host.used, "browser.snapshot page_2"); index < 0 || slices.ContainsFunc(host.used[index:], func(use string) bool { return strings.HasSuffix(use, "page_1") }) {
			t.Errorf("second conversation used %v", host.used)
		}
	})
	secondExecution := f.executionID

	f.executionID = firstExecution
	f.resolve(first.ID, "reject")
	f.wait("failed")
	host.waitPages(t, "page_2")

	f.executionID = secondExecution
	f.resolve(second.ID, "approve")
	f.wait("succeeded")
	if host.clicks != 1 || !slices.Contains(host.used, "browser.click page_2") {
		t.Fatalf("clicks %d on %v", host.clicks, host.used)
	}
	// The conversation can go on with its page, another one cannot.
	host.waitPages(t, "page_2")
	host.set(func() { host.done, host.used = false, nil })
	f.ask("three", "session_b", jingSiHostGoal)
	f.wait("approval_required")
	host.waitPages(t, "page_2")
}

// "The current page" is the one this conversation used last, with or without
// its address. Another conversation has none, whatever else is open.
func TestJingSiHostConversationGoesOnWithItsPage(t *testing.T) {
	host := &jingSiHost{jingSiPage: jingSiPage{button: "提交"}}
	f := newJingSiHostFixture(t, host)
	f.ask("one", "session_a", jingSiHostGoal)
	f.resolve(pendingApproval(t, f.wait("approval_required")).ID, "approve")
	f.wait("succeeded")
	for key, goal := range map[string]string{"two": "点击当前页面的提交按钮", "three": "在当前页面 " + jingSiPageURL + " 上点击提交按钮"} {
		host.set(func() { host.done, host.used = false, nil })
		f.ask(key, "session_a", goal)
		f.resolve(pendingApproval(t, f.wait("approval_required")).ID, "approve")
		f.wait("succeeded")
		host.waitPages(t, "page_1")
		if !slices.Contains(host.used, "browser.click page_1") {
			t.Fatalf("%s used %v", goal, host.used)
		}
	}
	host.set(func() { host.used = nil })
	f.ask("four", "session_b", "点击当前页面的提交按钮")
	status := f.wait("failed")
	if raw, _ := json.Marshal(status); !strings.Contains(string(raw), "请告诉我要打开的网址") || len(host.used) > 0 {
		t.Fatalf("status %s, used %v", raw, host.used)
	}
}

func TestJingSiHostTaskCanceledWhileWaitingClosesItsPage(t *testing.T) {
	host := &jingSiHost{jingSiPage: jingSiPage{button: "提交"}}
	f := newJingSiHostFixture(t, host)
	f.ask("one", "session_a", jingSiHostGoal)
	f.wait("approval_required")
	gatewayRuntimeCall(t, f.url+"/v1/executions:cancel", map[string]any{
		"protocol": jingsiruntime.Protocol, "kind": "execution.cancel.request", "request_id": "request_cancel", "authorization": f.authorization,
		"payload": map[string]any{"execution_id": f.executionID, "reason_code": "user_requested"},
	}, "")
	f.wait("canceled")
	host.waitPages(t)
}

func TestJingSiHostTaskReturnsAScreenshotOnlyWhenAsked(t *testing.T) {
	for _, asked := range []bool{true, false} {
		host := &jingSiHost{jingSiPage: jingSiPage{button: "提交"}}
		f := newJingSiHostFixture(t, host)
		if !asked {
			f.capabilities = f.capabilities[:2]
		}
		f.ask("one", "session_a", jingSiHostGoal)
		f.resolve(pendingApproval(t, f.wait("approval_required")).ID, "approve")
		raw, _ := json.Marshal(f.wait("succeeded")["result"].(map[string]any)["screenshot"])
		if !asked {
			if string(raw) != "null" || slices.ContainsFunc(host.used, func(use string) bool { return strings.HasPrefix(use, "browser.screenshot") }) {
				t.Fatalf("screenshot = %s", raw)
			}
			continue
		}
		var shot jingsiruntime.ResultScreenshot
		if err := json.Unmarshal(raw, &shot); err != nil || shot.MediaType != "image/jpeg" || !strings.HasPrefix(shot.Name, "网页结果-") {
			t.Fatalf("screenshot = %s", raw)
		}
		session, key, ok := decodeLinkObjectID(shot.ObjectRef)
		if !ok || session != "" {
			t.Fatalf("object = %q %q", session, key)
		}
		path := filepath.Join(f.root, key)
		content, err := os.ReadFile(path)
		if err != nil || int64(len(content)) != shot.SizeBytes {
			t.Fatalf("stored %d bytes, %v", len(content), err)
		}
		if _, err := jpeg.Decode(bytes.NewReader(content)); err != nil {
			t.Fatal(err)
		}
		if sum, _ := fileSHA256(path); sum != shot.SHA256 {
			t.Fatal("digest differs")
		}
	}
}

func TestJingSiHostPageRules(t *testing.T) {
	host := &jingSiHost{session: "session-a"}
	pages := newJingSiHostPages()
	pages.idle = 20 * time.Millisecond
	browser := func(name string) *jingSiHostBrowser {
		return &jingSiHostBrowser{adapter: host, pages: pages, conversation: name, execution: name, lasting: true}
	}
	a, b := browser("a"), browser("b")
	call := func(b *jingSiHostBrowser, tool string, args map[string]any) (browserautomation.Result, error) {
		return b.Call(t.Context(), tool, args)
	}
	if _, err := call(a, "browser.open", map[string]any{"url": jingSiPageURL}); err != nil {
		t.Fatal(err)
	}
	if listed, err := call(b, "browser.list_tabs", map[string]any{}); err != nil || len(listed.Pages) != 0 || strings.Contains(listed.Text, "page_1") {
		t.Fatalf("listed %+v, %v", listed, err)
	}
	for _, args := range []map[string]any{{"page_id": "page_1"}, {"page_id": "1"}, {}} {
		if _, err := call(b, "browser.focus", args); err == nil {
			t.Fatalf("focus %v reached another conversation's page", args)
		}
	}
	// A call that names no page stays on the conversation's own, not on the one in front.
	_, _ = call(b, "browser.open", map[string]any{"url": jingSiPageURL})
	host.set(func() { host.used = nil })
	if _, err := call(a, "browser.wait", map[string]any{}); err != nil || !slices.Equal(host.used, []string{"browser.wait page_1"}) {
		t.Fatalf("used %v, %v", host.used, err)
	}
	pages.keep(host, "a")
	host.waitPages(t, "page_2")
	// Page ids start over in a new browser session.
	host.set(func() { host.session = "session-b" })
	_, _ = call(a, "browser.list_tabs", map[string]any{})
	if pages.owns("b", "page_2") {
		t.Fatal("a page outlived its browser session")
	}
}
