package emailautomation

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
)

type mailSendContext struct {
	owner          string
	accountAddress string
}

type mailSendKey struct{}

// withMailSend carries the owner and, for a legacy single-recipient send, the
// verified mailbox address to the runner.
func withMailSend(ctx context.Context, owner, accountAddress string) context.Context {
	return context.WithValue(withMailOwner(ctx, owner), mailSendKey{}, mailSendContext{owner: owner, accountAddress: accountAddress})
}

func mailSendAccount(ctx context.Context) string {
	value, _ := ctx.Value(mailSendKey{}).(mailSendContext)
	return value.accountAddress
}

type sendMessageParams struct {
	To          []string        `json:"to"`
	CC          []string        `json:"cc"`
	Subject     string          `json:"subject"`
	Body        sendBodyParams  `json:"body"`
	Attachments []attachmentRef `json:"attachments,omitempty"`
}

type sendBodyParams struct {
	Format  string `json:"format"`
	Content string `json:"content"`
}

type sendParams struct {
	SchemaVersion  int                   `json:"schema_version"`
	Operation      string                `json:"operation"`
	InvocationID   string                `json:"invocation_id"`
	Provider       string                `json:"provider"`
	Account        string                `json:"account"`
	Mode           string                `json:"mode"`
	AccountAddress string                `json:"account_address"`
	ReplyTarget    *app.EmailReplyTarget `json:"reply_target,omitempty"`
	Message        sendMessageParams     `json:"message"`
}

func (p sendParams) asMap() map[string]any {
	raw, _ := json.Marshal(p)
	out := map[string]any{}
	_ = json.Unmarshal(raw, &out)
	return out
}

type pageSendResult struct {
	SchemaVersion     int    `json:"schema_version"`
	Status            string `json:"status"`
	Provider          string `json:"provider"`
	RecipientDigest   string `json:"recipient_digest"`
	ProviderMessageID string `json:"provider_message_id,omitempty"`
	ProviderThreadID  string `json:"provider_thread_id,omitempty"`
	Reason            string `json:"reason,omitempty"`
	Rejection         *struct {
		Reason       string `json:"reason"`
		ProviderCode int    `json:"provider_code"`
	} `json:"rejection,omitempty"`
	PreDispatch *struct {
		Reason string `json:"reason"`
	} `json:"pre_dispatch,omitempty"`
}

// managedRecipientDigest is App-CLI's 'sha256:'+sha256(JSON.stringify({to, cc})).
func managedRecipientDigest(to, cc []string) string {
	if cc == nil {
		cc = []string{}
	}
	raw, _ := captureJSONCompact(struct {
		To []string `json:"to"`
		CC []string `json:"cc"`
	}{to, cc})
	return digestBytes(raw)
}

func sendNotDispatched(reason string) error {
	return mcpError(app.ToolErrorEmailSendNotDispatched, publicScriptErrorMessage(app.ToolErrorEmailSendNotDispatched), reason, "send")
}

func sendUnknown(reason string) error {
	return mcpError(app.ToolErrorEmailSendOutcomeUnknown, publicScriptErrorMessage(app.ToolErrorEmailSendOutcomeUnknown), reason, "send")
}

// buildSendParams converts the request, including the legacy single-recipient
// shape, into the managed handler input.
func buildSendParams(ctx context.Context, provider Provider, request SendRequest) (sendParams, string, error) {
	to, cc, mode, account := request.To, request.CC, request.Mode, request.AccountAddress
	if mode == "" {
		to, cc, mode, account = []string{request.Recipient}, nil, "compose", mailSendAccount(ctx)
	}
	if cc == nil {
		cc = []string{}
	}
	if !captureAccountPattern.MatchString(account) {
		return sendParams{}, "", codedError(app.ToolErrorEmailInvalidInput, "Email send account is not bound")
	}
	params := sendParams{SchemaVersion: 1, Operation: "send", InvocationID: request.InvocationID, Provider: provider.ID, Account: app.EmailAccountDefault,
		Mode: mode, AccountAddress: account, ReplyTarget: request.ReplyTarget,
		Message: sendMessageParams{To: to, CC: cc, Subject: request.Subject, Body: sendBodyParams{Format: "text", Content: request.Body}}}
	return params, managedRecipientDigest(to, cc), nil
}

