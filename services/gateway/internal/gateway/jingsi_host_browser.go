package gateway

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"image/jpeg"
	"image/png"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/browserautomation"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/jingsiruntime"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolspec"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/workspacefiles"
)

// Every JingSi execution without a desktop works in this host's one browser
// session. Each conversation sees only the pages it opened itself, so what an
// earlier conversation typed into a page never reaches a later one.

const (
	// jingSiPageIdle is how long the pages of a finished task stay open for
	// the conversation to go on with.
	jingSiPageIdle       = 10 * time.Minute
	jingSiPageCloseLimit = 15 * time.Second
	jingSiScreenshotTime = 20 * time.Second
)

var errJingSiPage = errors.New("this page does not belong to the task; open the address in a new page")

type jingSiHostPage struct {
	conversation string
	// execution used the page last.
	execution string
	used      uint64
	// idleSince is set while no execution needs the page.
	idleSince time.Time
	// scope is the owner and browser profile the page was opened with.
	scope map[string]any
}

// jingSiHostPages knows which conversation each page belongs to. Page ids
// start over in every browser session, so a new session empties it.
type jingSiHostPages struct {
	mu      sync.Mutex
	idle    time.Duration
	session string
	clock   uint64
	pages   map[string]*jingSiHostPage
}

func newJingSiHostPages() *jingSiHostPages {
	return &jingSiHostPages{idle: jingSiPageIdle, pages: map[string]*jingSiHostPage{}}
}

func (p *jingSiHostPages) enterSession(session string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.session != session {
		p.session = session
		clear(p.pages)
	}
}

// current is the page the conversation used last.
func (p *jingSiHostPages) current(conversation string) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	id, used := "", uint64(0)
	for key, page := range p.pages {
		if page.conversation == conversation && page.used > used {
			id, used = key, page.used
		}
	}
	return id
}

func (p *jingSiHostPages) owns(conversation, id string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	page := p.pages[id]
	return page != nil && page.conversation == conversation
}

func (p *jingSiHostPages) use(conversation, execution, id string, scope map[string]any) {
	if id == "" {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.clock++
	p.pages[id] = &jingSiHostPage{conversation: conversation, execution: execution, used: p.clock, scope: scope}
}

func (p *jingSiHostPages) forget(id string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.pages, id)
}

// keep leaves the conversation's pages open for its next message.
func (p *jingSiHostPages) keep(adapter browserautomation.Adapter, conversation string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	kept := false
	for _, page := range p.pages {
		if page.conversation == conversation {
			page.idleSince, kept = time.Now(), true
		}
	}
	if kept {
		time.AfterFunc(p.idle, func() {
			p.close(context.Background(), adapter, func(page *jingSiHostPage) bool {
				return !page.idleSince.IsZero() && time.Since(page.idleSince) >= p.idle
			})
		})
	}
}

func (p *jingSiHostPages) closeExecution(ctx context.Context, adapter browserautomation.Adapter, execution string) {
	p.close(ctx, adapter, func(page *jingSiHostPage) bool { return page.execution == execution })
}

// close closes the matching pages. They are given up first, so nothing can
// go on with one even if the browser refuses to close it.
func (p *jingSiHostPages) close(ctx context.Context, adapter browserautomation.Adapter, match func(*jingSiHostPage) bool) {
	p.mu.Lock()
	session, closing := p.session, map[string]map[string]any{}
	for id, page := range p.pages {
		if match(page) {
			closing[id] = page.scope
			delete(p.pages, id)
		}
	}
	p.mu.Unlock()
	if len(closing) == 0 || adapter == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), jingSiPageCloseLimit)
	defer cancel()
	for id, scope := range closing {
		if err := closeJingSiPage(ctx, adapter, session, id, scope); err != nil {
			slog.Warn("jingsi task page not closed", "page_id", id, "error", err)
		}
	}
}

func closeJingSiPage(ctx context.Context, adapter browserautomation.Adapter, session, id string, scope map[string]any) error {
	if reporter, ok := adapter.(browserautomation.OwnerControlReporter); ok {
		// Listing pages would start a browser session only to look into it.
		if _, _, err := reporter.OwnerHoldsControl(ctx, scope); errors.Is(err, browserautomation.ErrNoBrowserSession) {
			return nil
		}
	}
	listed, err := adapter.Call(ctx, toolspec.BrowserListTabs, maps.Clone(scope))
	if err != nil {
		return err
	}
	if listed.ProviderSessionRef != session || !slices.ContainsFunc(listed.Pages, func(page any) bool { return jingSiPageID(page) == id }) {
		return nil
	}
	args := maps.Clone(scope)
	args["page_id"] = id
	_, err = adapter.Call(ctx, toolspec.BrowserClose, args)
	return err
}

func jingSiPageID(value any) string {
	page, _ := value.(map[string]any)
	id, _ := page["page_id"].(string)
	return browserautomation.NormalizePageID(id)
}

