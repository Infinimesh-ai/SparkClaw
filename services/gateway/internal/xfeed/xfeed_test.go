package xfeed

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeExtension answers the Automation Script MCP tools the feed uses.
type fakeExtension struct {
	mu        sync.Mutex
	installed map[string]any // the script scripts_list reports, nil when none
	writes    int
	reloads   int
	// registered is whether the X tab's document has the handler.
	registered bool
	noTab      bool
	callError  string
	calls      []map[string]any
}

func (f *fakeExtension) tool(name string, args map[string]any) any {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch name {
	case "scripts_list":
		scripts := []any{map[string]any{"id": 1, "name": "Mail", "namespace": "sparkclaw.local.mail", "version": "1.14", "enabled": true}}
		if f.installed != nil {
			scripts = append(scripts, f.installed)
		}
		return map[string]any{"scripts": scripts}
	case "scripts_write":
		f.writes++
		code, _ := args["code"].(string)
		if !strings.Contains(code, "@namespace    "+scriptNamespace) {
			panic("unexpected script")
		}
		f.installed = map[string]any{"id": 9, "namespace": scriptNamespace, "version": ScriptVersion(), "enabled": true}
		f.registered = false
		return map[string]any{"script": map[string]any{"id": 9}, "created": true}
	case "tabs_list":
		tabs := []any{map[string]any{"tabId": 3, "url": "https://mail.google.com/mail/u/0/", "title": "Gmail"}}
		if !f.noTab {
			tabs = append(tabs, map[string]any{"tabId": 4, "url": "https://x.com/home", "title": "X"})
		}
		return map[string]any{"tabs": tabs}
	case "tab_reload":
		f.reloads++
		f.registered = true
		return map[string]any{"tabId": args["tabId"], "loadId": "l"}
	case "script_handlers":
		if !f.registered {
			return map[string]any{"scripts": []any{}}
		}
		return map[string]any{"scripts": []any{map[string]any{"scriptId": 9, "frameId": 0, "handlers": []any{map[string]any{"name": handlerName}}}}}
	case "script_call":
		f.calls = append(f.calls, args)
		if f.callError != "" {
			return map[string]any{"result": map[string]any{"status": "failed", "error": f.callError}}
		}
		return map[string]any{"result": map[string]any{"status": "completed", "value": map[string]any{"count": 2, "posts": []any{
			map[string]any{"id": "1", "author": "A", "handle": "@a", "publishedAt": "2026-12-04T01:00:00.000Z", "text": "hello", "url": "https://x.com/a/status/1",
				"avatar": "https://pbs.twimg.com/profile_images/1/a_normal.jpg", "media": []any{"https://pbs.twimg.com/media/X?format=jpg", "https://evil.example/x.jpg"}, "likes": "1.2K"},
			map[string]any{"id": "2", "author": "B", "handle": "@b", "publishedAt": "2026-12-04T02:00:00.000Z", "text": "world", "url": "https://evil.example/b/status/2"},
		}}}}
	}
	return map[string]any{}
}

func (f *fakeExtension) serve(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != "Bearer secret" {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	raw, _ := io.ReadAll(r.Body)
	var request struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Params struct {
			Name      string         `json:"name"`
			Arguments map[string]any `json:"arguments"`
		} `json:"params"`
	}
	_ = json.Unmarshal(raw, &request)
	if len(request.ID) == 0 {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	var result any = map[string]any{}
	switch request.Method {
	case "initialize":
		w.Header().Set("Mcp-Session-Id", "session")
		result = map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{}, "serverInfo": map[string]any{"name": "violentmonkey", "version": "0.2.0"}}
	case "tools/call":
		result = map[string]any{"content": []any{}, "structuredContent": f.tool(request.Params.Name, request.Params.Arguments)}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": request.ID, "result": result})
}

func newService(t *testing.T, fake *fakeExtension) *Service {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(fake.serve))
	t.Cleanup(server.Close)
	token := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(token, []byte("secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := New(Config{Endpoint: server.URL + "/mcp", TokenFile: token, Settle: 10 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestEmbeddedScriptHeader(t *testing.T) {
	if ScriptVersion() == "" || header("namespace") != scriptNamespace || !strings.Contains(userscript, handlerName) {
		t.Fatalf("embedded userscript header: version %q namespace %q", ScriptVersion(), header("namespace"))
	}
}

func TestFeedInstallsScriptAndReadsPosts(t *testing.T) {
	fake := &fakeExtension{}
	s := newService(t, fake)
	first := s.Feed(false)
	if !first.Refreshing || len(first.Posts) != 0 || first.Source != "x_for_you" {
		t.Fatalf("first snapshot = %+v", first)
	}
	s.wait()
	got := s.Feed(false)
	if got.Refreshing || got.Error != nil || got.FetchedAt == nil {
		t.Fatalf("snapshot after read = %+v", got)
	}
	// The post linking off X is dropped, as is media off pbs.twimg.com.
	if len(got.Posts) != 1 || got.Posts[0].ID != "1" || len(got.Posts[0].Media) != 1 || got.Posts[0].Likes != "1.2K" || got.Posts[0].PublishedAt == "" {
		t.Fatalf("posts = %+v", got.Posts)
	}
	if fake.writes != 1 || fake.reloads != 1 || len(fake.calls) != 1 {
		t.Fatalf("writes %d reloads %d calls %d", fake.writes, fake.reloads, len(fake.calls))
	}
	params := fake.calls[0]["params"].(map[string]any)
	if params["fresh"] != true || params["limit"].(float64) != 30 || fake.calls[0]["scriptId"].(float64) != 9 {
		t.Fatalf("script_call args = %+v", fake.calls[0])
	}
	// A fresh result is not read again unless asked; a refresh within MinGap is not started.
	if s.Feed(false).Refreshing || s.Feed(true).Refreshing {
		t.Fatal("a read started within the gap")
	}
}

func TestFeedReloadsATabWithoutHandlers(t *testing.T) {
	fake := &fakeExtension{installed: map[string]any{"id": 9, "namespace": scriptNamespace, "version": ScriptVersion(), "enabled": true}}
	s := newService(t, fake)
	s.Feed(false)
	s.wait()
	got := s.Feed(false)
	if got.Error != nil || len(got.Posts) != 1 || fake.writes != 0 || fake.reloads != 1 {
		t.Fatalf("snapshot %+v writes %d reloads %d", got, fake.writes, fake.reloads)
	}
}

func TestFeedKeepsPostsAndReportsAFailedRead(t *testing.T) {
	fake := &fakeExtension{registered: true, installed: map[string]any{"id": 9, "namespace": scriptNamespace, "version": ScriptVersion(), "enabled": true}}
	s := newService(t, fake)
	s.config.MinGap = time.Nanosecond
	s.Feed(false)
	s.wait()
	fake.mu.Lock()
	fake.callError = "请在已登录的 X 主页选中「为你推荐」（For you），加载后重试。"
	fake.mu.Unlock()
	s.Feed(true)
	s.wait()
	got := s.Feed(false)
	if got.Error == nil || got.Error.Code != "x_signed_out" || len(got.Posts) != 1 {
		t.Fatalf("snapshot = %+v", got)
	}
}

func TestFeedWithoutAnXTab(t *testing.T) {
	fake := &fakeExtension{noTab: true}
	s := newService(t, fake)
	s.Feed(false)
	s.wait()
	if got := s.Feed(false); got.Error == nil || got.Error.Code != "x_tab_missing" {
		t.Fatalf("snapshot = %+v", got)
	}
}
