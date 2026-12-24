// Package xfeed reads the owner's X 推荐 (For you) timeline and the replies
// to its posts from the host browser, page by page as the phone asks for
// them. Both are read by the "X 推荐推文导出" userscript (x-for-you.user.js,
// kept in step with automation-script/userscripts/x-for-you) through the same
// Automation Script MCP server the mail userscripts use: Gateway installs or
// updates the script, finds the granted X tabs the managed extension keeps
// open, and calls its handlers. The script does not scrape the page: it
// listens to X's own HomeTimeline and TweetDetail requests and moves the page
// (opens a post, scrolls to the end) so that X asks for the next page.
//
// Nothing is read before the phone needs it. The feed is read one X page at
// a time when the phone comes within a few posts of what Gateway holds; the
// replies of a post are read when the phone opens it, and the next page when
// it reaches the end. Answers never wait for the browser: a phone request
// returns what is held at once, starts the read in the background and says
// loading, and the phone asks again.
//
// The feed and the replies each have their own queue that runs one read at a
// time and merges repeated requests for the same read. With two granted X
// tabs the replies use the second one, so opening a post leaves the feed
// where it is; with one tab both queues take turns on it.
package xfeed

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/mcpclient"
)

//go:embed x-for-you.user.js
var userscript string

const (
	scriptNamespace = "local.automation-script.x-for-you"
	timelineHandler = "xfeedTimeline"
	repliesHandler  = "xfeedReplies"
	replyHandler    = "xfeedReply"
	xOrigin         = "https://x.com"

	// PageSize is how many posts one xfeed.list answer carries.
	PageSize = 10
	// ReplyPageSize is how many replies one xfeed.replies answer carries
	// (about one X page of reply threads).
	ReplyPageSize = 20
	// prefetchAhead: when a feed answer ends this close to what Gateway
	// holds, the next X page is read in the background.
	prefetchAhead = 5
	// maxThreads is how many posts' replies are kept.
	maxThreads = 32
)

var (
	postID    = regexp.MustCompile(`^\d{1,25}$`)
	errorCode = regexp.MustCompile(`^(x_[a-z_]+):\s*(.*)$`)
)

// ScriptVersion is the @version of the embedded userscript.
func ScriptVersion() string { return header("version") }

func header(key string) string {
	m := regexp.MustCompile(`(?m)^//\s*@` + key + `\s+(.+?)\s*$`).FindStringSubmatch(userscript)
	if m == nil {
		return ""
	}
	return m[1]
}

// Config points at the Automation Script MCP server in --http mode, as the
// mail scripts configuration does.
type Config struct {
	Endpoint   string
	TokenFile  string
	SocketPath string
	// MaxAge is how old the feed may be before a request reads it again from
	// the top (default 10 minutes).
	MaxAge time.Duration
	// MinGap is the least time between two reads from the top that the phone
	// did not ask for (default 20 seconds).
	MinGap time.Duration
	// Settle is how long a reloaded tab is given to register its handlers.
	Settle time.Duration
	// CallTimeout bounds one read in the page (default 15 seconds).
	CallTimeout time.Duration
	// SendTimeout bounds posting one reply in the page (default 25 seconds).
	SendTimeout time.Duration
	// ThreadTTL is how long a post's replies are kept before opening it
	// reads them again (default 10 minutes).
	ThreadTTL time.Duration
	// RateLimitPause is how long reads stop after X limits the rate
	// (default 3 minutes).
	RateLimitPause time.Duration
	// Media configures the picture and video cache; without a Dir the
	// posts carry no media keys.
	Media MediaConfig
}

// Post is one post as the userscript reads it from X's data. Counts are the
// text X would show ("1.2K"), empty when there is none. The avatar and the
// media are keys for xfeed.media (media.go), never X's addresses.
type Post struct {
	ID          string  `json:"id"`
	Author      string  `json:"author"`
	Handle      string  `json:"handle"`
	PublishedAt string  `json:"published_at"`
	Text        string  `json:"text"`
	URL         string  `json:"url"`
	AvatarKey   string  `json:"avatar_key,omitempty"`
	Media       []Media `json:"media,omitempty"`
	Context     string  `json:"context,omitempty"`
	Replies     string  `json:"replies,omitempty"`
	Reposts     string  `json:"reposts,omitempty"`
	Likes       string  `json:"likes,omitempty"`
	Views       string  `json:"views,omitempty"`
}