// sendIntentDigest binds a Gateway-built not_sent proof to the approved
// content; attachment URLs and tokens are excluded.
func sendIntentDigest(params sendParams, attachments []app.EmailSendAttachment) string {
	type attachmentIntent struct {
		Name      string `json:"name"`
		SizeBytes int64  `json:"size_bytes"`
		SHA256    string `json:"sha256"`
	}
	intent := struct {
		Params      sendParams         `json:"params"`
		Attachments []attachmentIntent `json:"attachments"`
	}{Params: params, Attachments: []attachmentIntent{}}
	intent.Params.Message.Attachments = nil
	for _, attachment := range attachments {
		intent.Attachments = append(intent.Attachments, attachmentIntent{attachment.Name, attachment.SizeBytes, attachment.SHA256})
	}
	raw, _ := captureJSONCompact(intent)
	return hashHex(string(raw))
}

func (r *MCPRunner) notSentProof(params sendParams, attachments []app.EmailSendAttachment, kind, reason string, code *int) *app.EmailNotSentProof {
	return &app.EmailNotSentProof{SchemaVersion: 1, Kind: kind, InvocationID: params.InvocationID, TaskID: params.InvocationID,
		IntentDigest: sendIntentDigest(params, attachments), ResourceDigest: hashHex(params.Provider + "\x00" + strings.ToLower(params.AccountAddress)),
		BindingDigest: hashHex(r.host.Contract().Revision), LedgerEpoch: 1, Reason: reason, ProviderCode: code}
}

var preDispatchReasons = map[string]bool{
	"EMAIL_ATTACHMENT_UPLOAD_UNVERIFIED": true, "EMAIL_ATTACHMENT_UPLOAD_FAILED": true, "EMAIL_ATTACHMENT_UNVERIFIED": true,
	"BROWSER_EXTENSION_UNAVAILABLE": true, "EMAIL_ATTACHMENT_CONTROL_UNAVAILABLE": true, "EMAIL_DRAFT_FIELDS_UNVERIFIED": true,
}

