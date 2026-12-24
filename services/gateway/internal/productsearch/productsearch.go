// Package productsearch looks products and their prices up on JD and Taobao
// in the host browser. The search is done by the 京东/淘宝商品搜索（MCP）
// userscripts (jd-product-search.user.js and taobao-product-search.user.js,
// built from automation-script/userscripts/product-search) through the same
// Automation Script MCP server the mail userscripts use: Gateway installs or
// updates the scripts, finds the granted JD or Taobao home tab, and calls
// the script's handler there. The managed extension opens neither site with
// the browser: the first search that needs one asks it to (tab_open). A site
// that wants a sign-in first is not an error: the search answers
// login_required with what the owner has to do, the page stays open in the
// backend browser, and the next search uses the session they signed in to.
// A price lookup is a one-off read, so the page does not stay: once no
// search has used it for Release, the page the extension opened is closed
// (tab_close). Searches that follow each other within that time share the
// loaded page.
// The script
// prefers the site's own search response and falls back to the result cards
// of a background search tab; it returns the platform's ranking with the
// displayed price, its condition and the shop.
package productsearch

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

//go:embed jd-product-search.user.js
var jdScript string

//go:embed taobao-product-search.user.js
var taobaoScript string

const scriptNamespace = "local.automation-script.product-search"

// Platform IDs.
const (
	JD     = "jd"
	Taobao = "taobao"
)

// MaxLimit is the most listings one search returns.
const MaxLimit = 20

type site struct {
	id      string
	label   string
	handler string
	script  string
	// home is the host of the tab the handler runs in; search hosts are
	// the background result pages.
	home  string
	hosts []string
}

var sites = map[string]site{
	JD:     {id: JD, label: "京东", handler: "searchJd", script: jdScript, home: "www.jd.com", hosts: []string{"www.jd.com", "search.jd.com"}},
	Taobao: {id: Taobao, label: "淘宝", handler: "searchTaobao", script: taobaoScript, home: "www.taobao.com", hosts: []string{"www.taobao.com", "s.taobao.com"}},
}

func header(script, key string) string {
	m := regexp.MustCompile(`(?m)^//\s*@` + key + `\s+(.+?)\s*$`).FindStringSubmatch(script)
	if m == nil {
		return ""
	}
	return m[1]
}

// ScriptVersion is the @version of a platform's embedded userscript.
func ScriptVersion(platform string) string { return header(sites[platform].script, "version") }

// Config points at the Automation Script MCP server in --http mode, as the
// mail scripts configuration does.
type Config struct {
	Endpoint   string
	TokenFile  string
	SocketPath string
	// Settle is how long a reloaded tab is given to register its handler.
	Settle time.Duration
	// CallTimeout bounds one search in the page (default 25 seconds, the
	// extension's limit).
	CallTimeout time.Duration
	// Release is how long a platform page stays open after its last search
	// (default 3 minutes).
	Release time.Duration
	// Retry is the pause before a search is tried again after its page
	// navigated under the call (default 3 seconds).
	Retry time.Duration
}

// Query is one product search. At least one term is needed.
type Query struct {
	Name          string `json:"name,omitempty"`
	Brand         string `json:"brand,omitempty"`
	Model         string `json:"model,omitempty"`
	Specification string `json:"specification,omitempty"`
	Keywords      string `json:"keywords,omitempty"`
	Limit         int    `json:"limit,omitempty"`
}

// Item is one listing as the platform shows it in its search results.
type Item struct {
	ID         string   `json:"id"`
	Title      string   `json:"title"`
	URL        string   `json:"url"`
	Price      *float64 `json:"price"`
	PriceText  string   `json:"priceText"`
	PriceLabel string   `json:"priceLabel"`
	Currency   string   `json:"currency"`
	Brand      string   `json:"brand"`
	Shop       string   `json:"shop"`
	Sales      string   `json:"sales"`
	Location   string   `json:"location"`
	Details    []string `json:"details"`
}

