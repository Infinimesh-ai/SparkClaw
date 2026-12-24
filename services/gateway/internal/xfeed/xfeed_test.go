package xfeed

import (
	"encoding/json"
	"fmt"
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

// fakeExtension answers the Automation Script MCP tools the feed uses, with
// a userscript that serves the timeline and replies page by page.
type fakeExtension struct {
	// open is what tab_open does when no X tab is there: "" (an extension
	// without the tool), "opens" or "sign_in".
	open string
	mu        sync.Mutex
	installed map[string]any // the script scripts_list reports, nil when none
	writes    int
	reloads   int
	// registered is whether the X tabs' documents have the handlers.
	registered bool
	noTab      bool
	twoTabs    bool
	// callError fails every call with this script error; status overrides "failed".
	callError string
	status    string
	// cancelOnce answers the next replies call as a page that went to a new document.
	cancelOnce bool
	// loadingCalls answers this many calls as X still rendering its home page.
	loadingCalls int
	// timelinePages is how many timeline pages X has (default 3).
	timelinePages int
	morePage      int
	// replyBlock holds xfeedReply calls until it is closed; sent counts the replies posted.
	replyBlock chan struct{}
	sent       int
	calls         []map[string]any
}

func post(id string) map[string]any {
	return map[string]any{"id": id, "author": "A" + id, "handle": "@a", "publishedAt": "2026-12-04T01:00:00.000Z", "text": "post " + id,
		"url": "https://x.com/a/status/" + id, "avatar": "https://pbs.twimg.com/profile_images/1/a_normal.jpg",
		"media": []any{map[string]any{"type": "photo", "url": "https://pbs.twimg.com/media/X.jpg"}, map[string]any{"type": "photo", "url": "https://evil.example/x.jpg"}}, "likes": "1.2K"}
}

func (f *fakeExtension) timeline(fresh bool) map[string]any {
	pages := f.timelinePages
	if pages == 0 {
		pages = 3
	}
	if fresh {
		f.morePage = 0
	} else {
		f.morePage++
	}
	var posts []any
	for i := 0; i < 12; i++ {
		posts = append(posts, post(fmt.Sprint(f.morePage*100+i+1)))
	}
	// A post linking off X is dropped by Gateway.
	posts = append(posts, map[string]any{"id": "999", "url": "https://evil.example/b/status/999"})
	return map[string]any{"posts": posts, "hasMore": f.morePage+1 < pages, "pages": 1}
}

func (f *fakeExtension) replies(id string, known int) map[string]any {
	var replies []any
	for thread := 0; thread < 10; thread++ {
		top := fmt.Sprintf("%d%02d0", known+1, thread)
		r := post(top)
		r["replyTo"], r["threadId"], r["depth"] = id, top, 0
		follow := post(top[:len(top)-1] + "1")
		follow["replyTo"], follow["threadId"], follow["depth"], follow["moreInX"] = top, top, 1, thread == 0
		replies = append(replies, r, follow)
	}
	return map[string]any{"focal": post(id), "replies": replies, "pages": known + 1, "hasMore": known+1 < 2}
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
		if f.twoTabs {
			tabs = append(tabs, map[string]any{"tabId": 7, "url": "https://x.com/i/status/1", "title": "X"})
		}
		return map[string]any{"tabs": tabs}
	case "tab_open":
		switch f.open {
		case "sign_in":
			return map[string]any{"tabId": 4, "url": "https://x.com/i/flow/login", "opened": true, "granted": false, "managed": false}
		case "opens":
			f.noTab = false
			return map[string]any{"tabId": 4, "url": args["url"], "opened": true, "granted": false, "managed": true}
		}
		return map[string]any{}
	case "tab_reload":
		f.reloads++
		f.registered = true
		return map[string]any{"tabId": args["tabId"], "loadId": "l"}
	case "script_handlers":
		if !f.registered {
			return map[string]any{"scripts": []any{}}
		}
		return map[string]any{"scripts": []any{map[string]any{"scriptId": 9, "frameId": 0, "handlers": []any{
			map[string]any{"name": timelineHandler}, map[string]any{"name": repliesHandler}, map[string]any{"name": replyHandler}}}}}
	case "script_call":
		f.calls = append(f.calls, args)
		if block := f.replyBlock; block != nil && args["handler"] == replyHandler {
			f.mu.Unlock()
			<-block
			f.mu.Lock()
		}
		params, _ := args["params"].(map[string]any)
		if f.loadingCalls > 0 {
			f.loadingCalls--
			return map[string]any{"result": map[string]any{"status": "failed", "error": "x_loading: X 首页还没加载出来，请稍后再试。"}}
		}
		if f.callError != "" || f.status != "" {
			status := f.status
			if status == "" {
				status = "failed"
			}
			return map[string]any{"result": map[string]any{"status": status, "error": f.callError}}
		}
		switch args["handler"] {
		case timelineHandler:
			return map[string]any{"result": map[string]any{"status": "completed", "value": f.timeline(params["fresh"] == true)}}
		case repliesHandler:
			if f.cancelOnce {
				f.cancelOnce = false
				return map[string]any{"result": map[string]any{"status": "failed", "error": "x_navigating: 正在打开推文页面。"}}
			}
			return map[string]any{"result": map[string]any{"status": "completed", "value": f.replies(params["id"].(string), int(params["pages"].(float64)))}}
		case replyHandler:
			f.sent++
			r := post(fmt.Sprint(9000 + f.sent))
			r["text"], r["replyTo"] = params["text"], params["id"]
			return map[string]any{"result": map[string]any{"status": "completed", "value": map[string]any{"reply": r}}}
		}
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
	// Media downloads answer 404 without leaving the machine.
	cdn := &http.Client{Transport: roundTrip(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusNotFound, Body: io.NopCloser(strings.NewReader("")), Header: http.Header{}}, nil
	})}
	s, err := New(Config{Endpoint: server.URL + "/mcp", TokenFile: token, Settle: 10 * time.Millisecond, Media: MediaConfig{Dir: t.TempDir(), Client: cdn}})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func ready() map[string]any {
	return map[string]any{"id": 9, "namespace": scriptNamespace, "version": ScriptVersion(), "enabled": true}
}

