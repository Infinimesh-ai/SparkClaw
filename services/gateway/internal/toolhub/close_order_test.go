package toolhub

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/browserautomation"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/config"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
)

// managedBrowserAdapter records session releases and closes in order.
type managedBrowserAdapter struct {
	mu         sync.Mutex
	events     []string
	closeCalls int
}

func (*managedBrowserAdapter) Health(context.Context, map[string]any) (browserautomation.Result, error) {
	return browserautomation.Result{Output: map[string]any{"ok": true}}, nil
}

func (*managedBrowserAdapter) Call(_ context.Context, tool string, _ map[string]any) (browserautomation.Result, error) {
	if tool == "browser.list_tabs" {
		return browserautomation.Result{Pages: []any{map[string]any{"page_id": "page_3", "selected": true}}}, nil
	}
	return browserautomation.Result{}, nil
}

func (*managedBrowserAdapter) ReadPage(context.Context, string, map[string]any) (browserautomation.PageReadResult, error) {
	return browserautomation.PageReadResult{}, nil
}

func (a *managedBrowserAdapter) Close() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.closeCalls++
	a.events = append(a.events, "close")
	return nil
}

func (a *managedBrowserAdapter) ReleaseSession(args map[string]any) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.events = append(a.events, "release:"+browserAutomationStringValue(args["browser_profile_id"]))
	return nil
}

// The hub releases its managed browser windows before it closes the browser
// adapter, and a closed hub opens no further window.
func TestCloseReleasesManagedBrowserWindowsBeforeAdapterClose(t *testing.T) {
	cfg := config.Default()
	cfg.Tools.BrowserAutomation.Enabled = true
	adapter := &managedBrowserAdapter{}
	hub := New(cfg, store.NewMemoryStore()).WithBrowserAutomationAdapter(adapter)
	windows := hub.ManagedBrowserWindows()
	for _, bindingID := range []string{"bind-a", "bind-b"} {
		if err := windows.Open(t.Context(), "owner-a", bindingID, "https://liteapp.weixin.qq.com/q/"+bindingID, time.Time{}); err != nil {
			t.Fatal(err)
		}
	}
	if err := hub.Close(); err != nil {
		t.Fatal(err)
	}
	adapter.mu.Lock()
	events := append([]string(nil), adapter.events...)
	adapter.mu.Unlock()
	if len(events) != 3 || events[2] != "close" {
		t.Fatalf("shutdown events = %#v, want two releases then close", events)
	}
	if err := hub.Close(); err != nil {
		t.Fatal(err)
	}
	adapter.mu.Lock()
	defer adapter.mu.Unlock()
	if len(adapter.events) != len(events) || adapter.closeCalls != 1 {
		t.Fatalf("repeated shutdown was not idempotent: %#v close_calls=%d", adapter.events, adapter.closeCalls)
	}
	if err := windows.Open(t.Context(), "owner-a", "bind-c", "https://liteapp.weixin.qq.com/q/c", time.Time{}); err == nil {
		t.Fatal("a closed hub opened a managed browser window")
	}
}

func browserAutomationStringValue(value any) string {
	if value == nil {
		return ""
	}
	if text, ok := value.(string); ok {
		return text
	}
	return fmt.Sprint(value)
}