func jingSiSelectedPage(pages []any) string {
	for _, value := range pages {
		page, _ := value.(map[string]any)
		if selected, _ := page["selected"].(bool); selected {
			return jingSiPageID(value)
		}
	}
	return ""
}

// jingSiHostBrowser is this host's browser as one execution sees it.
type jingSiHostBrowser struct {
	adapter                 browserautomation.Adapter
	pages                   *jingSiHostPages
	conversation, execution string
	// lasting reports that the conversation can go on with the pages.
	lasting bool
	// worked is set once the execution worked on a page, not only read one.
	worked atomic.Bool
}

var _ browserautomation.Adapter = (*jingSiHostBrowser)(nil)

// hostBrowser is nil for an execution placed on a desktop.
func (e jingSiAgentExecutor) hostBrowser(input jingsiruntime.ExecutionInput) *jingSiHostBrowser {
	adapter := e.runtime.Browser()
	if adapter == nil || input.Placement.Desktop() {
		return nil
	}
	host := &jingSiHostBrowser{adapter: adapter, pages: e.hostPages, execution: input.ExecutionID, conversation: "execution\x00" + input.ExecutionID}
	if input.GoalRun == nil && input.Context != nil && input.Context.SessionRef != "" {
		host.conversation, host.lasting = "conversation\x00"+input.Authorization.SpaceID+"\x00"+input.Context.SessionRef, true
	}
	return host
}

func jingSiPageScope(args map[string]any) map[string]any {
	scope := map[string]any{}
	for _, key := range []string{"owner_id", "browser_profile_id"} {
		if value, ok := args[key]; ok {
			scope[key] = value
		}
	}
	return scope
}

func (b *jingSiHostBrowser) use(id string, args map[string]any) {
	b.pages.use(b.conversation, b.execution, id, jingSiPageScope(args))
}

// ownPage names the page a call works on: the one it asks for, which must be
// the conversation's own, or the one the conversation used last. Without the
// name the browser would take whichever page is in front.
func (b *jingSiHostBrowser) ownPage(args map[string]any) (map[string]any, string, error) {
	id, _ := args["page_id"].(string)
	if id = browserautomation.NormalizePageID(id); id == "" {
		id = b.pages.current(b.conversation)
	}
	if id == "" || !b.pages.owns(b.conversation, id) {
		return nil, "", errJingSiPage
	}
	args = maps.Clone(args)
	args["page_id"] = id
	return args, id, nil
}

func (b *jingSiHostBrowser) Call(ctx context.Context, tool string, args map[string]any) (browserautomation.Result, error) {
	url, _ := args["url"].(string)
	opens := tool == toolspec.BrowserOpen || tool == toolspec.BrowserSnapshot && strings.TrimSpace(url) != ""
	id := ""
	if !opens && tool != toolspec.BrowserListTabs {
		var err error
		if args, id, err = b.ownPage(args); err != nil {
			return browserautomation.Result{}, err
		}
	}
	result, err := b.adapter.Call(ctx, tool, args)
	if err != nil {
		return result, err
	}
	b.pages.enterSession(result.ProviderSessionRef)
	switch {
	case tool == toolspec.BrowserOpen:
		id = jingSiSelectedPage(result.Pages)
	case opens:
		id = jingSiPageID(result.Output)
	case tool == toolspec.BrowserClose:
		b.pages.forget(id)
		id = ""
	}
	if id != "" {
		b.use(id, args)
		b.worked.Store(true)
	}
	switch tool {
	case toolspec.BrowserListTabs, toolspec.BrowserOpen, toolspec.BrowserClose:
		b.hideOthers(&result)
	}
	return result, nil
}

// hideOthers leaves only the conversation's own pages in a list of pages.
func (b *jingSiHostBrowser) hideOthers(result *browserautomation.Result) {
	output, _ := result.Output.(map[string]any)
	listed := result.Pages
	if listed == nil {
		listed, _ = output["pages"].([]any)
	}
	current, pages := b.pages.current(b.conversation), []any{}
	for _, value := range listed {
		id := jingSiPageID(value)
		if id == "" || !b.pages.owns(b.conversation, id) {
			continue
		}
		page := maps.Clone(value.(map[string]any))
		page["selected"] = id == current
		pages = append(pages, page)
	}
	filtered := maps.Clone(output)
	if filtered == nil {
		filtered = map[string]any{}
	}
	maps.Copy(filtered, browserautomation.PagesOutput(pages))
	result.Output, result.Text = filtered, filtered["text"].(string)
	if result.Pages != nil {
		result.Pages = pages
	}
}

func (b *jingSiHostBrowser) ReadPage(ctx context.Context, url string, args map[string]any) (browserautomation.PageReadResult, error) {
	if reuse, _ := args["reuse_active_page"].(bool); reuse {
		var err error
		if args, _, err = b.ownPage(args); err != nil {
			return browserautomation.PageReadResult{}, err
		}
	}
	result, err := b.adapter.ReadPage(ctx, url, args)
	if err == nil {
		b.pages.enterSession(result.ProviderSessionRef)
		b.use(browserautomation.NormalizePageID(result.PageID), args)
	}
	return result, err
}

