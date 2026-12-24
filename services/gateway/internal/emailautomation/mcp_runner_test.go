package emailautomation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/browsercontrol"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
)

// fakeExtension is a minimal Automation Script MCP server: JSON-RPC over
// HTTP with the tools the mail runner uses.
type fakeExtension struct {
	signInPage bool
	t          *testing.T
	download   string
	provider   string
	revision   string

	mu      sync.Mutex
	calls   map[string]mcpCallEntry
	order   []string
	seq     int64
	reports []mailReportEntry
	handled map[string]int
	// handle returns the operation result (inside the envelope) or nil to
	// leave the call pending forever.
	handle func(handler string, params map[string]any, save func(index int, raw []byte) pageOriginal) any
	refuse map[string]bool
	lose   map[string]bool
	// unregistered hides the handlers until a tab_reload.
	unregistered bool
	reloads      int
	// replaces counts tab_replace calls; refuse["tab_replace"] models an
	// extension without the tool.
	replaces int
	// stale makes the page fail as a long-lived document does until a tab_reload.
	stale     bool
	noStorage bool
	// extra lists further providers with a granted tab of their own; the
	// envelope names the provider the call's params name.
	extra []string
}

func newFakeExtension(t *testing.T, provider string) (*fakeExtension, *MailScriptHost) {
	t.Helper()
	contract, err := LoadMailScriptContract()
	if err != nil {
		t.Fatal(err)
	}
	fake := &fakeExtension{t: t, download: t.TempDir(), provider: provider, revision: contract.Revision, calls: map[string]mcpCallEntry{}, handled: map[string]int{}, refuse: map[string]bool{}, lose: map[string]bool{}}
	server := httptest.NewServer(http.HandlerFunc(fake.serve))
	t.Cleanup(server.Close)
	token := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(token, []byte("secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	host, err := NewMailScriptHost(MailScriptHostConfig{Endpoint: server.URL + "/mcp", TokenFile: token, PollInterval: 10 * time.Millisecond}, contract)
	if err != nil {
		t.Fatal(err)
	}
	return fake, host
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
	if err := json.Unmarshal(raw, &request); err != nil {
		http.Error(w, "bad", http.StatusBadRequest)
		return
	}
	if len(request.ID) == 0 {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	var result any
	switch request.Method {
	case "initialize":
		w.Header().Set("Mcp-Session-Id", "session")
		result = map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{}, "serverInfo": map[string]any{"name": "violentmonkey", "version": "0.2.0"}}
	case "tools/call":
		structured, isError := f.tool(request.Params.Name, request.Params.Arguments)
		if isError {
			result = map[string]any{"isError": true, "content": []any{map[string]any{"type": "text", "text": "refused"}}}
		} else {
			result = map[string]any{"content": []any{}, "structuredContent": structured}
		}
	default:
		result = map[string]any{}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": json.RawMessage(request.ID), "result": result})
}

func providerOrigin(provider string) string {
	return map[string]string{app.EmailProviderGmail: "https://mail.google.com", app.EmailProviderQQMail: "https://wx.mail.qq.com", app.EmailProviderOutlook: "https://outlook.live.com"}[provider]
}

func (f *fakeExtension) origin() string { return providerOrigin(f.provider) }

func (f *fakeExtension) tool(name string, args map[string]any) (any, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.refuse[name] {
		return nil, true
	}
	switch name {
	case "tab_open":
		// The provider page is on the provider's sign-in page.
		if f.signInPage {
			return map[string]any{"tabId": 30, "url": "https://login.example/", "opened": false, "granted": false, "managed": false}, false
		}
		return nil, true
	case "tabs_list":
		tabs := []any{map[string]any{"tabId": 7, "url": f.origin() + "/mail/u/0/", "title": "mail"}}
		for index, provider := range f.extra {
			tabs = append(tabs, map[string]any{"tabId": 8 + index, "url": providerOrigin(provider) + "/mail/", "title": "mail"})
		}
		return map[string]any{"tabs": tabs}, false
	case "tab_reload":
		f.reloads++
		f.unregistered = false
		f.stale = false
		return map[string]any{"tabId": 7, "url": f.origin(), "loadId": fmt.Sprintf("load-%d", f.reloads)}, false
	case "tab_replace":
		f.replaces++
		f.unregistered = false
		f.stale = false
		return map[string]any{"tabId": 7, "url": f.origin() + "/"}, false
	case "tab_scripts":
		return map[string]any{"url": f.origin(), "loadId": fmt.Sprintf("load-%d", f.reloads), "scripts": []any{}}, false
	case "script_handlers":
		if f.unregistered {
			return map[string]any{"scripts": []any{}}, false
		}
		handlers := []any{}
		for _, name := range []string{"probe", "discover", "collect_page", "capture", "read", "enumerate_thread", "mark_read", "observe", "send"} {
			handlers = append(handlers, map[string]any{"name": name})
		}
		return map[string]any{"scripts": []any{map[string]any{"scriptId": 2, "frameId": 0, "handlers": handlers}}}, false
	case "file_storage":
		if f.noStorage {
			return map[string]any{"directory": "automation-script", "downloadDirectory": nil}, false
		}
		return map[string]any{"directory": "automation-script", "downloadDirectory": f.download}, false
	case "script_call":
		callID := args["callId"].(string)
		handler := args["handler"].(string)
		if existing, ok := f.calls[callID]; ok {
			return map[string]any{"result": existing}, false
		}
		params, _ := args["params"].(map[string]any)
		f.handled[handler]++
		f.seq++
		entry := mcpCallEntry{Kind: "call", CallID: callID, Handler: handler, ScriptID: 2, DocumentID: "doc", Seq: f.seq, Status: "pending"}
		save := func(index int, raw []byte) pageOriginal {
			directory := filepath.Join(f.download, "automation-script", filepath.FromSlash(params["save_directory"].(string)), strings.TrimSpace(string(rune('0'+index))))
			if err := os.MkdirAll(directory, 0o700); err != nil {
				f.t.Fatal(err)
			}
			path := filepath.Join(directory, "message.eml")
			if err := os.WriteFile(path, raw, 0o600); err != nil {
				f.t.Fatal(err)
			}
			return pageOriginal{FileID: "file-" + callID, Path: path, Size: int64(len(raw)), SHA256: digestBytes(raw), MimeType: "message/rfc822"}
		}
		if value := f.handle(handler, params, save); value != nil {
			provider := f.provider
			if named, ok := params["provider"].(string); ok && named != "" {
				provider = named
			}
			envelope, _ := json.Marshal(map[string]any{"envelope": 1, "script_revision": f.revision, "provider": provider, "operation": handler, "result": value})
			entry.Value, entry.Status = envelope, "completed"
		}
		f.calls[callID] = entry
		f.order = append(f.order, callID)
		pending := entry
		pending.Status, pending.Value = "pending", nil
		return map[string]any{"result": pending}, false
	case "script_results":
		if callID, ok := args["callId"].(string); ok {
			entry, found := f.calls[callID]
			if !found || f.lose[callID] {
				return map[string]any{"entries": []any{}, "nextSeq": f.seq, "dropped": 0}, false
			}
			return map[string]any{"entries": []any{entry}, "nextSeq": f.seq, "dropped": 0}, false
		}
		after := int64(args["afterSeq"].(float64))
		entries := []any{}
		for _, report := range f.reports {
			if report.Seq > after {
				entries = append(entries, report)
			}
		}
		return map[string]any{"entries": entries, "nextSeq": f.seq, "dropped": 0}, false
	}
	return nil, true
}

func (f *fakeExtension) report(value map[string]any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.seq++
	raw, _ := json.Marshal(value)
	f.reports = append(f.reports, mailReportEntry{Kind: "report", ScriptID: 2, DocumentID: "doc", Seq: f.seq, Value: raw})
}

func (f *fakeExtension) count(handler string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.handled[handler]
}

// handlers lists the handler of every dispatched call, in dispatch order.
func (f *fakeExtension) handlers() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]string, 0, len(f.order))
	for _, id := range f.order {
		out = append(out, f.calls[id].Handler)
	}
	return out
}

