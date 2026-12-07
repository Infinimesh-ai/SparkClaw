// Package xfeed reads the owner's X 推荐 (For you) timeline from the host
// browser for the phone's feed page. The timeline is read by the
// "X 推荐推文导出" userscript (x-for-you.user.js, kept in step with
// automation-script/userscripts/x-for-you) through the same Automation Script
// MCP server the mail userscripts use: Gateway installs or updates the
// script, finds the granted X tab the managed extension keeps open, and calls
// its getForYouTweets handler.
//
// A read scrolls the page for up to ~20 seconds, so it never runs inside a
// phone's request: Feed answers from the last result at once and starts a
// read in the background when asked to or when the result has aged.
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
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/mcpclient"
)

//go:embed x-for-you.user.js
var userscript string

const (
	scriptNamespace = "local.automation-script.x-for-you"
	handlerName     = "getForYouTweets"
	xOrigin         = "https://x.com"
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
	// Limit is how many posts one read asks for (default 30).
	Limit int
	// MaxAge is how old a result may be before a request starts a new read
	// (default 10 minutes).
	MaxAge time.Duration
	// MinGap is the least time between two reads (default 20 seconds).
	MinGap time.Duration
	// Settle is how long a reloaded tab is given to register its handlers.
	Settle time.Duration
}

// Post is one post as the userscript reads it from the timeline. Counts are
// the text X shows ("1.2K", "159万"), empty when it shows none.
type Post struct {
	ID          string   `json:"id"`
	Author      string   `json:"author"`
	Handle      string   `json:"handle"`
	PublishedAt string   `json:"published_at"`
	Text        string   `json:"text"`
	URL         string   `json:"url"`
	Avatar      string   `json:"avatar,omitempty"`
	Media       []string `json:"media,omitempty"`
	Context     string   `json:"context,omitempty"`
	Replies     string   `json:"replies,omitempty"`
	Reposts     string   `json:"reposts,omitempty"`
	Likes       string   `json:"likes,omitempty"`
	Views       string   `json:"views,omitempty"`
}

// Problem is why the last read failed; the posts of the read before stay.
type Problem struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// Snapshot is the feed as a phone receives it.
type Snapshot struct {
	Source     string     `json:"source"`
	Posts      []Post     `json:"posts"`
	FetchedAt  *time.Time `json:"fetched_at,omitempty"`
	Refreshing bool       `json:"refreshing"`
	Error      *Problem   `json:"error,omitempty"`
}

type Service struct {
	config Config
	http   *http.Client
	now    func() time.Time

	mu         sync.Mutex
	posts      []Post
	fetchedAt  time.Time
	started    time.Time
	refreshing bool
	problem    *Problem
	client     *mcpclient.Client
	// done is closed when the running read ends (tests wait on it).
	done chan struct{}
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
	if config.Limit <= 0 || config.Limit > 100 {
		config.Limit = 30
	}
	if config.MaxAge <= 0 {
		config.MaxAge = 10 * time.Minute
	}
	if config.MinGap <= 0 {
		config.MinGap = 20 * time.Second
	}
	if config.Settle <= 0 {
		config.Settle = 15 * time.Second
	}
	client := &http.Client{}
	if config.SocketPath != "" {
		socket := config.SocketPath
		client.Transport = &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var dialer net.Dialer
			return dialer.DialContext(ctx, "unix", socket)
		}}
	}
	return &Service{config: config, http: client, now: time.Now}, nil
}

// Feed returns the last read. With refresh, or when there is no read yet or
// it has aged past MaxAge, it starts a new read in the background (at most
// one at a time, and not again within MinGap); the snapshot then says
// refreshing and the phone asks again.
func (s *Service) Feed(refresh bool) Snapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	stale := s.fetchedAt.IsZero() || now.Sub(s.fetchedAt) > s.config.MaxAge
	if (refresh || stale) && !s.refreshing && (s.started.IsZero() || now.Sub(s.started) >= s.config.MinGap) {
		s.refreshing = true
		s.started = now
		s.done = make(chan struct{})
		go s.read(s.done)
	}
	return s.snapshotLocked()
}

func (s *Service) snapshotLocked() Snapshot {
	out := Snapshot{Source: "x_for_you", Posts: append([]Post{}, s.posts...), Refreshing: s.refreshing}
	if !s.fetchedAt.IsZero() {
		at := s.fetchedAt.UTC()
		out.FetchedAt = &at
	}
	if s.problem != nil {
		p := *s.problem
		out.Error = &p
	}
	return out
}

// wait blocks until the running read, if any, ends (tests).
func (s *Service) wait() {
	s.mu.Lock()
	done := s.done
	s.mu.Unlock()
	if done != nil {
		<-done
	}
}

func (s *Service) read(done chan struct{}) {
	defer close(done)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	posts, problem := s.fetch(ctx)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.refreshing = false
	if problem != nil {
		s.problem = problem
		slog.Warn("X feed read failed", "code", problem.Code, "message", problem.Message)
		return
	}
	s.posts = posts
	s.fetchedAt = s.now()
	s.problem = nil
}