// Result is one search: status ok, no_results, login_required,
// verification_required or search_unavailable.
type Result struct {
	Platform   string `json:"platform"`
	Query      string `json:"query"`
	SearchURL  string `json:"searchUrl"`
	ObservedAt string `json:"observedAt"`
	Status     string `json:"status"`
	Source     string `json:"source"`
	Message    string `json:"message"`
	Items      []Item `json:"items"`
}

// Error is a search that could not run; Code is stable.
type Error struct {
	Code    string
	Message string
	// pageChanged: the page navigated or went away under the call, as a
	// page that was just opened does while the site redirects it.
	pageChanged bool
}

func (e *Error) Error() string { return e.Code + ": " + e.Message }

func fail(code, format string, args ...any) *Error {
	return &Error{Code: code, Message: fmt.Sprintf(format, args...)}
}

// Service runs product searches, one at a time per platform.
type Service struct {
	config Config
	mcp    *mcpSession
	locks  map[string]*sync.Mutex
	// releases counts the searches of a platform, so a release scheduled
	// before a later search does nothing. Guarded by the platform's lock.
	releases map[string]int
}

func New(config Config) (*Service, error) {
	endpoint, err := url.Parse(strings.TrimSpace(config.Endpoint))
	if err != nil || endpoint.Scheme != "http" || endpoint.User != nil {
		return nil, errors.New("product search MCP endpoint must be a loopback http URL")
	}
	if ip := net.ParseIP(endpoint.Hostname()); endpoint.Hostname() != "localhost" && (ip == nil || !ip.IsLoopback()) {
		return nil, errors.New("product search MCP endpoint must be a loopback http URL")
	}
	if strings.TrimSpace(config.TokenFile) == "" {
		return nil, errors.New("product search MCP token file is required")
	}
	for _, s := range sites {
		if header(s.script, "namespace") != scriptNamespace || header(s.script, "version") == "" {
			return nil, errors.New("embedded product search userscript has no version or the wrong namespace")
		}
	}
	if config.Settle <= 0 {
		config.Settle = 15 * time.Second
	}
	if config.Retry <= 0 {
		config.Retry = 3 * time.Second
	}
	if config.Release <= 0 {
		config.Release = 3 * time.Minute
	}
	if config.CallTimeout <= 0 || config.CallTimeout > 25*time.Second {
		config.CallTimeout = 25 * time.Second
	}
	client := &http.Client{}
	if config.SocketPath != "" {
		socket := config.SocketPath
		client.Transport = &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var dialer net.Dialer
			return dialer.DialContext(ctx, "unix", socket)
		}}
	}
	locks := map[string]*sync.Mutex{}
	for id := range sites {
		locks[id] = &sync.Mutex{}
	}
	return &Service{config: config, mcp: &mcpSession{endpoint: endpoint.String(), tokenFile: config.TokenFile, http: client}, locks: locks, releases: map[string]int{}}, nil
}

