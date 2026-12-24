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
	// onDemand: tab_open opens the JD tab; signedOut: the site sent it to
	// its sign-in page instead.
	onDemand  bool
	signedOut bool
	opens     int
	closed    []any
	// redirects: this many calls are cancelled by a navigation; toSignIn:
	// the navigation ends on the sign-in page.
	redirects int
	toSignIn  bool
	status    string
	value     map[string]any
	calls     []map[string]any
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
	case "tab_open":
		if !f.onDemand {
			return map[string]any{}
		}
		f.opens++
		if f.signedOut {
			return map[string]any{"tabId": 4, "url": "https://passport.jd.com/new/login.aspx", "opened": f.opens == 1, "granted": false, "managed": false}
		}
		f.noTab = false
		return map[string]any{"tabId": 4, "url": args["url"], "opened": true, "granted": false, "managed": true}
	case "tab_close":
		f.closed = append(f.closed, args["tabId"])
		f.noTab = true
		return map[string]any{"tabId": args["tabId"], "closed": true}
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
		if f.redirects > 0 {
			f.redirects--
			if f.toSignIn {
				f.noTab, f.signedOut = true, true
			}
			return map[string]any{"result": map[string]any{"status": "cancelled", "error": "Document navigated or reloaded"}}
		}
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
	s, err := New(Config{Endpoint: server.URL + "/mcp", TokenFile: token, Settle: 10 * time.Millisecond, Retry: time.Millisecond})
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

func TestSearchOpensThePlatformPageOnlyWhenNeeded(t *testing.T) {
	ext := &fakeExtension{noTab: true, onDemand: true, registered: true, installed: []any{map[string]any{"id": 11, "name": header(jdScript, "name"), "namespace": scriptNamespace, "version": header(jdScript, "version"), "enabled": true}},
		value: map[string]any{"platform": "jd", "status": "ok", "items": []any{}}}
	s := newService(t, ext)
	res, err := s.Search(t.Context(), JD, Query{Name: "鼠标"})
	if err != nil || res.Status != "ok" || ext.opens != 1 {
		t.Fatalf("on demand: %+v %v opens=%d", res, err, ext.opens)
	}
	if _, err := s.Search(t.Context(), JD, Query{Name: "鼠标"}); err != nil || ext.opens != 1 {
		t.Fatalf("an open page is reused: %v opens=%d", err, ext.opens)
	}
}

func TestSearchAsksTheOwnerToSignInAndContinuesAfterwards(t *testing.T) {
	ext := &fakeExtension{noTab: true, onDemand: true, signedOut: true, registered: true, installed: []any{map[string]any{"id": 11, "name": header(jdScript, "name"), "namespace": scriptNamespace, "version": header(jdScript, "version"), "enabled": true}},
		value: map[string]any{"platform": "jd", "status": "ok", "items": []any{}}}
	s := newService(t, ext)
	res, err := s.Search(t.Context(), JD, Query{Name: "鼠标"})
	if err != nil || res.Status != "login_required" || !strings.Contains(res.Message, "自行完成登录") || len(ext.calls) != 0 {
		t.Fatalf("signed out: %+v %v", res, err)
	}
	// The owner signed in: the site is back on its own origin and granted.
	ext.mu.Lock()
	ext.signedOut, ext.noTab = false, false
	ext.mu.Unlock()
	if res, err = s.Search(t.Context(), JD, Query{Name: "鼠标"}); err != nil || res.Status != "ok" {
		t.Fatalf("after sign-in: %+v %v", res, err)
	}
	ext.value = map[string]any{"platform": "jd", "status": "login_required", "message": "请在 Chrome 打开 searchUrl"}
	if res, err = s.Search(t.Context(), JD, Query{Name: "鼠标"}); err != nil || !strings.Contains(res.Message, "后端浏览器") {
		t.Fatalf("script sign-in status: %+v %v", res, err)
	}
}

func TestAPriceLookupPageIsReleasedWhenIdleAndReopenedWhenNeeded(t *testing.T) {
	ext := &fakeExtension{noTab: true, onDemand: true, registered: true, installed: []any{map[string]any{"id": 11, "name": header(jdScript, "name"), "namespace": scriptNamespace, "version": header(jdScript, "version"), "enabled": true}},
		value: map[string]any{"platform": "jd", "status": "ok", "items": []any{}}}
	s := newService(t, ext)
	s.config.Release = 150 * time.Millisecond
	closed := func() int {
		ext.mu.Lock()
		defer ext.mu.Unlock()
		return len(ext.closed)
	}
	// Searches that follow each other share the page.
	for range 2 {
		if _, err := s.Search(t.Context(), JD, Query{Name: "鼠标"}); err != nil {
			t.Fatal(err)
		}
		time.Sleep(80 * time.Millisecond)
	}
	if ext.opens != 1 || closed() != 0 {
		t.Fatalf("page was released between searches: opens=%d closed=%d", ext.opens, closed())
	}
	time.Sleep(300 * time.Millisecond)
	if closed() != 1 {
		t.Fatalf("idle page was not released: closed=%d", closed())
	}
	if _, err := s.Search(t.Context(), JD, Query{Name: "鼠标"}); err != nil || ext.opens != 2 {
		t.Fatalf("released page was not reopened: %v opens=%d", err, ext.opens)
	}
	// A page waiting for the owner's sign-in stays.
	ext.mu.Lock()
	ext.value = map[string]any{"platform": "jd", "status": "login_required"}
	ext.mu.Unlock()
	if _, err := s.Search(t.Context(), JD, Query{Name: "鼠标"}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	if closed() != 1 {
		t.Fatalf("a page waiting for sign-in was released: closed=%d", closed())
	}
}

func TestSearchFollowsAPageTheSiteRedirectsAfterOpening(t *testing.T) {
	installed := []any{map[string]any{"id": 11, "name": header(jdScript, "name"), "namespace": scriptNamespace, "version": header(jdScript, "version"), "enabled": true}}
	ok := map[string]any{"platform": "jd", "status": "ok", "items": []any{}}
	// The page reloaded once under the call: the search runs again.
	ext := &fakeExtension{registered: true, installed: installed, value: ok, redirects: 1}
	s := newService(t, ext)
	if res, err := s.Search(t.Context(), JD, Query{Name: "鼠标"}); err != nil || res.Status != "ok" || len(ext.calls) != 2 {
		t.Fatalf("after a reload: %+v %v calls=%d", res, err, len(ext.calls))
	}
	// Seen on a signed-out JD: the home page went to the sign-in page under the call.
	ext = &fakeExtension{noTab: true, onDemand: true, registered: true, installed: installed, value: ok, redirects: 1, toSignIn: true}
	s = newService(t, ext)
	res, err := s.Search(t.Context(), JD, Query{Name: "鼠标"})
	if err != nil || res.Status != "login_required" || len(ext.calls) != 1 {
		t.Fatalf("redirected to sign-in: %+v %v calls=%d", res, err, len(ext.calls))
	}
	// A page that keeps changing is an error, not an endless retry.
	ext = &fakeExtension{registered: true, installed: installed, value: ok, redirects: 9}
	s = newService(t, ext)
	if _, err := s.Search(t.Context(), JD, Query{Name: "鼠标"}); err == nil || len(ext.calls) != 3 {
		t.Fatalf("always changing: %v calls=%d", err, len(ext.calls))
	}
}