// last is the handler of the most recent dispatched call.
func (f *fakeExtension) last() string {
	handlers := f.handlers()
	if len(handlers) == 0 {
		return ""
	}
	return handlers[len(handlers)-1]
}

// mailBrowserState is a browser-control credential status a test can change
// between calls; onStatus runs before each read.
type mailBrowserState struct {
	status   browsercontrol.Status
	onStatus func()
}

type fakeMailBrowser struct {
	generation int64
	// state, when set, replaces the fixed generation.
	state *mailBrowserState
}

func (b fakeMailBrowser) Status(context.Context) browsercontrol.Status {
	if b.state != nil {
		if b.state.onStatus != nil {
			b.state.onStatus()
		}
		return b.state.status
	}
	return browsercontrol.Status{Configured: true, CredentialGeneration: b.generation}
}

func (b fakeMailBrowser) AcquireSession(context.Context, string, time.Duration, time.Duration) (browsercontrol.Session, error) {
	return nil, errors.New("no session")
}

func newTestMCPRunner(t *testing.T, provider string) (*fakeExtension, *MCPRunner, *store.MemoryStore, string) {
	t.Helper()
	return newTestMCPRunnerWithBrowser(t, provider, fakeMailBrowser{generation: 7})
}

func newTestMCPRunnerWithBrowser(t *testing.T, provider string, browser mailBrowser) (*fakeExtension, *MCPRunner, *store.MemoryStore, string) {
	t.Helper()
	fake, host := newFakeExtension(t, provider)
	// The capture root must be its own real path (macOS temp dirs are links).
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	st := store.NewMemoryStore()
	runner := NewMCPRunner(MCPRunnerOptions{Host: host, Browser: browser, WorkspaceRoot: root, Ledger: st})
	t.Cleanup(func() { _ = runner.Close() })
	return fake, runner, st, root
}

// defaultMailResult answers a probe as ready and a send as sent to the
// recipients in its params, as a healthy provider page does.
func defaultMailResult(handler string, params map[string]any) any {
	provider, _ := params["provider"].(string)
	switch handler {
	case "probe":
		return map[string]any{"schema_version": 1, "status": "ready", "provider": provider, "account_hint": "a***@gmail.com"}
	case "send":
		message, _ := params["message"].(map[string]any)
		return map[string]any{"schema_version": 1, "status": "sent", "provider": provider, "recipient_digest": managedRecipientDigest(stringList(message["to"]), stringList(message["cc"]))}
	}
	return nil
}

