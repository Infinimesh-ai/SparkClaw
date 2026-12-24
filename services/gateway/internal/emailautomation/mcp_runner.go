package emailautomation

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/browsercontrol"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
)

// MCPRunner runs the provider operations as Automation Script userscript
// handlers (docs/mail-userscripts-contract.md). It implements ScriptRunner
// with the results the existing decoders validate; captures are written by the
// Gateway capture store and sends are recorded in the Gateway send ledger.
type MCPRunner struct {
	host          *MailScriptHost
	browser       mailBrowser
	workspaceRoot string
	ledger        *SendLedger
	attachments   *AttachmentServer
	now           func() time.Time

	// pageLocks serialize handler calls per provider tab: the Reader keeps
	// one round state per document, which a concurrent reset would clear.
	pageLocksMu sync.Mutex
	pageLocks   map[string]chan struct{}

	reloadMu   sync.Mutex
	reloadedAt map[string]time.Time
	// deadlineStreak counts each provider's consecutive read calls that ran
	// past their deadline without any result.
	deadlineStreak map[string]int
}

// mailBrowser supplies the browser credential generation that login
// admission binds to, and generic tab control for opening login pages.
type mailBrowser interface {
	Status(context.Context) browsercontrol.Status
	AcquireSession(context.Context, string, time.Duration, time.Duration) (browsercontrol.Session, error)
}

type MCPRunnerOptions struct {
	Host          *MailScriptHost
	Browser       mailBrowser
	WorkspaceRoot string
	Ledger        store.EmailSendLedgerRepository
	// Attachments overrides the default loopback TCP attachment endpoint.
	Attachments *AttachmentServer
}

func NewMCPRunner(options MCPRunnerOptions) *MCPRunner {
	attachments := options.Attachments
	if attachments == nil {
		attachments = NewAttachmentServer()
	}
	return &MCPRunner{host: options.Host, browser: options.Browser, workspaceRoot: strings.TrimSpace(options.WorkspaceRoot),
		ledger: NewSendLedger(options.Ledger), attachments: attachments, now: func() time.Time { return time.Now().UTC() },
		pageLocks: map[string]chan struct{}{}, reloadedAt: map[string]time.Time{}, deadlineStreak: map[string]int{}}
}

// Close releases the attachment listener.
func (r *MCPRunner) Close() error {
	if r == nil || r.attachments == nil {
		return nil
	}
	return r.attachments.Close()
}

func (r *MCPRunner) Ledger() *SendLedger { return r.ledger }