func (r *MCPRunner) Send(ctx context.Context, provider Provider, request SendRequest) (SendResult, error) {
	request.Provider = strings.ToLower(strings.TrimSpace(request.Provider))
	request.Account = strings.ToLower(strings.TrimSpace(request.Account))
	request.Recipient = strings.TrimSpace(request.Recipient)
	if request.Provider != provider.ID || request.Account != app.EmailAccountDefault || request.BrowserCredentialGeneration == 0 || request.ProbeRevision != provider.Probe.Revision ||
		request.ScriptRevision != provider.Send.Revision || !invocationIDPattern.MatchString(request.InvocationID) {
		return SendResult{}, codedError(app.ToolErrorEmailInvalidInput, "Email send binding is invalid")
	}
	expectedDigest, err := validateComposeRequest(request)
	if err != nil {
		return SendResult{}, err
	}
	generation, err := r.credentialGeneration(ctx, request.BrowserCredentialGeneration)
	if err != nil {
		return SendResult{}, err
	}
	owner := mailOwner(ctx)
	if owner == "" || r.ledger == nil {
		return SendResult{}, codedError(app.ToolErrorEmailNotConfigured, "Email send ledger is unavailable")
	}
	params, handlerDigest, err := buildSendParams(ctx, provider, request)
	if err != nil {
		return SendResult{}, err
	}
	result := SendResult{Provider: provider.ID, RecipientDigest: expectedDigest, BrowserCredentialGeneration: uint64(generation), ScriptRevision: provider.Send.Revision}
	if request.Mode == "reconcile" {
		return r.reconcileSend(ctx, provider, owner, params, handlerDigest, result)
	}
	current, created, err := r.ledger.Reserve(ctx, owner, store.EmailSendOperation{OperationID: request.InvocationID, Provider: provider.ID,
		RecipientDigest: expectedDigest, ScriptRevision: r.host.Contract().Revision})
	if err != nil {
		return SendResult{}, sendNotDispatched("ledger_reserve_failed")
	}
	if !created {
		// Rule 1: an existing operation is never dispatched again.
		switch current.State {
		case store.EmailSendSent:
			result.Status, result.ProviderMessageID, result.ProviderThreadID = "sent", current.ProviderMessageID, current.ProviderThreadID
			return result, nil
		case store.EmailSendNotSent:
			return SendResult{}, sendNotDispatched("operation_not_sent")
		default:
			return SendResult{}, sendUnknown("operation_already_dispatched")
		}
	}
	finish := func(state, reason string, ids ...string) {
		next := current
		next.State, next.Reason = state, reason
		if len(ids) == 2 {
			next.ProviderMessageID, next.ProviderThreadID = ids[0], ids[1]
		}
		persist, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		_, _, _ = r.ledger.Transition(persist, owner, []string{store.EmailSendReserved, store.EmailSendDispatched}, next)
	}
	ctx, cancel := scriptContext(ctx, provider.Send)
	defer cancel()
	refs, revoke, err := r.attachments.Grant(request.InvocationID, r.workspaceRoot, request.Attachments, provider.Send.Timeout+scriptWaitGrace)
	if err != nil {
		finish(store.EmailSendNotSent, "attachment_endpoint_unavailable")
		return SendResult{}, sendNotDispatched("attachment_endpoint_unavailable")
	}
	defer revoke()
	params.Message.Attachments = refs
	releasePage, err := r.lockPage(ctx, provider.ID)
	if err != nil {
		finish(store.EmailSendNotSent, "page_lock_canceled")
		return SendResult{}, sendNotDispatched("page_lock_canceled")
	}
	defer releasePage()
	target, err := r.host.Resolve(ctx, provider.ID)
	if err != nil {
		finish(store.EmailSendNotSent, "mail_tab_unavailable")
		return SendResult{}, sendNotDispatched("mail_tab_unavailable")
	}
	// Dispatched is durable before script_call, so a crash between acceptance
	// and a later write can never surface as not_sent.
	next := current
	next.State = store.EmailSendDispatched
	if dispatched, applied, err := r.ledger.Transition(ctx, owner, []string{store.EmailSendReserved}, next); err != nil || !applied {
		finish(store.EmailSendNotSent, "ledger_dispatch_failed")
		return SendResult{}, sendNotDispatched("ledger_dispatch_failed")
	} else {
		current = dispatched
	}
	payload := params.asMap()
	payload["operation_id"] = request.InvocationID
	started, err := r.host.Start(ctx, target, "send", request.InvocationID, payload)
	var callErr *mailCallError
	if err != nil {
		if errors.As(err, &callErr) && !callErr.Accepted {
			finish(store.EmailSendNotSent, "call_not_accepted")
			return SendResult{}, sendNotDispatched("call_not_accepted")
		}
		finish(store.EmailSendUnknown, "call_ambiguous")
		return SendResult{}, sendUnknown("call_ambiguous")
	}
	var outcome mailCallOutcome
	if started != nil {
		outcome = *started
	} else if outcome, err = r.host.Wait(ctx, target, request.InvocationID, time.Now().Add(provider.Send.Timeout)); err != nil {
		finish(store.EmailSendUnknown, "result_lost")
		return SendResult{}, sendUnknown("result_lost")
	}
	if outcome.Status != "completed" {
		finish(store.EmailSendUnknown, "handler_"+outcome.Status)
		return SendResult{}, sendUnknown("handler_" + outcome.Status)
	}
	raw, err := r.unwrap(provider, "send", outcome.Value)
	if err != nil {
		finish(store.EmailSendUnknown, "envelope_invalid")
		return SendResult{}, sendUnknown("envelope_invalid")
	}
	if isErrorResult(raw) {
		failure := scriptFailure(provider, raw)
		if code := ErrorCode(failure); code == app.ToolErrorEmailSendOutcomeUnknown || code == app.ToolErrorEmailScriptInvalidOutput || code == app.ToolErrorEmailProviderUnavailable {
			// Only a pre-submission refusal proves not_sent; anything else may
			// have submitted.
			finish(store.EmailSendUnknown, "handler_error")
			return SendResult{}, sendUnknown("handler_error")
		} else {
			finish(store.EmailSendNotSent, string(code))
		}
		return SendResult{}, failure
	}
	var page pageSendResult
	if decodeStrictJSON(raw, &page) != nil || page.SchemaVersion != 1 || page.Provider != provider.ID || page.RecipientDigest != handlerDigest {
		finish(store.EmailSendUnknown, "result_invalid")
		return SendResult{}, sendUnknown("result_invalid")
	}
	switch page.Status {
	case "sent":
		if !validSendProviderID(page.ProviderMessageID, true) || !validSendProviderID(page.ProviderThreadID, true) || page.Rejection != nil || page.PreDispatch != nil {
			finish(store.EmailSendUnknown, "result_invalid")
			return SendResult{}, sendUnknown("result_invalid")
		}
		finish(store.EmailSendSent, "", page.ProviderMessageID, page.ProviderThreadID)
		result.Status, result.ProviderMessageID, result.ProviderThreadID = "sent", page.ProviderMessageID, page.ProviderThreadID
		return result, nil
	case "not_sent":
		if page.Rejection != nil && page.PreDispatch == nil {
			code := page.Rejection.ProviderCode
			proof := r.notSentProof(params, request.Attachments, "provider_rejected", page.Rejection.Reason, &code)
			if _, ok := proof.RejectionCategory(provider.ID); !ok || page.ProviderMessageID != "" || page.ProviderThreadID != "" {
				finish(store.EmailSendUnknown, "rejection_unlisted")
				return SendResult{}, sendUnknown("rejection_unlisted")
			}
			finish(store.EmailSendNotSent, page.Rejection.Reason)
			result.Status, result.NotSent = "not_sent", proof
			return result, nil
		}
		if page.PreDispatch != nil && page.Rejection == nil && preDispatchReasons[page.PreDispatch.Reason] {
			finish(store.EmailSendNotSent, page.PreDispatch.Reason)
			return SendResult{}, sendNotDispatched(strings.ToLower(page.PreDispatch.Reason))
		}
		finish(store.EmailSendUnknown, "result_invalid")
		return SendResult{}, sendUnknown("result_invalid")
	default:
		finish(store.EmailSendUnknown, "handler_unknown")
		return SendResult{}, sendUnknown("handler_unknown")
	}
}