func stringList(value any) []string {
	out := []string{}
	items, _ := value.([]any)
	for _, item := range items {
		if text, ok := item.(string); ok {
			out = append(out, text)
		}
	}
	return out
}

const testEML = "From: Sender <sender@example.test>\r\nTo: owner@example.test\r\nSubject: Hello\r\nDate: Mon, 07 Sep 2026 10:00:00 +0800\r\nMessage-ID: <m1@example.test>\r\n\r\nbody\r\n"

func TestMCPRunnerCaptureCommitsAppCLILayoutAndReplaysFromJournal(t *testing.T) {
	fake, runner, _, root := newTestMCPRunner(t, app.EmailProviderGmail)
	target := app.EmailCaptureTarget{AccountAddress: "owner@example.test", ProviderMessageID: "message", ProviderSelectionID: "selection", Folder: "inbox"}
	fake.handle = func(handler string, params map[string]any, save func(int, []byte) pageOriginal) any {
		if handler != "capture" || params["operation_id"] == nil || params["save_directory"] == nil {
			t.Fatalf("unexpected call %s %v", handler, params)
		}
		received := "2026-09-07T02:00:00.000Z"
		return pageReadResult{SchemaVersion: 1, Status: "collected", Provider: "gmail",
			Message:  &pageMessage{AccountAddress: target.AccountAddress, ProviderMessageID: "message", ProviderSelectionID: "selection", Folder: "inbox", ReceivedAt: &received, ReadState: "unread"},
			Original: func() *pageOriginal { o := save(0, []byte(testEML)); return &o }()}
	}
	provider, _ := DefaultRegistry().Get(app.EmailProviderGmail)
	request := validReadRequest()
	request.Target = &target
	result, err := runner.Read(t.Context(), provider, request)
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != "collected" || result.Capture == nil || result.Capture.ReadState != "unread" || !strings.HasPrefix(result.Capture.ManifestPath, "email/2026/09/07/") {
		t.Fatalf("result = %+v", result)
	}
	if err := verifyCapture(t.Context(), root, request, result); err != nil {
		t.Fatalf("Gateway verification failed: %v", err)
	}
	manifest, _ := os.ReadFile(filepath.Join(root, filepath.FromSlash(result.Capture.ManifestPath)))
	if !strings.Contains(string(manifest), `"message_id": "<m1@example.test>"`) || !strings.Contains(string(manifest), `"received_source": "eml_date"`) {
		t.Fatalf("manifest = %s", manifest)
	}
	if entries, _ := os.ReadDir(filepath.Join(fake.download, "automation-script", "mail")); len(entries) != 0 {
		t.Fatalf("save directory left behind: %v", entries)
	}
	again, err := runner.Read(t.Context(), provider, request)
	if err != nil || again.Capture.ManifestSHA256 != result.Capture.ManifestSHA256 || fake.count("capture") != 1 {
		t.Fatalf("replay = %+v err=%v calls=%d", again, err, fake.count("capture"))
	}
}

func TestMCPRunnerRejectsAnotherScriptRevisionAndErrorResults(t *testing.T) {
	fake, runner, _, _ := newTestMCPRunner(t, app.EmailProviderGmail)
	provider, _ := DefaultRegistry().Get(app.EmailProviderGmail)
	fake.handle = func(string, map[string]any, func(int, []byte) pageOriginal) any {
		return map[string]any{"schema_version": 1, "status": "error", "provider": "gmail", "code": "email_login_required"}
	}
	if _, err := runner.Probe(t.Context(), provider, "probe:test", 0); ErrorCode(err) != app.ToolErrorEmailLoginRequired {
		t.Fatalf("login err = %v", err)
	}
	fake.revision = "mail-userscripts.0"
	fake.handle = func(string, map[string]any, func(int, []byte) pageOriginal) any {
		return map[string]any{"schema_version": 1, "status": "ready", "provider": "gmail"}
	}
	if _, err := runner.Probe(t.Context(), provider, "probe:test2", 0); ErrorCode(err) != app.ToolErrorEmailScriptInvalidOutput {
		t.Fatalf("revision err = %v", err)
	}
}