func (r *MCPRunner) lockPage(ctx context.Context, provider string) (func(), error) {
	r.pageLocksMu.Lock()
	lock := r.pageLocks[provider]
	if lock == nil {
		lock = make(chan struct{}, 1)
		r.pageLocks[provider] = lock
	}
	r.pageLocksMu.Unlock()
	select {
	case lock <- struct{}{}:
		return func() { <-lock }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

type mailEnvelope struct {
	Envelope       int             `json:"envelope"`
	ScriptRevision string          `json:"script_revision"`
	Provider       string          `json:"provider"`
	Operation      string          `json:"operation"`
	Result         json.RawMessage `json:"result"`
}

func mcpDiagnostic(code, stage string) FailureDiagnostic {
	return FailureDiagnostic{Code: code, Stage: stage, Source: "automation_script"}
}

func mcpError(code app.ToolErrorCode, message, diagnostic, stage string) error {
	return &Error{Code: code, Message: message, diagnostic: mcpDiagnostic(diagnostic, stage), localOperational: code == app.ToolErrorEmailBrowserBusy}
}

// mapMCPReadError classifies a transport failure of a read-side call. A read
// is never treated as having an external effect, so every case is retryable
// by its caller.
func mapMCPReadError(err error) error {
	var callErr *mailCallError
	switch {
	case errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) && !errors.As(err, &callErr):
		return err
	case errors.Is(err, errMailSignInPage):
		return mcpError(app.ToolErrorEmailLoginRequired, "Sign in to the email provider in the backend browser", "mail_sign_in_page", "resolve")
	case errors.Is(err, errMailTabUnavailable):
		return mcpError(app.ToolErrorEmailProviderUnavailable, "Email provider tab is not available", "mail_tab_unavailable", "resolve")
	case errors.Is(err, errMailStorageMismatch):
		return mcpError(app.ToolErrorEmailNotConfigured, "Browser download location differs from the configured one", "download_root_mismatch", "file_storage")
	case errors.Is(err, errMailStorageUnresolved):
		return mcpError(app.ToolErrorEmailNotConfigured, "Browser download location is not confirmed", "download_root_unconfirmed", "file_storage")
	case errors.Is(err, errMailCallDeadline):
		return mcpError(app.ToolErrorEmailScriptTimeout, "Email provider script timed out", "call_deadline", "script_results")
	case errors.Is(err, errMailCallLost):
		return mcpError(app.ToolErrorEmailProviderUnavailable, "Email provider result was lost", "call_result_lost", "script_results")
	case errors.As(err, &callErr) && !callErr.Accepted:
		return mcpError(app.ToolErrorEmailProviderUnavailable, "Email provider is unavailable", "call_not_accepted", "script_call")
	default:
		return mcpError(app.ToolErrorEmailProviderUnavailable, "Email provider is unavailable", "transport", "mcp")
	}
}

// invoke calls one handler and returns the operation result inside the
// envelope. Error results become script failures, as App-CLI failures did.
func (r *MCPRunner) invoke(ctx context.Context, provider Provider, script Script, operation, callID string, params map[string]any) (json.RawMessage, *mailScriptTarget, error) {
	if r == nil || r.host == nil {
		return nil, nil, codedError(app.ToolErrorEmailProviderUnavailable, "Email browser automation is unavailable")
	}
	release, err := r.lockPage(ctx, provider.ID)
	if err != nil {
		return nil, nil, err
	}
	defer release()
	target, err := r.host.Resolve(ctx, provider.ID)
	if err != nil {
		return nil, nil, err
	}
	params["operation_id"] = callID
	if operation == "send" && params["mode"] == "reconcile" {
		// A fresh read call must look up the original send's durable marker.
		// Its transport call ID identifies this lookup, not another send.
		params["operation_id"] = params["invocation_id"]
	}
	outcome, err := r.host.Call(ctx, target, operation, callID, params, time.Now().Add(script.Timeout))
	if err != nil {
		return nil, &target, err
	}
	if outcome.Status != "completed" {
		return nil, &target, &mailCallError{Accepted: true, Err: errors.New("mail handler " + outcome.Status)}
	}
	result, err := r.unwrap(provider, operation, outcome.Value)
	return result, &target, err
}

var errEnvelopeInvalid = errors.New("mail handler envelope is invalid")

func (r *MCPRunner) unwrap(provider Provider, operation string, raw json.RawMessage) (json.RawMessage, error) {
	var envelope mailEnvelope
	if decodeStrictJSONLimit(raw, &envelope, maxPageOutputBytes) != nil || envelope.Envelope != 1 || envelope.Provider != provider.ID ||
		envelope.Operation != operation || len(envelope.Result) == 0 || !utf8.Valid(envelope.Result) {
		return nil, errEnvelopeInvalid
	}
	if envelope.ScriptRevision != r.host.Contract().Revision {
		return nil, errScriptRevision
	}
	return envelope.Result, nil
}

var errScriptRevision = errors.New("installed mail userscript revision differs from the Gateway contract")

func isErrorResult(raw json.RawMessage) bool {
	var probe struct {
		Status string `json:"status"`
	}
	return json.Unmarshal(raw, &probe) == nil && probe.Status == "error"
}

// staleDocumentCodes are the page failures a long-lived provider document
// produces once its first-party session or learned request state went stale
// (seen on a QQ Mail tab after two days: every list failed until a reload).
// App-CLI used a new page per round; here the tab is reloaded instead.
var staleDocumentCodes = map[string]bool{
	"email_network_list_unqualified": true, "email_network_capability_unavailable": true,
	"email_network_template_unlearned": true, "email_network_template_stale": true,
	"email_incremental_unqualified": true, "email_account_identity_unavailable": true,
}

// reloadableOperations have no remote effect, so a failed call can run again
// on a new document.
var reloadableOperations = map[string]bool{"probe": true, "discover": true, "collect_page": true, "capture": true,
	"read": true, "enumerate_thread": true, "observe": true}

// staleReloadInterval bounds document reloads per provider, so a page that is
// broken for another reason is not reloaded on every round.
var staleReloadInterval = 10 * time.Minute

func scriptErrorCode(raw json.RawMessage) string {
	var output struct {
		Code string `json:"code"`
	}
	_ = json.Unmarshal(raw, &output)
	return output.Code
}

// reloadStaleDocument reloads the provider tab of target under its page lock
// when the provider's last such reload is older than staleReloadInterval.
func (r *MCPRunner) reloadStaleDocument(ctx context.Context, provider string, target mailScriptTarget) bool {
	r.reloadMu.Lock()
	if last, ok := r.reloadedAt[provider]; ok && time.Since(last) < staleReloadInterval {
		r.reloadMu.Unlock()
		return false
	}
	r.reloadedAt[provider] = time.Now()
	r.reloadMu.Unlock()
	release, err := r.lockPage(ctx, provider)
	if err != nil {
		return false
	}
	defer release()
	_, err = r.host.ReloadTarget(ctx, target)
	return err == nil
}

// hungDocumentStreak is how many consecutive read calls of one provider must
// run past their deadline before its document counts as hung. A page whose
// main thread never yields (seen on a QQ Mail tab: one renderer at 100 % CPU
// for a day) answers no call at all, so no stale code ever reaches the
// reload above, and a reload keeps its renderer: the tab is replaced. A single
// late call alone is still ordinary slowness.
const hungDocumentStreak = 2

// noteDeadline records whether a provider's read call ran past its deadline
// and reports whether the provider's document now counts as hung.
func (r *MCPRunner) noteDeadline(provider string, missed bool) bool {
	r.reloadMu.Lock()
	defer r.reloadMu.Unlock()
	if !missed {
		delete(r.deadlineStreak, provider)
		return false
	}
	r.deadlineStreak[provider]++
	return r.deadlineStreak[provider] >= hungDocumentStreak
}

// replaceHungDocument replaces the provider tab of target under its page lock,
// within the same per-provider bound as reloadStaleDocument.
func (r *MCPRunner) replaceHungDocument(ctx context.Context, provider string, target mailScriptTarget) bool {
	r.reloadMu.Lock()
	if last, ok := r.reloadedAt[provider]; ok && time.Since(last) < staleReloadInterval {
		r.reloadMu.Unlock()
		return false
	}
	r.reloadedAt[provider] = time.Now()
	r.reloadMu.Unlock()
	release, err := r.lockPage(ctx, provider)
	if err != nil {
		return false
	}
	defer release()
	_, err = r.host.ReplaceTarget(ctx, target)
	return err == nil
}

// read runs a read-side handler and maps every failure.
func (r *MCPRunner) read(parent context.Context, provider Provider, script Script, operation, callID string, params map[string]any) (json.RawMessage, *mailScriptTarget, error) {
	ctx, cancel := scriptContext(parent, script)
	defer cancel()
	result, target, err := r.invoke(ctx, provider, script, operation, callID, params)
	if err == nil && target != nil && reloadableOperations[operation] && isErrorResult(result) && staleDocumentCodes[scriptErrorCode(result)] &&
		r.reloadStaleDocument(ctx, provider.ID, *target) {
		result, target, err = r.invoke(ctx, provider, script, operation, callID+"_r", params)
	}
	// The deadline used up this call's budget: the reload and the retry get
	// a budget of their own.
	if missed := errors.Is(err, errMailCallDeadline); r.noteDeadline(provider.ID, missed) && target != nil && reloadableOperations[operation] {
		retryCtx, retryCancel := scriptContext(parent, script)
		defer retryCancel()
		if r.replaceHungDocument(retryCtx, provider.ID, *target) {
			slog.Warn("email provider tab replaced after consecutive call deadlines", "provider", provider.ID, "operation", operation, "streak", hungDocumentStreak)
			result, target, err = r.invoke(retryCtx, provider, script, operation, callID+"_h", params)
			r.noteDeadline(provider.ID, errors.Is(err, errMailCallDeadline))
		}
	}
	switch {
	case errors.Is(err, errScriptRevision):
		return nil, target, mcpError(app.ToolErrorEmailScriptInvalidOutput, "Installed email script revision differs", "script_revision_mismatch", "envelope")
	case errors.Is(err, errEnvelopeInvalid):
		return nil, target, mcpError(app.ToolErrorEmailScriptInvalidOutput, "Email provider script returned invalid output", "envelope_invalid", "envelope")
	case err != nil:
		return nil, target, mapMCPReadError(err)
	case isErrorResult(result):
		return nil, target, scriptFailure(provider, result)
	}
	return result, target, nil
}

func (r *MCPRunner) credentialGeneration(ctx context.Context, expected uint64) (int64, error) {
	if r == nil || r.browser == nil {
		return 0, codedError(app.ToolErrorEmailProviderUnavailable, "Email browser automation is unavailable")
	}
	status := r.browser.Status(ctx)
	if !status.Configured || status.CredentialGeneration <= 0 {
		return 0, codedError(app.ToolErrorEmailNotConfigured, "Browser control is not configured")
	}
	if expected != 0 && uint64(status.CredentialGeneration) != expected {
		return 0, codedError(app.ToolErrorEmailAdmissionStale, "Email login admission is stale; check login status again")
	}
	return status.CredentialGeneration, nil
}

func randomCallID(prefix string) string { return prefix + "_" + randomHex(16) }

// OpenLogin makes sure the provider page the owner logs in on is open. The
// extension opens it when asked here, not with the browser, so only a
// provider the owner chose to sign in to shows a page.
func (r *MCPRunner) OpenLogin(ctx context.Context, provider Provider) error {
	if r == nil || r.host == nil {
		return codedError(app.ToolErrorEmailProviderUnavailable, "Email browser automation is unavailable")
	}
	if _, ok := r.host.Contract().Providers[provider.ID]; !ok {
		return codedError(app.ToolErrorEmailProviderUnavailable, "Email browser automation is unavailable")
	}
	if err := r.host.WaitProviderTab(ctx, provider.ID); err != nil {
		return mapMCPReadError(err)
	}
	return nil
}

func (r *MCPRunner) Probe(ctx context.Context, provider Provider, invocationID string, expectedGeneration uint64) (ProbeResult, error) {
	if !invocationIDPattern.MatchString(invocationID) {
		return ProbeResult{}, codedError(app.ToolErrorEmailInvalidInput, "Email probe invocation is invalid")
	}
	generation, err := r.credentialGeneration(ctx, expectedGeneration)
	if err != nil {
		return ProbeResult{}, err
	}
	params := map[string]any{"schema_version": 1, "operation": "probe", "invocation_id": invocationID, "provider": provider.ID, "account": app.EmailAccountDefault}
	raw, _, err := r.read(ctx, provider, provider.Probe, "probe", randomCallID("probe"), params)
	if err != nil {
		return ProbeResult{}, err
	}
	var output struct {
		SchemaVersion int    `json:"schema_version"`
		Status        string `json:"status"`
		Provider      string `json:"provider"`
		AccountHint   string `json:"account_hint,omitempty"`
	}
	if err := decodeStrictJSON(raw, &output); err != nil || output.SchemaVersion != 1 || output.Status != "ready" || output.Provider != provider.ID || !validAccountHint(output.AccountHint) {
		return ProbeResult{}, codedError(app.ToolErrorEmailScriptInvalidOutput, "Email login probe returned an invalid result")
	}
	if _, err := r.credentialGeneration(ctx, uint64(generation)); err != nil {
		return ProbeResult{}, err
	}
	return ProbeResult{Provider: provider.ID, AccountHint: output.AccountHint, Generation: uint64(generation), Revision: provider.Probe.Revision, CheckedAt: r.now()}, nil
}

func validIntakeBinding(provider Provider, binding ReadRequest, script Script) bool {
	return binding.Provider == provider.ID && binding.Account == app.EmailAccountDefault && binding.BrowserCredentialGeneration != 0 && binding.ProbeRevision == provider.Probe.Revision &&
		binding.ScriptRevision == script.Revision && scopeDigestPattern.MatchString(binding.OwnerScope) && invocationIDPattern.MatchString(binding.InvocationID)
}

func intakeParams(binding ReadRequest, operation string) map[string]any {
	return map[string]any{"schema_version": 1, "operation": operation, "invocation_id": binding.InvocationID, "provider": binding.Provider, "account": binding.Account, "owner_scope": binding.OwnerScope}
}

func (r *MCPRunner) Discover(ctx context.Context, provider Provider, request ReadRequest) (app.EmailDiscoveryResult, error) {
	if !validIntakeBinding(provider, request, provider.Discover) || request.Target != nil || request.SentMatch != nil {
		return app.EmailDiscoveryResult{}, codedError(app.ToolErrorEmailInvalidInput, "Invalid discovery binding")
	}
	if d := request.Discovery; d != nil {
		if d.Lane != "recent_inbound" || !validMailTarget(app.EmailCaptureTarget{AccountAddress: d.AccountAddress, ProviderMessageID: "check", ProviderSelectionID: "check"}) ||
			d.IntervalStart.IsZero() || !d.IntervalStart.Before(d.IntervalEnd) || !validIntakeLimit(d.Limit) || !validContinuation(d.Continuation) {
			return app.EmailDiscoveryResult{}, codedError(app.ToolErrorEmailInvalidInput, "Invalid email discovery interval")
		}
	}
	if _, err := r.credentialGeneration(ctx, request.BrowserCredentialGeneration); err != nil {
		return app.EmailDiscoveryResult{}, err
	}
	params := intakeParams(request, "discover")
	if request.Discovery != nil {
		params["discovery"] = request.Discovery
	}
	raw, _, err := r.read(ctx, provider, provider.Discover, "discover", randomCallID("discover"), params)
	if err != nil {
		return app.EmailDiscoveryResult{}, err
	}
	return decodeDiscoveryResult(raw, provider, request, maxScriptOutputBytes)
}

// readStateFile is App-CLI's read-state.json beside a committed capture: it
// records whether a remote mark may already have been issued.
type readStateFile struct {
	SchemaVersion int    `json:"schema_version"`
	State         string `json:"state"`
	Observed      string `json:"observed,omitempty"`
	At            string `json:"at"`
}

// MarkRead owns read-state.json so a crash after the remote write is never
// followed by a second write: a pending or unknown state only confirms.
func (r *MCPRunner) MarkRead(ctx context.Context, provider Provider, request app.EmailMarkReadRequest) (app.EmailMarkReadResult, error) {
	if request.Binding.Target == nil || !validMailTarget(*request.Binding.Target) || request.Binding.Discovery != nil || !validIntakeBinding(provider, request.Binding, provider.MarkRead) {
		return app.EmailMarkReadResult{}, codedError(app.ToolErrorEmailInvalidInput, "Invalid email read target")
	}
	if _, err := r.credentialGeneration(ctx, request.Binding.BrowserCredentialGeneration); err != nil {
		return app.EmailMarkReadResult{}, err
	}
	files, err := openCaptureFS(r.workspaceRoot)
	if err != nil {
		return app.EmailMarkReadResult{}, codedError(app.ToolErrorEmailScriptInvalidOutput, "Published email capture cannot be verified")
	}
	manifestPath, err := files.abs(request.CommittedCapture.ManifestPath)
	if err != nil {
		return app.EmailMarkReadResult{}, codedError(app.ToolErrorEmailInvalidInput, "Invalid email read target")
	}
	statePath := filepath.Join(filepath.Dir(manifestPath), "read-state.json")
	var prior readStateFile
	if _, _, err := readJSONFile(statePath, &prior); err != nil {
		return app.EmailMarkReadResult{}, mcpError(app.ToolErrorEmailScriptInvalidOutput, "Email read state is unreadable", "read_state_invalid", "mark_read")
	}
	target := *request.Binding.Target
	identity, err := accountIdentity(provider.ID, target.AccountAddress, target.ProviderMessageID)
	if err != nil || identity.MailID != request.CommittedCapture.MailID || identity.MailboxID != request.CommittedCapture.MailboxID {
		return app.EmailMarkReadResult{}, codedError(app.ToolErrorEmailInvalidInput, "Invalid email read target")
	}
	if prior.SchemaVersion == 1 && prior.State == "confirmed" && prior.Observed == "read" {
		return app.EmailMarkReadResult{SchemaVersion: 1, Provider: provider.ID, Target: target, ReadState: "read", ObservedAt: r.now()}, nil
	}
	confirmOnly := prior.SchemaVersion == 1 && (prior.State == "pending" || prior.State == "unknown")
	stamp := func(state, observed string) error {
		return replaceJSONFile(statePath, readStateFile{SchemaVersion: 1, State: state, Observed: observed, At: jsISOString(r.now())}, true)
	}
	if !confirmOnly {
		if err := stamp("pending", ""); err != nil {
			return app.EmailMarkReadResult{}, mcpError(app.ToolErrorEmailScriptInvalidOutput, "Email read state cannot be recorded", "read_state_write", "mark_read")
		}
	}
	params := intakeParams(request.Binding, "mark_read")
	params["target"], params["committed_capture"], params["confirm_only"] = request.Binding.Target, request.CommittedCapture, confirmOnly
	raw, _, err := r.read(ctx, provider, provider.MarkRead, "mark_read", randomCallID("mark_read"), params)
	if err != nil {
		_ = stamp("unknown", "unknown")
		return app.EmailMarkReadResult{}, err
	}
	output, err := decodeMarkReadResult(raw, provider, request)
	if err != nil {
		_ = stamp("unknown", "unknown")
		return app.EmailMarkReadResult{}, err
	}
	state := "unknown"
	if output.ReadState == "read" {
		state = "confirmed"
	}
	if err := stamp(state, output.ReadState); err != nil {
		return app.EmailMarkReadResult{}, mcpError(app.ToolErrorEmailScriptInvalidOutput, "Email read state cannot be recorded", "read_state_write", "mark_read")
	}
	return output, nil
}

var saveDirectoryPattern = regexp.MustCompile(`^mail/[a-f0-9]{40}$`)

// saveDirectory derives the per-call extension save directory. A retry of
// the same call reuses it, so a retained result still names its files.
func saveDirectory(callID string) string { return "mail/" + hashHex("save\x00" + callID)[:40] }

// removeSaveDirectory deletes one call's leftover save directory.
func removeSaveDirectory(saveRoot, directory string) {
	if saveRoot == "" || !saveDirectoryPattern.MatchString(directory) {
		return
	}
	_ = os.RemoveAll(filepath.Join(filepath.Dir(saveRoot), filepath.FromSlash(directory)))
}

// SweepSaveRoot removes save directories older than maxAge, left behind by
// interrupted operations.
func (r *MCPRunner) SweepSaveRoot(ctx context.Context, maxAge time.Duration) error {
	root, err := r.host.SaveRoot(ctx)
	if err != nil {
		return err
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil || !entry.IsDir() || !saveDirectoryPattern.MatchString("mail/"+entry.Name()) || time.Since(info.ModTime()) < maxAge {
			continue
		}
		_ = os.RemoveAll(filepath.Join(root, entry.Name()))
	}
	return nil
}