// Reply is a reply to the opened post. Replies come in threads: depth 0
// replies to the post, depth 1 continues its thread (often the author
// answering). MoreInX marks the last reply X shows of a thread that has
// more, which the phone leaves to X.
type Reply struct {
	Post
	ReplyTo  string `json:"reply_to,omitempty"`
	ThreadID string `json:"thread_id"`
	Depth    int    `json:"depth"`
	MoreInX  bool   `json:"more_in_x,omitempty"`
}

// Problem is why the last read failed; what was read before stays.
type Problem struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// FeedArgs is a phone's xfeed.list request: the page after After posts of
// generation Generation, or a new read from the top with Refresh.
type FeedArgs struct {
	Generation int  `json:"generation,omitempty"`
	After      int  `json:"after,omitempty"`
	Refresh    bool `json:"refresh,omitempty"`
}

// Snapshot is one page of the feed. Offset is where Posts start in the
// generation (0 when the phone's generation is gone: it starts over); Next
// is the After for the following page.
type Snapshot struct {
	Source     string     `json:"source"`
	Generation int        `json:"generation"`
	Offset     int        `json:"offset"`
	Posts      []Post     `json:"posts"`
	Next       int        `json:"next"`
	HasMore    bool       `json:"has_more"`
	Loading    bool       `json:"loading"`
	Refreshing bool       `json:"refreshing"`
	FetchedAt  *time.Time `json:"fetched_at,omitempty"`
	Error      *Problem   `json:"error,omitempty"`
}

// RepliesArgs is a phone's xfeed.replies request.
type RepliesArgs struct {
	ID    string `json:"id"`
	After int    `json:"after,omitempty"`
}

// Thread is one page of a post's replies, with the post itself once read.
type Thread struct {
	ID        string     `json:"id"`
	Focal     *Post      `json:"focal,omitempty"`
	Offset    int        `json:"offset"`
	Replies   []Reply    `json:"replies"`
	Next      int        `json:"next"`
	HasMore   bool       `json:"has_more"`
	Loading   bool       `json:"loading"`
	FetchedAt *time.Time `json:"fetched_at,omitempty"`
	Error     *Problem   `json:"error,omitempty"`
}

// ErrBadID is returned for a post id that is not X's numeric id.
var ErrBadID = errors.New("id must be a numeric X post id")

type feedState struct {
	generation  int
	posts       []Post
	seen        map[string]bool
	hasMore     bool
	fetchedAt   time.Time
	started     time.Time
	refreshing  bool
	loadingMore bool
	emptyMores  int
	problem     *Problem
}

type threadState struct {
	focal     *Post
	replies   []Reply
	seen      map[string]bool
	pages     int
	hasMore   bool
	loaded    bool
	loading   bool
	empty     int
	problem   *Problem
	fetchedAt time.Time
	used      time.Time
}

// lane runs one read at a time; a read already waiting or running under
// the same key is not queued again.
type lane struct {
	name    string
	jobs    chan job
	pending map[string]bool
}

type job struct {
	key string
	run func(context.Context)
}

type Service struct {
	config Config
	http   *http.Client
	now    func() time.Time

	mu          sync.Mutex
	feed        feedState
	threads     map[string]*threadState
	sends       map[string]*sendState
	pausedUntil time.Time
	client      *mcpclient.Client
	media       *mediaStore
	feedLane    *lane
	replyLane   *lane
	tabLocks    map[int64]*sync.Mutex
	stuck       map[int64]int
	// inflight counts queued and running reads (tests wait on it).
	inflight sync.WaitGroup
}