func TestMCPRunnerCollectPageIsolatesFailuresAndReplaysBatch(t *testing.T) {
	fake, runner, _, root := newTestMCPRunner(t, app.EmailProviderGmail)
	request := pageRequest()
	good := app.EmailCaptureTarget{AccountAddress: "owner@example.test", ProviderMessageID: "good", ProviderSelectionID: "thread", Folder: "inbox"}
	bad := app.EmailCaptureTarget{AccountAddress: "owner@example.test", ProviderMessageID: "bad", ProviderSelectionID: "thread", Folder: "inbox"}
	discovery := app.EmailDiscoveryResult{SchemaVersion: 1, Provider: "gmail", Status: "listed", AccountAddress: "owner@example.test", Candidates: []app.EmailCaptureTarget{good, bad},
		Coverage: app.EmailDiscoveryCoverage{Scope: "inbound_received", Lane: "recent_inbound", ScanComplete: true, BoundaryQualified: true, ScannedRows: 2}, ObservedAt: time.Now().UTC()}
	fake.handle = func(handler string, params map[string]any, save func(int, []byte) pageOriginal) any {
		return map[string]any{"schema_version": 1, "provider": "gmail", "account_address": "owner@example.test", "discovery": discovery,
			"captures": []any{map[string]any{"target": good, "message": pageMessage{AccountAddress: good.AccountAddress, ProviderMessageID: "good", ProviderSelectionID: "thread", Folder: "inbox"}, "original": save(0, []byte(testEML))}},
			"failures": []any{map[string]any{"target": bad, "error_code": "source_too_large", "failure_scope": "provider_operational", "qualified": false}}}
	}
	provider, _ := DefaultRegistry().Get(app.EmailProviderGmail)
	page, err := runner.CollectPage(t.Context(), provider, request)
	if err != nil {
		t.Fatal(err)
	}
	if page.Status != "partial" || len(page.Captures) != 1 || len(page.Failures) != 1 || page.Failures[0].ErrorCode != "source_too_large" {
		t.Fatalf("page = %+v", page)
	}
	binding := request
	binding.Target, binding.Discovery = &page.Captures[0].Target, nil
	binding.InvocationID = PageCaptureInvocationID(request.InvocationID, provider.ID, page.Captures[0].Target)
	if err := verifyCapture(t.Context(), root, binding, page.Captures[0].Result); err != nil {
		t.Fatalf("capture verification: %v", err)
	}
	again, err := runner.CollectPage(t.Context(), provider, request)
	if err != nil || again.PageID != page.PageID || fake.count("collect_page") != 1 {
		t.Fatalf("replay page=%s want %s err=%v calls=%d", again.PageID, page.PageID, err, fake.count("collect_page"))
	}
}

func sendRequest(provider Provider) SendRequest {
	return SendRequest{Provider: provider.ID, Account: app.EmailAccountDefault, Mode: "compose", AccountAddress: "owner@example.test", To: []string{"friend@example.test"},
		Subject: "Hello", Body: "Body", InvocationID: "email_send_" + randomHex(8), BrowserCredentialGeneration: 7, ProbeRevision: provider.Probe.Revision, ScriptRevision: provider.Send.Revision}
}

func TestMCPSendLedgerNeverDispatchesTwice(t *testing.T) {
	fake, runner, st, _ := newTestMCPRunner(t, app.EmailProviderQQMail)
	provider, _ := DefaultRegistry().Get(app.EmailProviderQQMail)
	ctx := withMailSend(t.Context(), "owner", "")
	digest := managedRecipientDigest([]string{"friend@example.test"}, nil)
	fake.handle = func(handler string, params map[string]any, _ func(int, []byte) pageOriginal) any {
		return pageSendResult{SchemaVersion: 1, Status: "sent", Provider: provider.ID, RecipientDigest: digest, ProviderMessageID: "ZC123"}
	}
	request := sendRequest(provider)
	sent, err := runner.Send(ctx, provider, request)
	if err != nil || sent.Status != "sent" || sent.ProviderMessageID != "ZC123" || sent.Lifecycle != nil {
		t.Fatalf("send = %+v err=%v", sent, err)
	}
	row, found, _ := st.GetEmailSendOperation(t.Context(), "owner", request.InvocationID)
	if !found || row.State != store.EmailSendSent {
		t.Fatalf("ledger = %+v", row)
	}
	if replay, err := runner.Send(ctx, provider, request); err != nil || replay.Status != "sent" || fake.count("send") != 1 {
		t.Fatalf("replay = %+v err=%v calls=%d", replay, err, fake.count("send"))
	}

	// A lost result is unknown, and the same operation is never dispatched again.
	lost := sendRequest(provider)
	fake.mu.Lock()
	fake.lose[lost.InvocationID] = true
	fake.mu.Unlock()
	fake.handle = func(string, map[string]any, func(int, []byte) pageOriginal) any { return nil }
	if _, err := runner.Send(ctx, provider, lost); ErrorCode(err) != app.ToolErrorEmailSendOutcomeUnknown {
		t.Fatalf("lost err = %v", err)
	}
	if _, err := runner.Send(ctx, provider, lost); ErrorCode(err) != app.ToolErrorEmailSendOutcomeUnknown || fake.count("send") != 2 {
		t.Fatalf("second lost err = %v calls=%d", err, fake.count("send"))
	}
	if row, _, _ := st.GetEmailSendOperation(t.Context(), "owner", lost.InvocationID); row.State != store.EmailSendUnknown {
		t.Fatalf("lost ledger = %+v", row)
	}

	// A refused call never reached a page: not dispatched.
	refused := sendRequest(provider)
	fake.mu.Lock()
	fake.refuse["script_call"] = true
	fake.mu.Unlock()
	if _, err := runner.Send(ctx, provider, refused); ErrorCode(err) != app.ToolErrorEmailSendNotDispatched {
		t.Fatalf("refused err = %v", err)
	}
	if row, _, _ := st.GetEmailSendOperation(t.Context(), "owner", refused.InvocationID); row.State != store.EmailSendNotSent {
		t.Fatalf("refused ledger = %+v", row)
	}
	fake.mu.Lock()
	fake.refuse["script_call"] = false
	fake.mu.Unlock()

	// A listed QQ rejection is a Gateway-built not_sent proof.
	rejected := sendRequest(provider)
	fake.handle = func(string, map[string]any, func(int, []byte) pageOriginal) any {
		return map[string]any{"schema_version": 1, "status": "not_sent", "provider": provider.ID, "recipient_digest": digest, "rejection": map[string]any{"reason": "PROVIDER_LOGIN_REJECTED", "provider_code": -5012}}
	}
	result, err := runner.Send(ctx, provider, rejected)
	if err != nil || result.Status != "not_sent" || !result.NotSent.ValidFor(rejected.InvocationID, provider.ID) || result.NotSent.RejectionErrorCode(provider.ID) != app.EmailSendRejectedLoginRequired {
		t.Fatalf("rejected = %+v err=%v", result, err)
	}
}