func (f *fakeExtension) set(change func(*fakeExtension)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	change(f)
}

func (f *fakeExtension) handlerCalls(handler string) []map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []map[string]any
	for _, c := range f.calls {
		if c["handler"] == handler {
			out = append(out, c)
		}
	}
	return out
}

func TestEmbeddedScriptHeader(t *testing.T) {
	for _, want := range []string{timelineHandler, repliesHandler, "@run-at       document-start", "@inject-into  page"} {
		if !strings.Contains(userscript, want) {
			t.Fatalf("embedded userscript lacks %q", want)
		}
	}
	if ScriptVersion() == "" || header("namespace") != scriptNamespace {
		t.Fatalf("embedded userscript header: version %q namespace %q", ScriptVersion(), header("namespace"))
	}
}

func TestFeedReadsTheFirstPageThenPagesFromWhatItHolds(t *testing.T) {
	fake := &fakeExtension{}
	s := newService(t, fake)
	first := s.Feed(FeedArgs{})
	if !first.Refreshing || !first.Loading || len(first.Posts) != 0 || first.Source != "x_for_you" {
		t.Fatalf("first snapshot = %+v", first)
	}
	s.wait()
	if fake.writes != 1 || fake.reloads != 1 {
		t.Fatalf("writes %d reloads %d", fake.writes, fake.reloads)
	}
	gen := s.Feed(FeedArgs{}).Generation
	got := s.Feed(FeedArgs{Generation: gen})
	// 12 posts held (the one linking off X dropped): a page of 10, more to come.
	if got.Refreshing || got.Error != nil || got.FetchedAt == nil || gen < int(time.Now().Unix())-60 || got.Offset != 0 || len(got.Posts) != PageSize ||
		got.Next != PageSize || !got.HasMore || got.Posts[0].ID != "1" || len(got.Posts[0].Media) != 1 ||
		!IsMediaKey(got.Posts[0].Media[0].Thumb) || !IsMediaKey(got.Posts[0].AvatarKey) {
		t.Fatalf("first page = %+v", got)
	}
	// That page ends 2 posts before the end: the next X page was asked for in the background.
	s.wait()
	if calls := fake.handlerCalls(timelineHandler); len(calls) != 2 || calls[1]["params"].(map[string]any)["fresh"] != false {
		t.Fatalf("timeline calls = %+v", calls)
	}
	second := s.Feed(FeedArgs{Generation: gen, After: got.Next})
	if second.Offset != 10 || len(second.Posts) != PageSize || second.Posts[2].ID != "101" || !second.HasMore {
		t.Fatalf("second page = %+v", second)
	}
	s.wait()
	// X's third page says it has no more.
	last := s.Feed(FeedArgs{Generation: gen, After: 30})
	if len(last.Posts) != 6 || last.HasMore || last.Loading {
		t.Fatalf("last page = %+v", last)
	}
	if n := len(fake.handlerCalls(timelineHandler)); n != 3 {
		t.Fatalf("timeline calls = %d, want 3", n)
	}
}

