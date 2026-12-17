package productsearch

import (
	"encoding/json"
	"errors"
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

// fakeExtension answers the Automation Script MCP tools product search uses.
type fakeExtension struct {
	mu         sync.Mutex
	installed  []any
	writes     []string
	reloads    int
	registered bool
	noTab      bool
	status     string
	value      map[string]any
	calls      []map[string]any
}

func (f *fakeExtension) tool(name string, args map[string]any) any {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch name {
	case "scripts_list":
		return map[string]any{"scripts": append([]any{map[string]any{"id": 1, "name": "Mail", "namespace": "sparkclaw.local.mail", "version": "1", "enabled": true}}, f.installed...)}
	case "scripts_write":
		code, _ := args["code"].(string)
		name := header(code, "name")
		f.writes = append(f.writes, name)
		f.installed = append(f.installed, map[string]any{"id": 10 + len(f.writes), "name": name, "namespace": header(code, "namespace"), "version": header(code, "version"), "enabled": true})
		f.registered = false
		return map[string]any{"script": map[string]any{"id": 10 + len(f.writes)}}
	case "tabs_list":
		tabs := []any{map[string]any{"tabId": 3, "url": "https://mail.qq.com/"}}
		if !f.noTab {
			tabs = append(tabs, map[string]any{"tabId": 5, "url": "https://search.jd.com/Search?keyword=x"}, map[string]any{"tabId": 4, "url": "https://www.jd.com/"})
		}
		return map[string]any{"tabs": tabs}
	case "tab_reload":
		f.reloads++
		f.registered = true
		return map[string]any{"tabId": args["tabId"]}
	case "script_handlers":
		if !f.registered {
			return map[string]any{"scripts": []any{}}
		}
		return map[string]any{"scripts": []any{map[string]any{"scriptId": 11, "frameId": 0, "handlers": []any{map[string]any{"name": "searchJd"}}}}}
	case "script_call":
		f.calls = append(f.calls, args)
		status := f.status
		if status == "" {
			status = "completed"
		}
		return map[string]any{"result": map[string]any{"status": status, "value": f.value}}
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

func jdValue() map[string]any {
	return map[string]any{"platform": "京东", "query": "罗技 G304", "searchUrl": "https://search.jd.com/Search?keyword=%E7%BD%97%E6%8A%80%20G304",
		"observedAt": "2026-12-16T08:00:00.000Z", "status": "ok", "source": "network", "items": []any{
			map[string]any{"id": "7571300", "title": "罗技 G304", "url": "https://item.jd.com/7571300.html", "price": 108, "priceText": "108", "priceLabel": "新人价", "currency": "CNY", "shop": "罗技G京东自营旗舰店", "sales": "300万+"},
		}}
}

// The first search installs the script, reloads the JD home tab (not the
// search page) and calls its handler with only the given terms.
func TestSearchInstallsScriptAndCallsHandler(t *testing.T) {
	fake := &fakeExtension{value: jdValue()}
	s := newService(t, fake)
	res, err := s.Search(t.Context(), JD, Query{Brand: " 罗技 ", Model: "G304"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != "ok" || len(res.Items) != 1 || res.Items[0].Price == nil || *res.Items[0].Price != 108 || res.Items[0].PriceLabel != "新人价" {
		t.Fatalf("result = %#v", res)
	}
	if len(fake.writes) != 1 || fake.writes[0] != "京东商品搜索（MCP）" || fake.reloads != 1 {
		t.Fatalf("writes %v reloads %d", fake.writes, fake.reloads)
	}
	call := fake.calls[0]
	params := call["params"].(map[string]any)
	if call["tabId"] != float64(4) || call["handler"] != "searchJd" || params["brand"] != "罗技" || params["model"] != "G304" || params["limit"] != float64(5) || params["name"] != nil {
		t.Fatalf("call = %#v", call)
	}
	// The next search reuses the installed script without a reload.
	if _, err := s.Search(t.Context(), JD, Query{Name: "鼠标", Limit: 50}); err != nil {
		t.Fatal(err)
	}
	if len(fake.writes) != 1 || fake.reloads != 1 || fake.calls[1]["params"].(map[string]any)["limit"] != float64(MaxLimit) {
		t.Fatalf("writes %v reloads %d call %#v", fake.writes, fake.reloads, fake.calls[1])
	}
}

func TestSearchFailures(t *testing.T) {
	code := func(err error) string {
		var e *Error
		if errors.As(err, &e) {
			return e.Code
		}
		return ""
	}
	s := newService(t, &fakeExtension{noTab: true})
	if _, err := s.Search(t.Context(), JD, Query{Name: "鼠标"}); code(err) != "shop_tab_missing" {
		t.Fatalf("no tab: %v", err)
	}
	if _, err := s.Search(t.Context(), JD, Query{}); code(err) != "shop_query_empty" {
		t.Fatalf("empty query: %v", err)
	}
	if _, err := s.Search(t.Context(), "amazon", Query{Name: "x"}); code(err) != "shop_platform_unknown" {
		t.Fatalf("unknown platform: %v", err)
	}
	s = newService(t, &fakeExtension{status: "timed_out"})
	if _, err := s.Search(t.Context(), JD, Query{Name: "鼠标"}); code(err) != "shop_timeout" {
		t.Fatalf("timeout: %v", err)
	}
	s = newService(t, &fakeExtension{value: map[string]any{"platform": "京东", "status": "login_required", "message": "请登录"}})
	res, err := s.Search(t.Context(), JD, Query{Name: "鼠标"})
	if err != nil || res.Status != "login_required" || res.Items == nil {
		t.Fatalf("login: %#v %v", res, err)
	}
}

func TestEmbeddedScripts(t *testing.T) {
	for id, site := range sites {
		if header(site.script, "namespace") != scriptNamespace || ScriptVersion(id) == "" || !strings.Contains(site.script, "handler: '"+site.handler+"'") {
			t.Fatalf("%s script does not match its site", id)
		}
	}
}