func TestMCPSendReconcileReadsTheOriginalMarker(t *testing.T) {
	fake, runner, st, _ := newTestMCPRunner(t, app.EmailProviderOutlook)
	provider, _ := DefaultRegistry().Get(app.EmailProviderOutlook)
	ctx := withMailSend(t.Context(), "owner", "")
	request := sendRequest(provider)
	digest := managedRecipientDigest(request.To, request.CC)
	marked := map[string]bool{}
	dispatches := 0
	fake.handle = func(handler string, params map[string]any, _ func(int, []byte) pageOriginal) any {
		operation := params["operation_id"].(string)
		status := "unknown"
		if params["mode"] == "reconcile" {
			if marked[operation] {
				status = "sent"
			}
		} else {
			dispatches++
			marked[operation] = true // Provider accepted; the initial receipt was lost.
		}
		return pageSendResult{SchemaVersion: 1, Status: status, Provider: provider.ID, RecipientDigest: digest}
	}
	if _, err := runner.Send(ctx, provider, request); ErrorCode(err) != app.ToolErrorEmailSendOutcomeUnknown {
		t.Fatalf("initial outcome = %v", err)
	}
	request.Mode = "reconcile"
	for range 2 {
		if result, err := runner.Send(ctx, provider, request); err != nil || result.Status != "sent" {
			t.Fatalf("reconcile = %+v err=%v", result, err)
		}
	}
	if row, _, _ := st.GetEmailSendOperation(t.Context(), "owner", request.InvocationID); row.State != store.EmailSendSent || dispatches != 1 || fake.count("send") != 2 {
		t.Fatalf("ledger=%+v dispatches=%d calls=%d", row, dispatches, fake.count("send"))
	}
}