func TestFeedRefreshStartsANewGeneration(t *testing.T) {
	fake := &fakeExtension{registered: true, installed: ready()}
	s := newService(t, fake)
	s.config.MinGap = time.Nanosecond
	s.Feed(FeedArgs{})
	s.wait()
	gen := s.Feed(FeedArgs{}).Generation
	// Two refreshes in a row are one read.
	if a, b := s.Feed(FeedArgs{Generation: gen, Refresh: true}), s.Feed(FeedArgs{Generation: gen, Refresh: true}); !a.Refreshing || !b.Refreshing || len(a.Posts) == 0 {
		t.Fatalf("refreshing snapshots = %+v %+v", a, b)
	}
	s.wait()
	if n := len(fake.handlerCalls(timelineHandler)); n != 3 { // the first read, its next page, one refresh
		t.Fatalf("timeline calls = %d", n)
	}
	// A phone still on the first generation starts over at the top of the new one.
	got := s.Feed(FeedArgs{Generation: gen, After: 10})
	if got.Generation <= gen || got.Offset != 0 || got.Posts[0].ID != "1" {
		t.Fatalf("snapshot after refresh = %+v", got)
	}
}

func TestFeedKeepsPostsAndReportsAFailedRead(t *testing.T) {
	fake := &fakeExtension{registered: true, installed: ready(), timelinePages: 1}
	s := newService(t, fake)
	s.config.MinGap = time.Nanosecond
	s.Feed(FeedArgs{})
	s.wait()
	fake.set(func(f *fakeExtension) { f.callError = "x_signed_out: 后端浏览器中的 X 未登录。" })
	s.Feed(FeedArgs{Refresh: true})
	s.wait()
	got := s.Feed(FeedArgs{})
	if got.Error == nil || got.Error.Code != "x_signed_out" || len(got.Posts) != 10 {
		t.Fatalf("snapshot = %+v", got)
	}
}

// A tab that just reloaded (for a new script) is still rendering: Gateway asks
// once more, and only a page that stays unrendered is reported as a timeout,
// never as signed out.
func TestStillLoadingPageIsAskedAgain(t *testing.T) {
	fake := &fakeExtension{registered: true, installed: ready(), loadingCalls: 1}
	s := newService(t, fake)
	s.Feed(FeedArgs{})
	s.wait()
	if got := s.Feed(FeedArgs{}); got.Error != nil || len(got.Posts) == 0 {
		t.Fatalf("after one loading answer = %+v", got)
	}

	fake = &fakeExtension{registered: true, installed: ready(), loadingCalls: 2}
	s = newService(t, fake)
	s.Feed(FeedArgs{})
	s.wait()
	got := s.Feed(FeedArgs{})
	if got.Error == nil || got.Error.Code != "x_timeout" || len(fake.handlerCalls(timelineHandler)) != 2 {
		t.Fatalf("still loading = %+v, calls %d", got, len(fake.handlerCalls(timelineHandler)))
	}
}

func TestRateLimitPausesReads(t *testing.T) {
	fake := &fakeExtension{registered: true, installed: ready(), callError: "x_rate_limited: X 暂时限制了访问频率，请稍后再试。"}
	s := newService(t, fake)
	s.Feed(FeedArgs{})
	s.wait()
	got := s.Feed(FeedArgs{Refresh: true})
	if got.Refreshing || got.Error == nil || got.Error.Code != "x_rate_limited" {
		t.Fatalf("snapshot = %+v", got)
	}
	if n := len(fake.handlerCalls(timelineHandler)); n != 1 {
		t.Fatalf("reads while paused: %d", n)
	}
}

func TestATabThatTimesOutTwiceIsReloaded(t *testing.T) {
	fake := &fakeExtension{registered: true, installed: ready(), status: "timed_out"}
	s := newService(t, fake)
	s.config.MinGap = time.Nanosecond
	for i := 0; i < 2; i++ {
		s.Feed(FeedArgs{Refresh: true})
		s.wait()
	}
	if got := s.Feed(FeedArgs{}); got.Error == nil || got.Error.Code != "x_timeout" {
		t.Fatalf("snapshot = %+v", got)
	}
	if fake.reloads != 1 {
		t.Fatalf("reloads = %d, want 1", fake.reloads)
	}
}

func TestFeedWithoutAnXTab(t *testing.T) {
	fake := &fakeExtension{noTab: true}
	s := newService(t, fake)
	s.Feed(FeedArgs{})
	s.wait()
	if got := s.Feed(FeedArgs{}); got.Error == nil || got.Error.Code != "x_tab_missing" {
		t.Fatalf("snapshot = %+v", got)
	}
}