func problemf(code, format string, args ...any) *Problem {
	return &Problem{Code: code, Message: fmt.Sprintf(format, args...)}
}

type tab struct {
	TabID int64  `json:"tabId"`
	URL   string `json:"url"`
}

func (s *Service) fetch(ctx context.Context) ([]Post, *Problem) {
	scriptID, written, err := s.ensureScript(ctx)
	if err != nil {
		return nil, problemf("x_unavailable", "无法在浏览器中安装 X 推荐脚本：%v", err)
	}
	var tabs struct {
		Tabs []tab `json:"tabs"`
	}
	if err := s.tool(ctx, "tabs_list", nil, 30*time.Second, &tabs); err != nil {
		return nil, problemf("x_unavailable", "无法连接浏览器扩展：%v", err)
	}
	tabID := int64(-1)
	for _, t := range tabs.Tabs {
		if u, err := url.Parse(t.URL); err == nil && u.Scheme+"://"+u.Host == xOrigin {
			tabID = t.TabID
			break
		}
	}
	if tabID < 0 {
		return nil, problemf("x_tab_missing", "后端浏览器里没有已授权的 X 页面。")
	}
	if written {
		if err := s.tool(ctx, "tab_reload", map[string]any{"tabId": tabID}, 30*time.Second, &struct{}{}); err != nil {
			return nil, problemf("x_unavailable", "无法重新加载 X 页面：%v", err)
		}
	}
	if !s.awaitHandler(ctx, tabID, scriptID) {
		// A document from before the grant or the install has no channel; one reload brings it.
		if !written {
			if err := s.tool(ctx, "tab_reload", map[string]any{"tabId": tabID}, 30*time.Second, &struct{}{}); err != nil {
				return nil, problemf("x_unavailable", "无法重新加载 X 页面：%v", err)
			}
		}
		if written || !s.awaitHandler(ctx, tabID, scriptID) {
			return nil, problemf("x_script_unavailable", "X 页面没有加载推荐脚本，可能尚未登录 X。")
		}
	}
	var call struct {
		Result struct {
			Status string          `json:"status"`
			Error  any             `json:"error"`
			Value  json.RawMessage `json:"value"`
		} `json:"result"`
	}
	args := map[string]any{"tabId": tabID, "scriptId": scriptID, "handler": handlerName,
		"params": map[string]any{"limit": s.config.Limit, "fresh": true}, "timeoutMs": 25000}
	if err := s.tool(ctx, "script_call", args, 45*time.Second, &call); err != nil {
		return nil, problemf("x_unavailable", "调用 X 推荐脚本失败：%v", err)
	}
	switch call.Result.Status {
	case "completed":
	case "timed_out":
		return nil, problemf("x_timeout", "读取 X 推荐超时，请稍后重试。")
	default:
		message := errorText(call.Result.Error)
		if strings.Contains(message, "登录") {
			return nil, problemf("x_signed_out", "%s", message)
		}
		return nil, problemf("x_read_failed", "%s", message)
	}
	var value struct {
		Posts []struct {
			ID          string   `json:"id"`
			Author      string   `json:"author"`
			Handle      string   `json:"handle"`
			PublishedAt string   `json:"publishedAt"`
			Text        string   `json:"text"`
			URL         string   `json:"url"`
			Avatar      string   `json:"avatar"`
			Media       []string `json:"media"`
			Context     string   `json:"context"`
			Replies     string   `json:"replies"`
			Reposts     string   `json:"reposts"`
			Likes       string   `json:"likes"`
			Views       string   `json:"views"`
		} `json:"posts"`
	}
	if err := json.Unmarshal(call.Result.Value, &value); err != nil {
		return nil, problemf("x_read_failed", "X 推荐脚本返回的内容无法识别。")
	}
	posts := make([]Post, 0, len(value.Posts))
	for _, p := range value.Posts {
		if p.ID == "" || !strings.HasPrefix(p.URL, xOrigin+"/") {
			continue
		}
		media := make([]string, 0, len(p.Media))
		for _, m := range p.Media {
			if strings.HasPrefix(m, "https://pbs.twimg.com/") {
				media = append(media, m)
			}
		}
		avatar := p.Avatar
		if !strings.HasPrefix(avatar, "https://pbs.twimg.com/") {
			avatar = ""
		}
		posts = append(posts, Post{ID: p.ID, Author: p.Author, Handle: p.Handle, PublishedAt: p.PublishedAt, Text: p.Text, URL: p.URL,
			Avatar: avatar, Media: media, Context: p.Context, Replies: p.Replies, Reposts: p.Reposts, Likes: p.Likes, Views: p.Views})
	}
	if len(posts) == 0 {
		return nil, problemf("x_read_failed", "没有读到推文。")
	}
	return posts, nil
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

// ensureScript installs the embedded userscript, or updates an installed one
// of another version. written says the tab must load it again.
func (s *Service) ensureScript(ctx context.Context) (id int64, written bool, err error) {
	var list struct {
		Scripts []struct {
			ID        int64  `json:"id"`
			Namespace string `json:"namespace"`
			Version   string `json:"version"`
			Enabled   bool   `json:"enabled"`
		} `json:"scripts"`
	}
	if err := s.tool(ctx, "scripts_list", nil, 30*time.Second, &list); err != nil {
		return 0, false, err
	}
	for _, script := range list.Scripts {
		if script.Namespace != scriptNamespace {
			continue
		}
		if script.Version == ScriptVersion() && script.Enabled {
			return script.ID, false, nil
		}
		id = script.ID
	}
	args := map[string]any{"code": userscript, "enabled": true}
	if id > 0 {
		args["id"] = id
	}
	var out struct {
		Script struct {
			ID int64 `json:"id"`
		} `json:"script"`
	}
	if err := s.tool(ctx, "scripts_write", args, 30*time.Second, &out); err != nil {
		return 0, false, err
	}
	if out.Script.ID <= 0 {
		return 0, false, errors.New("scripts_write returned no script id")
	}
	slog.Info("X feed userscript installed", "version", ScriptVersion(), "script_id", out.Script.ID)
	return out.Script.ID, true, nil
}

// awaitHandler waits up to Settle for the tab to register the handler.
func (s *Service) awaitHandler(ctx context.Context, tabID, scriptID int64) bool {
	deadline := s.now().Add(s.config.Settle)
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
		if err := s.tool(ctx, "script_handlers", map[string]any{"tabId": tabID}, 30*time.Second, &out); err == nil {
			for _, script := range out.Scripts {
				if script.ScriptID != scriptID || script.FrameID != 0 {
					continue
				}
				for _, h := range script.Handlers {
					if h.Name == handlerName {
						return true
					}
				}
			}
		}
		if !s.now().Before(deadline) {
			return false
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(time.Second):
		}
	}
}