// Search looks q up on platform.
func (s *Service) Search(ctx context.Context, platform string, q Query) (Result, error) {
	site, ok := sites[platform]
	if !ok {
		return Result{}, fail("shop_platform_unknown", "不支持的平台 %q", platform)
	}
	params := map[string]any{}
	for key, value := range map[string]string{"name": q.Name, "brand": q.Brand, "model": q.Model, "specification": q.Specification, "keywords": q.Keywords} {
		if value = strings.TrimSpace(value); value != "" {
			params[key] = truncate(value, 200)
		}
	}
	if len(params) == 0 {
		return Result{}, fail("shop_query_empty", "商品名称、品牌、型号、规格或关键词至少要有一项")
	}
	params["limit"] = min(max(q.Limit, 1), MaxLimit)
	if q.Limit == 0 {
		params["limit"] = 5
	}
	lock := s.locks[platform]
	lock.Lock()
	defer lock.Unlock()
	// A search in progress keeps the page: an earlier release is void.
	s.releases[platform]++
	setup, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	var (
		result Result
		called bool
		err    error
	)
	// A page that was just opened may still be redirected by its site (seen
	// on a signed-out JD: home, a risk check, then the sign-in page within
	// seconds), which cancels a call that began on the first document. The
	// search is then tried again on whatever page is there.
	for attempt := 0; ; attempt++ {
		result, called, err = s.searchOnce(setup, site, params)
		var problem *Error
		if attempt == 2 || !errors.As(err, &problem) || !problem.pageChanged {
			break
		}
		select {
		case <-setup.Done():
			return Result{}, fail("shop_timeout", "%s搜索超时", site.label)
		case <-time.After(s.config.Retry):
		}
	}
	// A page the owner has to sign in or pass a check on stays for them.
	if called && (err != nil || (result.Status != "login_required" && result.Status != "verification_required")) {
		s.releaseLater(site, s.releases[platform])
	}
	return result, err
}

// searchOnce runs the search on the platform's page, opening it when it is
// not there. called says the page's script was called.
func (s *Service) searchOnce(ctx context.Context, site site, params map[string]any) (result Result, called bool, err error) {
	scriptID, written, err := s.ensureScript(ctx, site)
	if err != nil {
		return Result{}, false, fail("shop_unavailable", "无法在浏览器中安装%s商品搜索脚本：%v", site.label, err)
	}
	tabID, problem := s.tabFor(ctx, site)
	if problem != nil && problem.Code == "shop_tab_missing" {
		var waiting *Result
		if tabID, waiting, problem = s.openTab(ctx, site); waiting != nil {
			return *waiting, false, nil
		}
	}
	if problem != nil {
		return Result{}, false, problem
	}
	if problem := s.ready(ctx, site, tabID, scriptID, written); problem != nil {
		return Result{}, false, problem
	}
	result, err = s.call(ctx, site, tabID, scriptID, params)
	return result, true, err
}