func New(config Config) (*Service, error) {
	endpoint, err := url.Parse(strings.TrimSpace(config.Endpoint))
	if err != nil || endpoint.Scheme != "http" || endpoint.User != nil {
		return nil, errors.New("X feed MCP endpoint must be a loopback http URL")
	}
	if ip := net.ParseIP(endpoint.Hostname()); endpoint.Hostname() != "localhost" && (ip == nil || !ip.IsLoopback()) {
		return nil, errors.New("X feed MCP endpoint must be a loopback http URL")
	}
	if strings.TrimSpace(config.TokenFile) == "" {
		return nil, errors.New("X feed MCP token file is required")
	}
	if ScriptVersion() == "" || header("namespace") != scriptNamespace {
		return nil, errors.New("embedded X userscript has no version or the wrong namespace")
	}
	config.Endpoint = endpoint.String()
	defaults := []struct {
		value *time.Duration
		def   time.Duration
	}{
		{&config.MaxAge, 10 * time.Minute}, {&config.MinGap, 20 * time.Second}, {&config.Settle, 15 * time.Second},
		{&config.CallTimeout, 15 * time.Second}, {&config.SendTimeout, 25 * time.Second}, {&config.ThreadTTL, 10 * time.Minute}, {&config.RateLimitPause, 3 * time.Minute},
	}
	for _, d := range defaults {
		if *d.value <= 0 {
			*d.value = d.def
		}
	}
	client := &http.Client{}
	if config.SocketPath != "" {
		socket := config.SocketPath
		client.Transport = &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var dialer net.Dialer
			return dialer.DialContext(ctx, "unix", socket)
		}}
	}
	s := &Service{config: config, http: client, now: time.Now, threads: map[string]*threadState{},
		sends: map[string]*sendState{}, tabLocks: map[int64]*sync.Mutex{}, stuck: map[int64]int{}}
	if strings.TrimSpace(config.Media.Dir) != "" {
		media, err := openMediaStore(config.Media, s.now)
		if err != nil {
			return nil, err
		}
		s.media = media
	}
	s.feedLane = s.startLane("feed")
	s.replyLane = s.startLane("replies")
	return s, nil
}

func (s *Service) startLane(name string) *lane {
	l := &lane{name: name, jobs: make(chan job, 64), pending: map[string]bool{}}
	go func() {
		for j := range l.jobs {
			j.run(context.Background())
			s.mu.Lock()
			delete(l.pending, j.key)
			s.mu.Unlock()
			s.inflight.Done()
		}
	}()
	return l
}

// enqueueLocked queues a read unless one with the same key is waiting or
// running. s.mu is held.
func (s *Service) enqueueLocked(l *lane, key string, run func(context.Context)) bool {
	if l.pending[key] {
		return false
	}
	select {
	case l.jobs <- job{key: key, run: run}:
		l.pending[key] = true
		s.inflight.Add(1)
		return true
	default:
		return false
	}
}

// wait blocks until no read is queued or running (tests).
func (s *Service) wait() { s.inflight.Wait() }

func (s *Service) pausedLocked(now time.Time) *Problem {
	if now.Before(s.pausedUntil) {
		return &Problem{Code: "x_rate_limited", Message: "X 暂时限制了访问频率，请稍后再试。"}
	}
	return nil
}

// Feed answers one page of the feed from what is held. A read from the top
// starts with Refresh, or when there is no read yet or it has aged past
// MaxAge (not again within MinGap); it makes a new generation. The next X
// page is read when the answer comes within a few posts of the end.
func (s *Service) Feed(args FeedArgs) Snapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	f := &s.feed
	paused := s.pausedLocked(now)
	stale := f.fetchedAt.IsZero() || now.Sub(f.fetchedAt) > s.config.MaxAge
	auto := stale && (f.started.IsZero() || now.Sub(f.started) >= s.config.MinGap)
	if (args.Refresh || auto) && !f.refreshing && paused == nil {
		if s.enqueueLocked(s.feedLane, "refresh", s.refreshFeed) {
			f.refreshing = true
			f.started = now
		}
	}
	after := args.After
	if args.Generation != f.generation || after < 0 || after > len(f.posts) {
		after = 0
	}
	end := min(after+PageSize, len(f.posts))
	out := Snapshot{Source: "x_for_you", Generation: f.generation, Offset: after, Posts: append([]Post{}, f.posts[after:end]...),
		Next: end, HasMore: end < len(f.posts) || f.hasMore, Refreshing: f.refreshing}
	if f.hasMore && len(f.posts)-end < prefetchAhead && !f.refreshing && paused == nil && f.generation > 0 {
		gen, held := f.generation, len(f.posts)
		if s.enqueueLocked(s.feedLane, fmt.Sprintf("more:%d:%d", gen, held), func(ctx context.Context) { s.moreFeed(ctx, gen) }) {
			f.loadingMore = true
		}
	}
	out.Loading = end == after && (f.refreshing || f.loadingMore)
	if !f.fetchedAt.IsZero() {
		at := f.fetchedAt.UTC()
		out.FetchedAt = &at
	}
	if f.problem != nil {
		p := *f.problem
		out.Error = &p
	} else if paused != nil && end == after {
		out.Error = paused
	}
	s.prefetchPosts(out.Posts...)
	return out
}