func TestRepliesReadOnOpenAndPageByPage(t *testing.T) {
	fake := &fakeExtension{registered: true, installed: ready()}
	s := newService(t, fake)
	if _, err := s.Replies(RepliesArgs{ID: "x1"}); err != ErrBadID {
		t.Fatalf("bad id: %v", err)
	}
	first, _ := s.Replies(RepliesArgs{ID: "42"})
	if !first.Loading || !first.HasMore || len(first.Replies) != 0 || first.Focal != nil {
		t.Fatalf("before the read = %+v", first)
	}
	// Asking again while it reads does not read twice.
	s.Replies(RepliesArgs{ID: "42"})
	s.wait()
	if n := len(fake.handlerCalls(repliesHandler)); n != 1 {
		t.Fatalf("replies calls = %d", n)
	}
	got, _ := s.Replies(RepliesArgs{ID: "42"})
	if got.Focal == nil || got.Focal.ID != "42" || len(got.Replies) != ReplyPageSize || got.Next != ReplyPageSize || !got.HasMore {
		t.Fatalf("first page = %+v", got)
	}
	top, follow := got.Replies[0], got.Replies[1]
	if top.Depth != 0 || top.ReplyTo != "42" || follow.Depth != 1 || follow.ThreadID != top.ThreadID || !follow.MoreInX || got.Replies[3].MoreInX {
		t.Fatalf("threads = %+v %+v", top, follow)
	}
	// Reaching the end reads X's next page, passing how many pages are held.
	more, _ := s.Replies(RepliesArgs{ID: "42", After: got.Next})
	if !more.Loading || more.Offset != ReplyPageSize || len(more.Replies) != 0 {
		t.Fatalf("at the end = %+v", more)
	}
	s.wait()
	calls := fake.handlerCalls(repliesHandler)
	if len(calls) != 2 || calls[1]["params"].(map[string]any)["pages"].(float64) != 1 {
		t.Fatalf("replies calls = %+v", calls)
	}
	second, _ := s.Replies(RepliesArgs{ID: "42", After: got.Next})
	if len(second.Replies) != ReplyPageSize || second.HasMore || second.Replies[0].ID != "2000" {
		t.Fatalf("second page = %+v", second)
	}
}

func TestRepliesUseTheSecondXTabAndFollowANewDocument(t *testing.T) {
	fake := &fakeExtension{registered: true, installed: ready(), twoTabs: true, cancelOnce: true}
	s := newService(t, fake)
	s.Replies(RepliesArgs{ID: "42"})
	s.Feed(FeedArgs{})
	s.wait()
	for _, c := range fake.handlerCalls(repliesHandler) {
		if c["tabId"].(float64) != 7 {
			t.Fatalf("replies read in tab %v", c["tabId"])
		}
	}
	for _, c := range fake.handlerCalls(timelineHandler) {
		if c["tabId"].(float64) != 4 {
			t.Fatalf("feed read in tab %v", c["tabId"])
		}
	}
	// The first call opened the post with a full load; the second, in the new document, read it.
	got, _ := s.Replies(RepliesArgs{ID: "42"})
	if n := len(fake.handlerCalls(repliesHandler)); n != 2 || len(got.Replies) != ReplyPageSize || got.Error != nil {
		t.Fatalf("calls %d thread %+v", n, got)
	}
}

func TestRepliesOfAHiddenPost(t *testing.T) {
	fake := &fakeExtension{registered: true, installed: ready(), callError: "x_not_visible: 这条推文已删除或不可见。"}
	s := newService(t, fake)
	s.Replies(RepliesArgs{ID: "42"})
	s.wait()
	got, _ := s.Replies(RepliesArgs{ID: "42", After: 0})
	// Opening it again retries: the answer says loading, with the last reason.
	if got.Error == nil && !got.Loading {
		t.Fatalf("thread = %+v", got)
	}
	s.wait()
	got, _ = s.Replies(RepliesArgs{ID: "42", After: 5})
	if got.Error == nil || got.Error.Code != "x_not_visible" || got.Loading || got.HasMore {
		t.Fatalf("thread = %+v", got)
	}
}

func TestFeedOpensTheXPageOnlyWhenUsedAndAsksForASignIn(t *testing.T) {
	fake := &fakeExtension{noTab: true, open: "sign_in"}
	s := newService(t, fake)
	s.Feed(FeedArgs{})
	s.wait()
	if got := s.Feed(FeedArgs{}); got.Error == nil || got.Error.Code != "x_login_required" {
		t.Fatalf("signed out = %+v", got)
	}
	fake = &fakeExtension{noTab: true, open: "opens"}
	s = newService(t, fake)
	s.Feed(FeedArgs{})
	s.wait()
	if got := s.Feed(FeedArgs{}); got.Error != nil {
		t.Fatalf("opened on demand = %+v", got.Error)
	}
}