// reconcileSend never dispatches: it reports the ledger's terminal state, or
// asks the read-only reconcile handler to find the message in Sent.
func (r *MCPRunner) reconcileSend(ctx context.Context, provider Provider, owner string, params sendParams, handlerDigest string, result SendResult) (SendResult, error) {
	current, found, err := r.ledger.Get(ctx, owner, params.InvocationID)
	if err != nil {
		return SendResult{}, err
	}
	if found {
		switch current.State {
		case store.EmailSendSent:
			result.Status, result.ProviderMessageID, result.ProviderThreadID = "sent", current.ProviderMessageID, current.ProviderThreadID
			return result, nil
		case store.EmailSendNotSent:
			return SendResult{}, sendNotDispatched("operation_not_sent")
		case store.EmailSendReserved:
			// Dispatch is recorded before any call, so reserved never reached a page.
			next := current
			next.State, next.Reason = store.EmailSendNotSent, "reconciled_before_dispatch"
			if _, _, err := r.ledger.Transition(ctx, owner, []string{store.EmailSendReserved}, next); err != nil {
				return SendResult{}, err
			}
			return SendResult{}, sendNotDispatched("operation_not_sent")
		}
	}
	params.Mode = "reconcile"
	raw, _, err := r.read(ctx, provider, provider.Send, "send", randomCallID("reconcile"), params.asMap())
	if err != nil {
		return SendResult{}, err
	}
	var page pageSendResult
	if decodeStrictJSON(raw, &page) != nil || page.SchemaVersion != 1 || page.Provider != provider.ID || page.RecipientDigest != handlerDigest || page.Rejection != nil || page.PreDispatch != nil {
		return SendResult{}, codedError(app.ToolErrorEmailScriptInvalidOutput, "Email send script returned an invalid result")
	}
	switch page.Status {
	case "sent":
		if !validSendProviderID(page.ProviderMessageID, true) || !validSendProviderID(page.ProviderThreadID, true) {
			return SendResult{}, codedError(app.ToolErrorEmailScriptInvalidOutput, "Email send script returned an invalid result")
		}
		if found {
			next := current
			next.State, next.Reason, next.ProviderMessageID, next.ProviderThreadID = store.EmailSendSent, "reconciled", page.ProviderMessageID, page.ProviderThreadID
			if _, _, err := r.ledger.Transition(ctx, owner, []string{store.EmailSendDispatched, store.EmailSendUnknown}, next); err != nil {
				return SendResult{}, err
			}
		}
		result.Status, result.ProviderMessageID, result.ProviderThreadID = "sent", page.ProviderMessageID, page.ProviderThreadID
		return result, nil
	case "unknown":
		result.Status = "unknown"
		return result, nil
	default:
		return SendResult{}, codedError(app.ToolErrorEmailScriptInvalidOutput, "Email send script returned an invalid result")
	}
}