func (s *Service) refreshFeed(ctx context.Context) {
	value, problem := s.call(ctx, s.feedLane, timelineHandler, map[string]any{"fresh": true})
	var page timelinePage
	if problem == nil {
		page, problem = decodeTimeline(value, s.media)
	}
	if problem == nil && len(page.Posts) == 0 {
		problem = problemf("x_read_failed", "没有读到推文。")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	f := &s.feed
	f.refreshing = false
	if problem != nil {
		f.problem = problem
		slog.Warn("X feed read failed", "code", problem.Code, "message", problem.Message)
		return
	}
	// Generations count from the clock, so one made after a restart never repeats a number a phone holds.
	f.generation = max(f.generation+1, int(s.now().Unix()))
	f.posts, f.seen = nil, map[string]bool{}
	f.appendLocked(page.Posts)
	f.hasMore = page.HasMore
	f.fetchedAt = s.now()
	f.emptyMores = 0
	f.loadingMore = false
	f.problem = nil
}

func (s *Service) moreFeed(ctx context.Context, generation int) {
	value, problem := s.call(ctx, s.feedLane, timelineHandler, map[string]any{"fresh": false})
	var page timelinePage
	if problem == nil {
		page, problem = decodeTimeline(value, s.media)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	f := &s.feed
	if f.generation != generation {
		return
	}
	f.loadingMore = false
	if problem != nil {
		f.problem = problem
		slog.Warn("X feed next page failed", "code", problem.Code, "message", problem.Message)
		return
	}
	f.problem = nil
	if f.appendLocked(page.Posts) == 0 {
		// Two scrolls that bring nothing new: X has no more for now.
		f.emptyMores++
		f.hasMore = page.HasMore && f.emptyMores < 2
		return
	}
	f.emptyMores = 0
	f.hasMore = page.HasMore
}

func (f *feedState) appendLocked(posts []Post) int {
	added := 0
	for _, p := range posts {
		if !f.seen[p.ID] {
			f.seen[p.ID] = true
			f.posts = append(f.posts, p)
			added++
		}
	}
	return added
}

// Replies answers one page of a post's replies from what is held, reading
// the post's first page when it is opened (or its replies have aged past
// ThreadTTL) and the next X page when the answer reaches the end.
func (s *Service) Replies(args RepliesArgs) (Thread, error) {
	if !postID.MatchString(args.ID) {
		return Thread{}, ErrBadID
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	paused := s.pausedLocked(now)
	t := s.threads[args.ID]
	expired := t != nil && !t.loading && t.loaded && now.Sub(t.fetchedAt) > s.config.ThreadTTL
	retry := t != nil && !t.loading && !t.loaded && t.problem != nil && args.After == 0
	if t == nil || expired || retry {
		t = &threadState{seen: map[string]bool{}}
		s.threads[args.ID] = t
		s.evictLocked()
	}
	t.used = now
	id := args.ID
	if !t.loaded && !t.loading && t.problem == nil && paused == nil {
		if s.enqueueLocked(s.replyLane, "first:"+id, func(ctx context.Context) { s.readReplies(ctx, id, t, true) }) {
			t.loading = true
		}
	}
	after := args.After
	if after < 0 || after > len(t.replies) {
		after = 0
	}
	end := min(after+ReplyPageSize, len(t.replies))
	out := Thread{ID: id, Offset: after, Replies: append([]Reply{}, t.replies[after:end]...), Next: end,
		HasMore: end < len(t.replies) || t.hasMore || !t.loaded}
	if t.focal != nil {
		focal := *t.focal
		out.Focal = &focal
	}
	if t.loaded && t.hasMore && end >= len(t.replies) && !t.loading && paused == nil {
		if s.enqueueLocked(s.replyLane, fmt.Sprintf("more:%s:%d", id, t.pages), func(ctx context.Context) { s.readReplies(ctx, id, t, false) }) {
			t.loading = true
		}
	}
	out.Loading = end == after && t.loading
	if !out.Loading && !t.loaded {
		out.HasMore = false
	}
	if !t.fetchedAt.IsZero() {
		at := t.fetchedAt.UTC()
		out.FetchedAt = &at
	}
	if t.problem != nil {
		p := *t.problem
		out.Error = &p
	} else if paused != nil && end == after {
		out.Error = paused
	}
	posts := make([]Post, 0, len(out.Replies)+1)
	if out.Focal != nil {
		posts = append(posts, *out.Focal)
	}
	for _, r := range out.Replies {
		posts = append(posts, r.Post)
	}
	s.prefetchPosts(posts...)
	return out, nil
}

// evictLocked drops the least recently opened posts past maxThreads.
func (s *Service) evictLocked() {
	if len(s.threads) <= maxThreads {
		return
	}
	ids := make([]string, 0, len(s.threads))
	for id, t := range s.threads {
		if !t.loading {
			ids = append(ids, id)
		}
	}
	sort.Slice(ids, func(i, j int) bool { return s.threads[ids[i]].used.Before(s.threads[ids[j]].used) })
	for _, id := range ids {
		if len(s.threads) <= maxThreads {
			return
		}
		delete(s.threads, id)
	}
}

func (s *Service) readReplies(ctx context.Context, id string, t *threadState, first bool) {
	s.mu.Lock()
	pages := t.pages
	s.mu.Unlock()
	value, problem := s.call(ctx, s.replyLane, repliesHandler, map[string]any{"id": id, "pages": pages})
	var page repliesPage
	if problem == nil {
		page, problem = decodeReplies(value, s.media)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	t.loading = false
	if problem != nil {
		t.problem = problem
		slog.Warn("X replies read failed", "post", id, "code", problem.Code, "message", problem.Message)
		return
	}
	t.problem = nil
	if page.Focal != nil {
		t.focal = page.Focal
	}
	added := 0
	for _, r := range page.Replies {
		if !t.seen[r.ID] && r.ID != id {
			t.seen[r.ID] = true
			t.replies = append(t.replies, r)
			added++
		}
	}
	if page.Pages > t.pages {
		t.pages = page.Pages
	}
	t.hasMore = page.HasMore
	if !first && added == 0 {
		t.empty++
		t.hasMore = page.HasMore && t.empty < 2
	} else if added > 0 {
		t.empty = 0
	}
	t.loaded = true
	t.fetchedAt = s.now()
}

// ---------- reading in the page ----------

func problemf(code, format string, args ...any) *Problem {
	return &Problem{Code: code, Message: fmt.Sprintf(format, args...)}
}

type tab struct {
	TabID int64  `json:"tabId"`
	URL   string `json:"url"`
}

// tabFor picks the granted X tab a lane reads in: the feed the first, the
// replies the second when there is one.
func (s *Service) tabFor(ctx context.Context, l *lane) (int64, *Problem) {
	return s.tabAmong(ctx, l, true)
}

// openTab asks the extension for the X home page when the feed is first
// used: the extension does not open it with the browser. A signed-out X
// sends the page to its sign-in flow; the owner signs in there and the next
// request reads the feed.
func (s *Service) openTab(ctx context.Context, l *lane) (int64, *Problem) {
	missing := problemf("x_tab_missing", "后端浏览器里没有已授权的 X 页面。")
	var opened struct {
		TabID   int64 `json:"tabId"`
		Managed bool  `json:"managed"`
	}
	// An extension without tab_open keeps the page open itself.
	if err := s.tool(ctx, "tab_open", map[string]any{"url": xOrigin + "/home"}, 30*time.Second, &opened); err != nil || opened.TabID <= 0 {
		return 0, missing
	}
	if !opened.Managed {
		return 0, problemf("x_login_required", "X 需要登录。请在后端浏览器已打开的 X 页面自行完成登录；登录后再次打开即可直接使用。")
	}
	deadline := time.Now().Add(s.config.Settle)
	for {
		if tabID, problem := s.tabAmong(ctx, l, false); problem == nil || problem.Code != "x_tab_missing" {
			return tabID, problem
		}
		if !time.Now().Before(deadline) {
			return 0, missing
		}
		select {
		case <-ctx.Done():
			return 0, missing
		case <-time.After(time.Second):
		}
	}
}

func (s *Service) tabAmong(ctx context.Context, l *lane, opening bool) (int64, *Problem) {
	var tabs struct {
		Tabs []tab `json:"tabs"`
	}
	if err := s.tool(ctx, "tabs_list", nil, 30*time.Second, &tabs); err != nil {
		return 0, problemf("x_unavailable", "无法连接浏览器扩展：%v", err)
	}
	var ids []int64
	for _, t := range tabs.Tabs {
		if u, err := url.Parse(t.URL); err == nil && u.Scheme+"://"+u.Host == xOrigin {
			ids = append(ids, t.TabID)
		}
	}
	if len(ids) == 0 {
		if !opening {
			return 0, problemf("x_tab_missing", "后端浏览器里没有已授权的 X 页面。")
		}
		return s.openTab(ctx, l)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	if l == s.replyLane && len(ids) > 1 {
		return ids[1], nil
	}
	return ids[0], nil
}

func (s *Service) tabLock(tabID int64) *sync.Mutex {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.tabLocks[tabID]
	if m == nil {
		m = &sync.Mutex{}
		s.tabLocks[tabID] = m
	}
	return m
}

// ready makes sure the tab runs this version of the script, reloading it
// once when the script was installed or its handlers are missing.
func (s *Service) ready(ctx context.Context, tabID, scriptID int64, written bool) *Problem {
	if written {
		if err := s.tool(ctx, "tab_reload", map[string]any{"tabId": tabID}, 30*time.Second, &struct{}{}); err != nil {
			return problemf("x_unavailable", "无法重新加载 X 页面：%v", err)
		}
	}
	if s.awaitHandler(ctx, tabID, scriptID) {
		return nil
	}
	// A document from before the grant or the install has no channel; one reload brings it.
	if !written {
		if err := s.tool(ctx, "tab_reload", map[string]any{"tabId": tabID}, 30*time.Second, &struct{}{}); err != nil {
			return problemf("x_unavailable", "无法重新加载 X 页面：%v", err)
		}
		if s.awaitHandler(ctx, tabID, scriptID) {
			return nil
		}
	}
	return problemf("x_script_unavailable", "X 页面没有加载推荐脚本，可能尚未登录 X。")
}

// call runs one handler in the lane's tab, with at most CallTimeout for the
// read itself. A page that went to a new document (the script had to open a
// post with a full load) is waited for and called once more; a tab that
// times out twice in a row is reloaded.
func (s *Service) call(ctx context.Context, l *lane, handler string, params map[string]any) (json.RawMessage, *Problem) {
	setup, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	scriptID, written, err := s.ensureScript(setup)
	if err != nil {
		return nil, problemf("x_unavailable", "无法在浏览器中安装 X 推荐脚本：%v", err)
	}
	tabID, problem := s.tabFor(setup, l)
	if problem != nil {
		return nil, problem
	}
	lock := s.tabLock(tabID)
	lock.Lock()
	defer lock.Unlock()
	if problem := s.ready(setup, tabID, scriptID, written); problem != nil {
		return nil, problem
	}
	for attempt := 0; ; attempt++ {
		value, problem, moved := s.callOnce(setup, tabID, scriptID, handler, params)
		if moved && attempt == 0 {
			if !s.awaitHandler(setup, tabID, scriptID) {
				return nil, problemf("x_script_unavailable", "X 页面重新加载后没有运行推荐脚本。")
			}
			continue
		}
		if moved {
			return nil, problemf("x_timeout", "X 页面没有打开这条推文，请稍后再试。")
		}
		// X was still rendering (a tab just reloaded, e.g. for a new script): it has had the read's
		// wait to get further, so ask once more before telling the phone to retry later.
		if problem != nil && problem.Code == "x_loading" {
			if attempt == 0 {
				continue
			}
			problem = &Problem{Code: "x_timeout", Message: problem.Message}
		}
		return value, problem
	}
}

func (s *Service) callOnce(ctx context.Context, tabID, scriptID int64, handler string, params map[string]any) (json.RawMessage, *Problem, bool) {
	var result struct {
		Result struct {
			Status string          `json:"status"`
			Error  any             `json:"error"`
			Value  json.RawMessage `json:"value"`
		} `json:"result"`
	}
	timeout := s.config.CallTimeout
	sending := handler == replyHandler
	if sending {
		timeout = s.config.SendTimeout
	}
	readCtx, cancel := context.WithTimeout(ctx, timeout+10*time.Second)
	defer cancel()
	args := map[string]any{"tabId": tabID, "scriptId": scriptID, "handler": handler, "params": params, "timeoutMs": min(timeout.Milliseconds(), 25000)}
	err := s.tool(readCtx, "script_call", args, timeout+5*time.Second, &result)
	if err == nil && result.Result.Status == "completed" {
		s.mu.Lock()
		s.stuck[tabID] = 0
		s.mu.Unlock()
		return result.Result.Value, nil, false
	}
	if err != nil && !errors.Is(err, context.DeadlineExceeded) && readCtx.Err() == nil {
		if sending {
			// The call may have reached the page: never say it was not sent.
			return nil, problemf("x_reply_unconfirmed", "调用 X 页面脚本时出错（%v），无法确认评论是否已发出，请在 X 上查看。", err), false
		}
		return nil, problemf("x_unavailable", "调用 X 页面脚本失败：%v", err), false
	}
	switch status := result.Result.Status; {
	case err != nil || status == "timed_out":
		s.mu.Lock()
		s.stuck[tabID]++
		stuck := s.stuck[tabID] >= 2
		if stuck {
			s.stuck[tabID] = 0
		}
		s.mu.Unlock()
		if stuck {
			slog.Warn("X tab timed out twice, reloading it", "tab", tabID)
			_ = s.tool(ctx, "tab_reload", map[string]any{"tabId": tabID}, 30*time.Second, &struct{}{})
		}
		if sending {
			return nil, problemf("x_reply_unconfirmed", "发送评论超时，无法确认是否已发出，请在 X 上查看。"), false
		}
		return nil, problemf("x_timeout", "读取 X 超时，请稍后重试。"), false
	case status == "cancelled":
		if sending {
			// The document went away under a send that may have pressed 回复 already.
			return nil, problemf("x_reply_unconfirmed", "X 页面在发送时刷新了，无法确认评论是否已发出，请在 X 上查看。"), false
		}
		return nil, nil, true
	}
	problem := scriptProblem(result.Result.Error)
	if problem.Code == "x_navigating" {
		return nil, nil, true
	}
	if problem.Code == "x_rate_limited" {
		s.mu.Lock()
		s.pausedUntil = s.now().Add(s.config.RateLimitPause)
		s.mu.Unlock()
	}
	return nil, problem, false
}

// scriptProblem turns the script's "x_code: 说明" error into a Problem.
func scriptProblem(v any) *Problem {
	message := errorText(v)
	if m := errorCode.FindStringSubmatch(message); m != nil {
		return &Problem{Code: m[1], Message: m[2]}
	}
	if strings.Contains(message, "登录") {
		return &Problem{Code: "x_signed_out", Message: message}
	}
	return &Problem{Code: "x_read_failed", Message: message}
}

func errorText(v any) string {
	switch e := v.(type) {
	case string:
		if e != "" {
			return e
		}
	case map[string]any:
		if m, ok := e["message"].(string); ok && m != "" {
			return m
		}
	}
	return "X 推荐脚本执行失败。"
}

// ---------- what the script returns ----------

type rawPost struct {
	ID          string     `json:"id"`
	Author      string     `json:"author"`
	Handle      string     `json:"handle"`
	PublishedAt string     `json:"publishedAt"`
	Text        string     `json:"text"`
	URL         string     `json:"url"`
	Avatar      string     `json:"avatar"`
	Media       []rawMedia `json:"media"`
	Context     string     `json:"context"`
	Replies     string     `json:"replies"`
	Reposts     string     `json:"reposts"`
	Likes       string     `json:"likes"`
	Views       string     `json:"views"`
	ReplyTo     string     `json:"replyTo"`
	ThreadID    string     `json:"threadId"`
	Depth       int        `json:"depth"`
	MoreInX     bool       `json:"moreInX"`
}

// rawMedia is one picture, video or GIF as the script reads it.
type rawMedia struct {
	Type       string       `json:"type"`
	URL        string       `json:"url"`
	Width      int          `json:"width"`
	Height     int          `json:"height"`
	DurationMs int64        `json:"durationMs"`
	Variants   []rawVariant `json:"variants"`
}

type rawVariant struct {
	URL     string `json:"url"`
	Bitrate int64  `json:"bitrate"`
}

// post keeps only links into x.com, and hands out keys for the avatar and
// the media from X's CDN (none without a media cache).
func (p rawPost) post(media *mediaStore) (Post, bool) {
	if !postID.MatchString(p.ID) || !strings.HasPrefix(p.URL, xOrigin+"/") {
		return Post{}, false
	}
	post := Post{ID: p.ID, Author: p.Author, Handle: p.Handle, PublishedAt: p.PublishedAt, Text: p.Text, URL: p.URL,
		Context: p.Context, Replies: p.Replies, Reposts: p.Reposts, Likes: p.Likes, Views: p.Views}
	if media != nil {
		post.AvatarKey = media.avatar(p.Avatar)
		if items := media.media(p.Media); len(items) > 0 {
			post.Media = items
		}
	}
	return post, true
}

type timelinePage struct {
	Posts   []Post
	HasMore bool
}

func decodeTimeline(raw json.RawMessage, media *mediaStore) (timelinePage, *Problem) {
	var value struct {
		Posts   []rawPost `json:"posts"`
		HasMore bool      `json:"hasMore"`
	}
	if err := json.Unmarshal(raw, &value); err != nil {
		return timelinePage{}, problemf("x_format", "X 推荐脚本返回的内容无法识别。")
	}
	page := timelinePage{HasMore: value.HasMore}
	for _, p := range value.Posts {
		if post, ok := p.post(media); ok {
			page.Posts = append(page.Posts, post)
		}
	}
	return page, nil
}

type repliesPage struct {
	Focal   *Post
	Replies []Reply
	Pages   int
	HasMore bool
}

func decodeReplies(raw json.RawMessage, media *mediaStore) (repliesPage, *Problem) {
	var value struct {
		Focal   *rawPost  `json:"focal"`
		Replies []rawPost `json:"replies"`
		Pages   int       `json:"pages"`
		HasMore bool      `json:"hasMore"`
	}
	if err := json.Unmarshal(raw, &value); err != nil {
		return repliesPage{}, problemf("x_format", "X 评论脚本返回的内容无法识别。")
	}
	page := repliesPage{Pages: value.Pages, HasMore: value.HasMore}
	if value.Focal != nil {
		if focal, ok := value.Focal.post(media); ok {
			page.Focal = &focal
		}
	}
	for _, r := range value.Replies {
		post, ok := r.post(media)
		if !ok || r.ThreadID == "" {
			continue
		}
		depth := r.Depth
		if depth != 0 {
			depth = 1
		}
		page.Replies = append(page.Replies, Reply{Post: post, ReplyTo: r.ReplyTo, ThreadID: r.ThreadID, Depth: depth, MoreInX: r.MoreInX})
	}
	return page, nil
}