// releaseLater closes the platform page once Release passed without another
// search. The extension closes only a page it opened on demand; a page the
// owner opened, or an extension without tab_close, refuses and keeps it.
func (s *Service) releaseLater(site site, search int) {
	time.AfterFunc(s.config.Release, func() {
		lock := s.locks[site.id]
		lock.Lock()
		defer lock.Unlock()
		if s.releases[site.id] != search {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		// The page as it is now: its tab may have been replaced since, and a
		// page that left the platform for a sign-in is not found and stays.
		tabID, problem := s.tabFor(ctx, site)
		if problem != nil {
			return
		}
		_ = s.mcp.tool(ctx, "tab_close", map[string]any{"tabId": tabID}, 30*time.Second, &struct{}{})
	})
}

type tab struct {
	TabID int64  `json:"tabId"`
	URL   string `json:"url"`
}

// tabFor picks the granted tab of the platform the handler runs in: its
// home page first, else any of its pages.
func (s *Service) tabFor(ctx context.Context, site site) (int64, *Error) {
	var tabs struct {
		Tabs []tab `json:"tabs"`
	}
	if err := s.mcp.tool(ctx, "tabs_list", nil, 30*time.Second, &tabs); err != nil {
		return 0, fail("shop_unavailable", "无法连接浏览器扩展：%v", err)
	}
	sort.Slice(tabs.Tabs, func(i, j int) bool { return tabs.Tabs[i].TabID < tabs.Tabs[j].TabID })
	var fallback int64
	for _, t := range tabs.Tabs {
		u, err := url.Parse(t.URL)
		if err != nil || u.Scheme != "https" {
			continue
		}
		if u.Hostname() == site.home {
			return t.TabID, nil
		}
		if fallback == 0 && contains(site.hosts, u.Hostname()) {
			fallback = t.TabID
		}
	}
	if fallback != 0 {
		return fallback, nil
	}
	return 0, fail("shop_tab_missing", "后端浏览器里没有已授权的%s页面。", site.label)
}

// openTab asks the extension for the platform's home page when a search
// needs it and no tab is there, and waits for the page to be granted. A
// page the site sent to its sign-in page is never granted: that is a
// login_required result, not a failure.
func (s *Service) openTab(ctx context.Context, site site) (int64, *Result, *Error) {
	missing := fail("shop_tab_missing", "后端浏览器里没有已授权的%s页面。", site.label)
	var opened struct {
		TabID   int64  `json:"tabId"`
		URL     string `json:"url"`
		Managed bool   `json:"managed"`
	}
	open := func() bool {
		opened.TabID = 0
		err := s.mcp.tool(ctx, "tab_open", map[string]any{"url": "https://" + site.home + "/"}, 30*time.Second, &opened)
		return err == nil && opened.TabID > 0
	}
	signIn := func() *Result {
		return &Result{Platform: site.id, SearchURL: opened.URL, ObservedAt: time.Now().UTC().Format(time.RFC3339),
			Status: "login_required", Message: ownerMessage(site, "login_required"), Items: []Item{}}
	}
	// An extension without tab_open keeps the page open itself.
	if !open() {
		return 0, nil, missing
	}
	// The page opened for the platform is already on another origin.
	if !opened.Managed {
		return 0, signIn(), nil
	}
	deadline := time.Now().Add(s.config.Settle)
	for {
		tabID, problem := s.tabFor(ctx, site)
		if problem == nil {
			return tabID, nil, nil
		}
		if problem.Code != "shop_tab_missing" {
			return 0, nil, problem
		}
		if !time.Now().Before(deadline) {
			break
		}
		select {
		case <-ctx.Done():
			return 0, nil, missing
		case <-time.After(time.Second):
		}
	}
	if open() && !opened.Managed {
		return 0, signIn(), nil
	}
	return 0, nil, missing
}

// ownerMessage says what the owner has to do for a status only they can
// clear; nothing is asked of them before a search needs the site.
func ownerMessage(site site, status string) string {
	switch status {
	case "login_required":
		return fmt.Sprintf("%s需要登录后才能查询价格。请在后端浏览器已打开的%s页面自行完成登录；登录后下次查询会直接使用该登录态，无需其他操作。", site.label, site.label)
	case "verification_required":
		return fmt.Sprintf("%s要求完成安全验证。请在后端浏览器已打开的%s页面自行完成验证；完成后下次查询会自动继续。", site.label, site.label)
	}
	return ""
}

// ready makes sure the tab runs this version of the script, reloading it
// once when the script was installed or its handler is missing.
func (s *Service) ready(ctx context.Context, site site, tabID, scriptID int64, written bool) *Error {
	if written {
		if err := s.mcp.tool(ctx, "tab_reload", map[string]any{"tabId": tabID}, 30*time.Second, &struct{}{}); err != nil {
			return fail("shop_unavailable", "无法重新加载%s页面：%v", site.label, err)
		}
	}
	if s.awaitHandler(ctx, site, tabID, scriptID) {
		return nil
	}
	// A document from before the grant or the install has no channel; one reload brings it.
	if !written {
		if err := s.mcp.tool(ctx, "tab_reload", map[string]any{"tabId": tabID}, 30*time.Second, &struct{}{}); err != nil {
			return fail("shop_unavailable", "无法重新加载%s页面：%v", site.label, err)
		}
		if s.awaitHandler(ctx, site, tabID, scriptID) {
			return nil
		}
	}
	return fail("shop_script_unavailable", "%s页面没有加载商品搜索脚本。", site.label)
}

func (s *Service) call(ctx context.Context, site site, tabID, scriptID int64, params map[string]any) (Result, error) {
	var out struct {
		Result struct {
			Status string          `json:"status"`
			Error  any             `json:"error"`
			Value  json.RawMessage `json:"value"`
		} `json:"result"`
	}
	args := map[string]any{"tabId": tabID, "scriptId": scriptID, "handler": site.handler, "params": params, "timeoutMs": s.config.CallTimeout.Milliseconds()}
	if err := s.mcp.tool(ctx, "script_call", args, s.config.CallTimeout+10*time.Second, &out); err != nil {
		if ctx.Err() != nil {
			return Result{}, fail("shop_timeout", "%s搜索超时", site.label)
		}
		return Result{}, fail("shop_call_failed", "调用%s商品搜索脚本失败：%v", site.label, err)
	}
	switch out.Result.Status {
	case "completed":
	case "timed_out":
		return Result{}, fail("shop_timeout", "%s搜索超时", site.label)
	default:
		problem := fail("shop_call_failed", "%s商品搜索脚本没有完成（%s）：%v", site.label, out.Result.Status, out.Result.Error)
		problem.pageChanged = out.Result.Status == "cancelled" || out.Result.Status == "failed"
		return Result{}, problem
	}
	var result Result
	if err := json.Unmarshal(out.Result.Value, &result); err != nil || result.Status == "" {
		return Result{}, fail("shop_call_failed", "%s商品搜索脚本返回了无法识别的结果", site.label)
	}
	if result.Items == nil {
		result.Items = []Item{}
	}
	if message := ownerMessage(site, result.Status); message != "" {
		result.Message = message
	}
	return result, nil
}

// ensureScript installs the platform's embedded userscript, or updates an
// installed one of another version. written says the tab must load it again.
func (s *Service) ensureScript(ctx context.Context, site site) (id int64, written bool, err error) {
	name := header(site.script, "name")
	var list struct {
		Scripts []struct {
			ID        int64  `json:"id"`
			Name      string `json:"name"`
			Namespace string `json:"namespace"`
			Version   string `json:"version"`
			Enabled   bool   `json:"enabled"`
		} `json:"scripts"`
	}
	if err := s.mcp.tool(ctx, "scripts_list", nil, 30*time.Second, &list); err != nil {
		return 0, false, err
	}
	for _, script := range list.Scripts {
		if script.Namespace != scriptNamespace || script.Name != name {
			continue
		}
		if script.Version == header(site.script, "version") && script.Enabled {
			return script.ID, false, nil
		}
		id = script.ID
	}
	args := map[string]any{"code": site.script, "enabled": true}
	if id > 0 {
		args["id"] = id
	}
	var out struct {
		Script struct {
			ID int64 `json:"id"`
		} `json:"script"`
	}
	if err := s.mcp.tool(ctx, "scripts_write", args, 30*time.Second, &out); err != nil {
		return 0, false, err
	}
	if out.Script.ID <= 0 {
		return 0, false, errors.New("scripts_write returned no script id")
	}
	return out.Script.ID, true, nil
}

// awaitHandler waits up to Settle for the tab to register the handler of
// this script.
func (s *Service) awaitHandler(ctx context.Context, site site, tabID, scriptID int64) bool {
	deadline := time.Now().Add(s.config.Settle)
	for {
		var out struct {
			Scripts []struct {
				ScriptID int64 `json:"scriptId"`
				FrameID  int64 `json:"frameId"`
				Handlers []struct {
					Name string `json:"name"`
				} `json:"handlers"`
			} `json:"scripts"`
		}
		if err := s.mcp.tool(ctx, "script_handlers", map[string]any{"tabId": tabID}, 30*time.Second, &out); err == nil {
			for _, script := range out.Scripts {
				if script.ScriptID != scriptID || script.FrameID != 0 {
					continue
				}
				for _, h := range script.Handlers {
					if h.Name == site.handler {
						return true
					}
				}
			}
		}
		if !time.Now().Before(deadline) {
			return false
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(time.Second):
		}
	}
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}