func TestSendLedgerRecoversAndResolves(t *testing.T) {
	st := store.NewMemoryStore()
	ledger := NewSendLedger(st)
	ctx := t.Context()
	for _, id := range []string{"reserved", "dispatched"} {
		if _, _, err := ledger.Reserve(ctx, "owner", store.EmailSendOperation{OperationID: id, Provider: "qq_mail"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, applied, err := ledger.Transition(ctx, "owner", []string{store.EmailSendReserved}, store.EmailSendOperation{OperationID: "dispatched", State: store.EmailSendDispatched}); err != nil || !applied {
		t.Fatalf("dispatch applied=%v err=%v", applied, err)
	}
	if changed, err := ledger.Recover(ctx, "owner"); err != nil || changed != 2 {
		t.Fatalf("recover changed=%d err=%v", changed, err)
	}
	reserved, _, _ := ledger.Get(ctx, "owner", "reserved")
	dispatched, _, _ := ledger.Get(ctx, "owner", "dispatched")
	if reserved.State != store.EmailSendNotSent || dispatched.State != store.EmailSendUnknown {
		t.Fatalf("recovered %s %s", reserved.State, dispatched.State)
	}
	if _, err := ledger.Resolve(ctx, "owner", "reserved", "confirmed_sent"); err == nil {
		t.Fatal("not_sent operation accepted a resolution")
	}
	resolved, err := ledger.Resolve(ctx, "owner", "dispatched", "confirmed_not_sent")
	if err != nil || resolved.State != store.EmailSendNotSent || resolved.Resolution != "confirmed_not_sent" {
		t.Fatalf("resolved = %+v err=%v", resolved, err)
	}
}

func TestMCPObserverTurnsReportsIntoEvents(t *testing.T) {
	fake, runner, _, _ := newTestMCPRunner(t, app.EmailProviderQQMail)
	fake.handle = func(handler string, params map[string]any, _ func(int, []byte) pageOriginal) any {
		return map[string]any{"schema_version": 1, "status": "watching", "provider": "qq_mail", "document": "doc-1", "sequence": 1}
	}
	transport := NewMCPObserverTransport(runner)
	binding := browsercontrol.MailObserverBinding{Provider: "qq_mail", OwnerScope: strings.Repeat("a", 64), MailboxID: "mb_1", AccountAddress: "owner@example.test", BindingGeneration: 1}
	lease, err := transport.ReconcileMailObservers(t.Context(), []browsercontrol.MailObserverBinding{binding})
	if err != nil || len(lease.Watches) != 1 || lease.Watches[0].State != "watching" {
		t.Fatalf("lease = %+v err=%v", lease, err)
	}
	observer := transport.watches[watchKey(binding)].observerID
	fake.report(map[string]any{"observer_id": observer, "document": "doc-1", "sequence": 2, "kind": "liveness", "account_ok": true})
	fake.report(map[string]any{"observer_id": observer, "document": "doc-1", "sequence": 3, "kind": "mailbox_changed", "account_ok": true, "reason": "qq_inbound_envelope", "targets": []any{map[string]any{"provider_message_id": "ZC1"}}})
	fake.report(map[string]any{"observer_id": observer, "document": "doc-1", "sequence": 5, "kind": "liveness", "account_ok": true})
	kinds := []string{}
	for attempt := 0; attempt < 5 && len(kinds) < 3; attempt++ {
		batch, err := transport.PollMailObservers(t.Context(), lease)
		if err != nil {
			t.Fatal(err)
		}
		for _, event := range batch.Events {
			kinds = append(kinds, event.Kind+":"+event.Reason)
			if err := transport.AckMailObservers(t.Context(), lease, event.Sequence); err != nil {
				t.Fatal(err)
			}
		}
	}
	want := "resync_required:registration,mailbox_changed:qq_inbound_envelope,resync_required:sequence_gap"
	if strings.Join(kinds, ",") != want {
		t.Fatalf("events = %v", kinds)
	}
}

func TestAttachmentServerTokensAreSingleUse(t *testing.T) {
	server := NewAttachmentServer()
	t.Cleanup(func() { _ = server.Close() })
	file := filepath.Join(t.TempDir(), "a.txt")
	if err := os.WriteFile(file, []byte("abc"), 0o600); err != nil {
		t.Fatal(err)
	}
	refs, revoke, err := server.Grant("email_send_x", "", []app.EmailSendAttachment{{Name: "a.txt", SizeBytes: 3, SHA256: "sha256:x", StagedPath: file}}, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	defer revoke()
	if !strings.HasPrefix(refs[0].URL, "http://127.0.0.1:") {
		t.Fatalf("url = %s", refs[0].URL)
	}
	get := func(url string) int {
		response, err := http.Get(url)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		_, _ = io.ReadAll(response.Body)
		return response.StatusCode
	}
	if code := get(strings.Replace(refs[0].URL, "token=", "token=0", 1)); code != http.StatusForbidden {
		t.Fatalf("wrong token = %d", code)
	}
	if code := get(refs[0].URL); code != http.StatusOK {
		t.Fatalf("first = %d", code)
	}
	if code := get(refs[0].URL); code != http.StatusForbidden {
		t.Fatalf("reuse = %d", code)
	}
}

func TestProbeHeadersKeepsAppCLISemantics(t *testing.T) {
	metadata, err := probeHeaders([]byte("Subject: one\r\nFrom: a@example.test\r\nSubject: two\r\n  folded\r\nMessage-ID:\r\n <id@x>\r\n\r\nbody"))
	if err != nil {
		t.Fatal(err)
	}
	if metadata.Subject != "one folded" || metadata.MessageID == nil || *metadata.MessageID != "<id@x>" || metadata.Date != nil || metadata.HeaderBytes != 80 {
		t.Fatalf("metadata = %+v %v", metadata, *metadata.MessageID)
	}
	if _, err := probeHeaders([]byte("Subject: x\r\n\r\n")); err == nil {
		t.Fatal("missing From accepted")
	}
	day, err := receivedDate(nil, "2026-09-07T23:30:00-02:00", "2026-01-01T00:00:00.000Z")
	if err != nil || day.DatePath != "2026/09/08" || day.Source != "list_row" || day.ReceivedAt != "2026-09-08T01:30:00.000Z" {
		t.Fatalf("day = %+v err=%v", day, err)
	}
}

func TestMailScriptHostReloadsAGrantedTabWithoutHandlers(t *testing.T) {
	fake, host := newFakeExtension(t, app.EmailProviderGmail)
	fake.unregistered = true
	target, err := host.Resolve(t.Context(), app.EmailProviderGmail)
	if err != nil || target.ScriptID != 2 || fake.reloads != 1 {
		t.Fatalf("target=%+v err=%v reloads=%d", target, err, fake.reloads)
	}
}

func TestMailScriptHostUsesConfiguredDownloadRootUntilConfirmed(t *testing.T) {
	fake, host := newFakeExtension(t, app.EmailProviderGmail)
	fake.noStorage = true
	if _, err := host.SaveRoot(t.Context()); !errors.Is(err, errMailStorageUnresolved) {
		t.Fatalf("unconfigured err = %v", err)
	}
	host.config.DownloadDirectory = fake.download
	if root, err := host.SaveRoot(t.Context()); err != nil || root != filepath.Join(fake.download, "automation-script", "mail") {
		t.Fatalf("root=%s err=%v", root, err)
	}
	fake.noStorage = false
	host.config.DownloadDirectory = "/elsewhere"
	if _, err := host.SaveRoot(t.Context()); !errors.Is(err, errMailStorageMismatch) {
		t.Fatalf("mismatch err = %v", err)
	}
}

func TestAttachmentServerOverUnixSocket(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "att")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	socket := filepath.Join(dir, "a.sock")
	server := NewSocketAttachmentServer(socket, "http://127.0.0.1:5679")
	t.Cleanup(func() { _ = server.Close() })
	file := filepath.Join(dir, "a.txt")
	if err := os.WriteFile(file, []byte("abc"), 0o600); err != nil {
		t.Fatal(err)
	}
	refs, revoke, err := server.Grant("email_send_y", "", []app.EmailSendAttachment{{Name: "a.txt", SizeBytes: 3, SHA256: "sha256:x", StagedPath: file}}, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	defer revoke()
	if !strings.HasPrefix(refs[0].URL, "http://127.0.0.1:5679/mail-attachments/email_send_y/0?token=") {
		t.Fatalf("url = %s", refs[0].URL)
	}
	client := &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", socket)
	}}}
	response, err := client.Get(refs[0].URL)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(response.Body)
	response.Body.Close()
	if response.StatusCode != http.StatusOK || string(body) != "abc" {
		t.Fatalf("status=%d body=%q", response.StatusCode, body)
	}
}

func TestMCPRunnerOpenLoginWaitsForTheManagedProviderTab(t *testing.T) {
	_, runner, _, _ := newTestMCPRunner(t, app.EmailProviderGmail)
	if err := runner.OpenLogin(t.Context(), Provider{ID: app.EmailProviderGmail}); err != nil {
		t.Fatalf("OpenLogin with an open provider tab: %v", err)
	}
	previous := managedTabWait
	managedTabWait = 0
	t.Cleanup(func() { managedTabWait = previous })
	if err := runner.OpenLogin(t.Context(), Provider{ID: app.EmailProviderOutlook}); ErrorCode(err) != app.ToolErrorEmailProviderUnavailable {
		t.Fatalf("OpenLogin without a provider tab = %v", err)
	}
}

func TestMCPRunnerReloadsAStaleDocumentOnceAndRetries(t *testing.T) {
	fake, runner, _, _ := newTestMCPRunner(t, app.EmailProviderGmail)
	provider, _ := DefaultRegistry().Get(app.EmailProviderGmail)
	fake.handle = func(handler string, params map[string]any, _ func(int, []byte) pageOriginal) any {
		if fake.stale {
			return map[string]any{"schema_version": 1, "status": "error", "provider": "gmail", "code": "email_network_list_unqualified"}
		}
		return defaultMailResult(handler, params)
	}
	fake.stale = true
	if _, err := runner.Probe(t.Context(), provider, "probe:stale", 0); err != nil || fake.reloads != 1 || fake.count("probe") != 2 {
		t.Fatalf("stale probe err=%v reloads=%d calls=%d", err, fake.reloads, fake.count("probe"))
	}
	// Within the interval a broken page is not reloaded again.
	fake.stale = true
	if _, err := runner.Probe(t.Context(), provider, "probe:stale2", 0); ErrorCode(err) != app.ToolErrorEmailPageContractChanged || fake.reloads != 1 {
		t.Fatalf("second stale probe err=%v reloads=%d", err, fake.reloads)
	}
	// Login failures are the owner's to fix and never reload the page.
	runner.reloadedAt = map[string]time.Time{}
	fake.handle = func(string, map[string]any, func(int, []byte) pageOriginal) any {
		return map[string]any{"schema_version": 1, "status": "error", "provider": "gmail", "code": "email_login_required"}
	}
	if _, err := runner.Probe(t.Context(), provider, "probe:login", 0); ErrorCode(err) != app.ToolErrorEmailLoginRequired || fake.reloads != 1 {
		t.Fatalf("login probe err=%v reloads=%d", err, fake.reloads)
	}
}

// Compose stages attachments relative to the workspace root, as
// stageAttachments records them; the server must open them there.
func TestAttachmentServerOpensStagedPathsUnderTheWorkspaceRoot(t *testing.T) {
	root := t.TempDir()
	staged := filepath.Join(".sparkclaw-mail-send-"+strings.Repeat("c", 32), "00", "报销材料清单.csv")
	if err := os.MkdirAll(filepath.Join(root, filepath.Dir(staged)), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, staged), []byte("abc"), 0o600); err != nil {
		t.Fatal(err)
	}
	server := NewAttachmentServer()
	t.Cleanup(func() { _ = server.Close() })
	t.Chdir(t.TempDir()) // the process directory is not the workspace root
	refs, revoke, err := server.Grant("email_send_z", root, []app.EmailSendAttachment{{Name: "报销材料清单.csv", SizeBytes: 3, SHA256: "sha256:x", StagedPath: staged}}, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	defer revoke()
	response, err := http.Get(refs[0].URL)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(response.Body)
	response.Body.Close()
	if response.StatusCode != http.StatusOK || string(body) != "abc" {
		t.Fatalf("status=%d body=%q", response.StatusCode, body)
	}
	for _, bad := range []string{filepath.Join(root, staged), "../" + staged} {
		if _, _, err := server.Grant("email_send_w", root, []app.EmailSendAttachment{{Name: "a.txt", SizeBytes: 3, SHA256: "sha256:x", StagedPath: bad}}, time.Minute); err == nil {
			t.Fatalf("grant accepted %q", bad)
		}
	}
	if _, _, err := server.Grant("email_send_v", "", []app.EmailSendAttachment{{Name: "a.txt", SizeBytes: 3, SHA256: "sha256:x", StagedPath: staged}}, time.Minute); err == nil {
		t.Fatal("grant without a root accepted a relative path")
	}
}

// A document whose main thread never yields answers no call at all and keeps
// its renderer on a reload: the second consecutive deadline replaces the tab
// once and retries on the new document.
func TestMCPRunnerReplacesAHungDocumentAfterConsecutiveDeadlines(t *testing.T) {
	fake, runner, _, _ := newTestMCPRunner(t, app.EmailProviderGmail)
	provider, _ := DefaultRegistry().Get(app.EmailProviderGmail)
	provider.Probe.Timeout = 50 * time.Millisecond
	healedAfter := 0
	// handle runs under fake.mu; only a new tab heals the page.
	fake.handle = func(handler string, params map[string]any, _ func(int, []byte) pageOriginal) any {
		if fake.replaces <= healedAfter {
			return nil
		}
		return defaultMailResult(handler, params)
	}
	counts := func() (int, int) { fake.mu.Lock(); defer fake.mu.Unlock(); return fake.replaces, fake.reloads }
	if _, err := runner.Probe(t.Context(), provider, "probe:hung1", 0); ErrorCode(err) != app.ToolErrorEmailScriptTimeout {
		t.Fatalf("first deadline err=%v", err)
	}
	if replaces, reloads := counts(); replaces != 0 || reloads != 0 {
		t.Fatalf("first deadline replaced=%d reloaded=%d", replaces, reloads)
	}
	if _, err := runner.Probe(t.Context(), provider, "probe:hung2", 0); err != nil || fake.count("probe") != 3 {
		t.Fatalf("second deadline err=%v calls=%d", err, fake.count("probe"))
	}
	if replaces, reloads := counts(); replaces != 1 || reloads != 0 {
		t.Fatalf("second deadline replaced=%d reloaded=%d", replaces, reloads)
	}
	// A success resets the streak: one later deadline is ordinary slowness.
	fake.mu.Lock()
	healedAfter = fake.replaces
	fake.mu.Unlock()
	runner.reloadedAt = map[string]time.Time{}
	if _, err := runner.Probe(t.Context(), provider, "probe:hung3", 0); ErrorCode(err) != app.ToolErrorEmailScriptTimeout {
		t.Fatalf("deadline after success err=%v", err)
	}
	// Within the interval a still-hung page is not replaced again.
	runner.reloadedAt = map[string]time.Time{provider.ID: time.Now()}
	if _, err := runner.Probe(t.Context(), provider, "probe:hung4", 0); ErrorCode(err) != app.ToolErrorEmailScriptTimeout {
		t.Fatalf("deadline within the interval err=%v", err)
	}
	if replaces, reloads := counts(); replaces != 1 || reloads != 0 {
		t.Fatalf("later deadlines replaced=%d reloaded=%d", replaces, reloads)
	}
}

// An extension without tab_replace still gets the reload.
func TestMCPRunnerReloadsAHungDocumentWithoutTabReplace(t *testing.T) {
	fake, runner, _, _ := newTestMCPRunner(t, app.EmailProviderGmail)
	provider, _ := DefaultRegistry().Get(app.EmailProviderGmail)
	provider.Probe.Timeout = 50 * time.Millisecond
	fake.refuse["tab_replace"] = true
	fake.handle = func(handler string, params map[string]any, _ func(int, []byte) pageOriginal) any {
		if fake.reloads == 0 {
			return nil
		}
		return defaultMailResult(handler, params)
	}
	_, _ = runner.Probe(t.Context(), provider, "probe:old1", 0)
	if _, err := runner.Probe(t.Context(), provider, "probe:old2", 0); err != nil {
		t.Fatalf("fallback reload err=%v", err)
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if fake.reloads != 1 || fake.replaces != 0 {
		t.Fatalf("fallback reloaded=%d replaced=%d", fake.reloads, fake.replaces)
	}
}

func TestMCPRunnerOpensAProviderPageOnDemandAndReportsItsSignInPage(t *testing.T) {
	fake, runner, _, _ := newTestMCPRunner(t, app.EmailProviderGmail)
	fake.mu.Lock()
	fake.signInPage = true
	fake.mu.Unlock()
	// Outlook has no page: opening its login shows the sign-in page, which is what the owner asked for.
	if err := runner.OpenLogin(t.Context(), Provider{ID: app.EmailProviderOutlook}); err != nil {
		t.Fatalf("OpenLogin on a sign-in page: %v", err)
	}
	// Using it before the owner signed in is a login requirement, not an outage.
	if _, err := runner.host.Resolve(t.Context(), app.EmailProviderOutlook); ErrorCode(mapMCPReadError(err)) != app.ToolErrorEmailLoginRequired {
		t.Fatalf("Resolve on a sign-in page = %v", err)
	}
}