func (s *Service) session(ctx context.Context) (*mcpclient.Client, error) {
	s.mu.Lock()
	client := s.client
	s.mu.Unlock()
	if client != nil {
		return client, nil
	}
	token, err := readToken(s.config.TokenFile)
	if err != nil {
		return nil, err
	}
	client, err = mcpclient.New(mcpclient.Config{Endpoint: s.config.Endpoint, BearerToken: token, RequestTimeout: 30 * time.Second,
		ClientInfo: mcpclient.ClientInfo{Name: "sparkclaw-xfeed", Version: "1"}}, s.http)
	if err != nil {
		return nil, err
	}
	if _, err := client.Initialize(ctx); err != nil {
		return nil, err
	}
	s.mu.Lock()
	s.client = client
	s.mu.Unlock()
	return client, nil
}

func (s *Service) reset(client *mcpclient.Client) {
	s.mu.Lock()
	if s.client == client {
		s.client = nil
	}
	s.mu.Unlock()
}

func readToken(path string) (string, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return "", fmt.Errorf("MCP token file: %w", err)
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0o077 != 0 || info.Size() > 4096 {
		return "", errors.New("MCP token file must be a private regular file")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	token := strings.TrimSpace(string(raw))
	if token == "" || strings.ContainsAny(token, "\r\n\x00 ") {
		return "", errors.New("MCP token file is empty or malformed")
	}
	return token, nil
}

// tool calls one MCP tool and decodes its structured result; a lost session
// (server restart) is opened again once.
func (s *Service) tool(ctx context.Context, name string, args map[string]any, timeout time.Duration, out any) error {
	for attempt := 0; attempt < 2; attempt++ {
		client, err := s.session(ctx)
		if err != nil {
			return err
		}
		result, err := client.CallToolWithTimeout(ctx, name, args, timeout)
		if err != nil {
			s.reset(client)
			var httpErr *mcpclient.HTTPError
			if errors.As(err, &httpErr) && (httpErr.StatusCode == http.StatusNotFound || httpErr.StatusCode == http.StatusBadRequest) && attempt == 0 {
				continue
			}
			return err
		}
		if result.IsError {
			return fmt.Errorf("MCP tool %s refused: %s", name, toolText(result))
		}
		raw, err := structured(result)
		if err != nil {
			return err
		}
		if err := json.Unmarshal(raw, out); err != nil {
			return fmt.Errorf("decode MCP %s result: %w", name, err)
		}
		return nil
	}
	return errors.New("MCP session could not be re-established")
}

func toolText(result mcpclient.ToolResult) string {
	for _, block := range result.Content {
		if text, ok := block["text"].(string); ok {
			if len(text) > 512 {
				text = text[:512]
			}
			return text
		}
	}
	return "no detail"
}

func structured(result mcpclient.ToolResult) ([]byte, error) {
	if result.StructuredContent != nil {
		return json.Marshal(result.StructuredContent)
	}
	for _, block := range result.Content {
		if text, ok := block["text"].(string); ok && strings.HasPrefix(strings.TrimSpace(text), "{") {
			return []byte(text), nil
		}
	}
	return nil, errors.New("MCP result has no structured content")
}