func (b *jingSiHostBrowser) Health(ctx context.Context, args map[string]any) (browserautomation.Result, error) {
	return b.adapter.Health(ctx, args)
}

// Close leaves the browser alone: it is the host's.
func (b *jingSiHostBrowser) Close() error { return nil }

// settleHostBrowser ends the browser work of one step of an execution. An
// execution that waits for the owner keeps its pages. One that finished keeps
// them for the conversation; one that did not leaves nothing behind.
func (e jingSiAgentExecutor) settleHostBrowser(ctx context.Context, b *jingSiHostBrowser, input jingsiruntime.ExecutionInput, output jingsiruntime.ExecutionOutput, err error) jingsiruntime.ExecutionOutput {
	if b == nil || err == nil && output.State == "approval_required" {
		return output
	}
	if err == nil && output.State == "succeeded" && input.Screenshot && b.worked.Load() {
		shot, shotErr := e.resultScreenshot(ctx, b, input)
		if shotErr != nil {
			slog.Warn("jingsi task has no result screenshot", "execution_id", input.ExecutionID, "error", shotErr)
		}
		output.Screenshot = shot
	}
	if b.lasting && err == nil && output.State != "failed" && output.State != "canceled" && output.State != "timed_out" {
		b.pages.keep(b.adapter, b.conversation)
		return output
	}
	b.pages.closeExecution(ctx, b.adapter, b.execution)
	return output
}

// resultScreenshot stores what the task's page shows now where the owner's
// uploads are, so that every device of the owner can read it.
func (e jingSiAgentExecutor) resultScreenshot(ctx context.Context, b *jingSiHostBrowser, input jingsiruntime.ExecutionInput) (*jingsiruntime.ResultScreenshot, error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), jingSiScreenshotTime)
	defer cancel()
	raw, err := b.screenshot(ctx)
	if err != nil {
		return nil, err
	}
	root := ownerWorkspaceRoot(ctx, e.repository, app.DefaultOwnerID, e.defaultRoot)
	if root == "" {
		return nil, errors.New("no workspace is configured")
	}
	dir := filepath.Join(root, "media")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	now := time.Now()
	if input.Context != nil {
		if zone, zoneErr := time.LoadLocation(input.Context.ClientTimezone); zoneErr == nil && input.Context.ClientTimezone != "" {
			now = now.In(zone)
		}
	}
	name := jingSiText(input.Goal, "网页结果", "web-result") + now.Format("-20060102-150405") + ".jpg"
	file, name, err := workspacefiles.OpenVersionedFile(dir, name, 0o644)
	if err != nil {
		return nil, err
	}
	path := file.Name()
	_, writeErr := file.Write(raw)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		_ = os.Remove(path)
		return nil, err
	}
	key := filepath.Join("media", name)
	if _, err := e.repository.SaveArtifactObject(ctx, app.ArtifactObject{
		ID: app.NewID("obj"), Kind: "browser_result_screenshot", Backend: "workspace", Key: key, URI: "workspace://" + filepath.ToSlash(key),
		Path: path, ContentType: "image/jpeg", Bytes: len(raw), CreatedAt: time.Now().UTC(),
	}); err != nil {
		_ = os.Remove(path)
		return nil, err
	}
	sum := sha256.Sum256(raw)
	return &jingsiruntime.ResultScreenshot{
		ObjectRef: linkWorkspaceObjectID("", key), Name: name, MediaType: "image/jpeg", SizeBytes: int64(len(raw)), SHA256: hex.EncodeToString(sum[:]),
	}, nil
}

// screenshot is the visible part of the page used last, as a JPEG: phones
// fetch it over the link in small pieces.
func (b *jingSiHostBrowser) screenshot(ctx context.Context) ([]byte, error) {
	id := b.pages.current(b.conversation)
	b.pages.mu.Lock()
	page := b.pages.pages[id]
	b.pages.mu.Unlock()
	if page == nil {
		return nil, errJingSiPage
	}
	args := maps.Clone(page.scope)
	args["page_id"] = id
	result, err := b.adapter.Call(ctx, toolspec.BrowserScreenshot, args)
	if err != nil {
		return nil, err
	}
	output, _ := result.Output.(map[string]any)
	content, _ := output["content"].([]any)
	if len(content) == 0 {
		return nil, errors.New("the browser returned no picture")
	}
	picture, _ := content[0].(map[string]any)
	data, _ := picture["data"].(string)
	raw, err := base64.StdEncoding.DecodeString(data)
	if err != nil {
		return nil, err
	}
	decoded, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	if err := jpeg.Encode(&out, decoded, &jpeg.Options{Quality: 85}); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}
