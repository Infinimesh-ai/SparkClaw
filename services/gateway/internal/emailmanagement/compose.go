package emailmanagement

import (
	"context"
	"errors"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/browsercontrol"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/emailautomation"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
	"net/mail"
	"strings"
	"time"
	"unicode/utf8"
)

var ErrComposeUnavailable = errors.New("email_compose_unavailable")
var ErrSendAdmissionNotStarted = errors.New("mailbox check stopped send before dispatch")
var ErrNativeReplyUnavailable = errors.New("email_native_reply_unavailable")
var ErrMultipleRecipientsUnavailable = errors.New("email_multiple_recipients_unavailable")

type ComposeBrowser interface {
	Admit(context.Context, string, string) (emailautomation.AdmissionResult, error)
	SendForOwner(context.Context, string, app.EmailSendRequest) (app.EmailSendResult, error)
	ReconcileSendForOwner(context.Context, string, app.EmailSendRequest) (app.EmailSendResult, error)
}

// LifecycleBrowser is the optional App-CLI lifecycle 3.0 product control.
// Without it, sends keep their legacy identifiers and no ACK is recorded.
type LifecycleBrowser interface {
	OperationEpoch(context.Context, string) (browsercontrol.EpochState, error)
	SealOperationEpoch(context.Context, string, int64, string) (browsercontrol.EpochState, error)
	LookupSend(context.Context, string, string) (string, string, error)
	AcknowledgeSend(context.Context, string, app.EmailRuntimeLifecycle, string) error
	ResolveSend(context.Context, string, string, string) (string, error)
}

// OwnerSendResolver resolves an unknown send for its owner, in the Gateway
// send ledger or, for an App-CLI identity, through the App-CLI lifecycle.
type OwnerSendResolver interface {
	ResolveSendForOwner(context.Context, string, string, string, string) (string, error)
}

type ComposeCapabilities struct {
	Compose              bool   `json:"compose"`
	Reply                bool   `json:"reply"`
	ReplyAll             bool   `json:"reply_all"`
	CC                   bool   `json:"cc"`
	MaxTo                int    `json:"max_to"`
	WorkspaceAttachments bool   `json:"workspace_attachments"`
	MaxAttachments       int    `json:"max_attachments"`
	MaxAttachmentBytes   int64  `json:"max_attachment_bytes"`
	ReplyReason          string `json:"reply_reason"`
}

func (s *Service) ComposeCapabilities() ComposeCapabilities {
	_, browser := s.browser.(ComposeBrowser)
	return ComposeCapabilities{Compose: browser, Reply: browser, ReplyAll: browser, CC: browser, MaxTo: 100, WorkspaceAttachments: browser && s.opts.WorkspaceRoot != "", MaxAttachments: app.EmailSendMaxAttachments, MaxAttachmentBytes: app.EmailSendMaxAttachmentBytes}
}
func (s *Service) Drafts(ctx context.Context, owner, id string) ([]store.EmailDraft, error) {
	r := s.repository
	return r.ListEmailDrafts(ctx, owner, id)
}
func composeAddress(value string) (string, error) {
	a, err := mail.ParseAddress(value)
	if err != nil {
		return "", ErrInvalidInput
	}
	p := strings.LastIndex(a.Address, "@")
	if p <= 0 {
		return "", ErrInvalidInput
	}
	return a.Address[:p+1] + strings.ToLower(a.Address[p+1:]), nil
}
func (s *Service) SaveDraft(ctx context.Context, owner string, d store.EmailDraft, expected int64) (store.EmailDraft, error) {
	r := s.repository
	if d.ID == "" {
		d.ID = app.NewID("email_draft")
	}
	if d.Mode == "" {
		d.Mode = "compose"
	}
	if d.Mode != "compose" && d.Mode != "reply" && d.Mode != "reply_all" || utf8.RuneCountInString(d.Subject) > 998 || len(d.Body) > 200<<10 || strings.ContainsAny(d.Subject, "\r\n\x00") || strings.ContainsRune(d.Body, 0) || len(d.To) > 100 || len(d.CC) > 100 {
		return d, ErrInvalidInput
	}
	if d.Mode != "compose" {
		original, exists, err := s.repository.GetEmailMail(ctx, owner, d.ReplyMailID)
		if err != nil {
			return d, err
		}
		if !exists {
			return d, ErrNotFound
		}
		d.ConversationID = original.ConversationID
		d.ReplyInputVersion = original.InputVersion
		originalBox, exists, err := s.repository.GetEmailMailbox(ctx, owner, original.MailboxID)
		if err != nil {
			return d, err
		}
		if !exists {
			return d, ErrNotFound
		}
		d.ReplyTarget = &app.EmailReplyTarget{EmailCaptureTarget: app.EmailCaptureTarget{AccountAddress: originalBox.Address, ProviderMessageID: original.ProviderMessageID, ProviderSelectionID: original.ProviderSelectionID, ProviderThreadID: original.ProviderThreadID, Folder: original.Folder}, Subject: original.Subject}
		if d.MailboxID == "" {
			d.MailboxID = original.MailboxID
		}
		if expected == 0 && len(d.To) == 0 {
			rep, exists, err := s.repository.GetEmailRepresentation(ctx, owner, original.RepresentationID)
			if err != nil {
				return d, err
			}
			if !exists {
				return d, ErrNotFound
			}
			recipients := rep.ReplyTo
			validReplyTo := len(recipients) > 0
			for _, value := range recipients {
				if _, err := composeAddress(value); err != nil {
					validReplyTo = false
					break
				}
			}
			if !validReplyTo {
				recipients = rep.From
			}
			d.To = append([]string{}, recipients...)
			if d.Mode == "reply_all" {
				d.To = append(d.To, rep.To...)
				d.CC = append([]string{}, rep.CC...)
			}
			if d.Subject == "" {
				d.Subject = rep.Subject
				if !strings.HasPrefix(strings.ToLower(d.Subject), "re:") {
					d.Subject = "Re: " + d.Subject
				}
			}
		}
	} else if d.ReplyMailID != "" || d.ConversationID != "" {
		return d, ErrInvalidInput
	}
	mailbox, exists, err := s.repository.GetEmailMailbox(ctx, owner, d.MailboxID)
	if err != nil {
		return d, err
	}
	if !exists || !mailbox.Active {
		return d, ErrNotFound
	}
	d.MailboxGeneration = mailbox.BindingGeneration
	// Preserve legacy mailbox local-part matching; native verified aliases use
	// the provider metadata contract's case-insensitive address identity.
	excluded := map[string]bool{}
	verifiedAliases := map[string]bool{}
	if d.Mode == "reply_all" {
		mailboxes, err := s.repository.ListEmailMailboxes(ctx, owner)
		if err != nil {
			return d, err
		}
		for _, m := range mailboxes {
			if a, e := composeAddress(m.Address); e == nil {
				excluded[a] = true
			}
			addresses := append([]string{m.DeliveryAddress}, m.AccountAliases...)
			for _, address := range addresses {
				if a, e := composeAddress(address); e == nil {
					verifiedAliases[strings.ToLower(a)] = true
				}
			}
		}
	}
	seen := map[string]bool{}
	clean := func(values []string) ([]string, error) {
		out := []string{}
		for _, value := range values {
			a, e := composeAddress(value)
			if e != nil {
				return nil, e
			}
			if !seen[a] && !excluded[a] && !verifiedAliases[strings.ToLower(a)] {
				out = append(out, a)
				seen[a] = true
			}
		}
		return out, nil
	}
	d.To, err = clean(d.To)
	if err != nil {
		return d, err
	}
	d.CC, err = clean(d.CC)
	if err != nil {
		return d, err
	}
	d.Attachments, _, err = s.readDraftAttachments(ctx, owner, d.Attachments, false)
	if err != nil {
		return d, err
	}
	out, err := r.ChangeEmailDraft(ctx, store.EmailDraftCommand{OwnerID: owner, Action: "save", Draft: d, ExpectedVersion: expected})
	return out.Draft, err
}
func (s *Service) SendDraft(ctx context.Context, owner, id string, expected int64, key string) (store.EmailDraft, error) {
	r := s.repository
	browser, ok := s.browser.(ComposeBrowser)
	if !ok {
		return store.EmailDraft{}, ErrComposeUnavailable
	}
	rows, err := r.ListEmailDrafts(ctx, owner, id)
	if err != nil {
		return store.EmailDraft{}, err
	}
	if len(rows) != 1 {
		return store.EmailDraft{}, ErrNotFound
	}
	d := rows[0]
	// Replays observe durable state without another probe or browser side effect.
	if d.SendKey == key && key != "" {
		return d, nil
	}
	if d.Version != expected || (d.State != "draft" && d.State != "failed") {
		return d, ErrConflict
	}
	if err := checkAttachmentPermission(ctx, d.Attachments); err != nil {
		return d, err
	}
	if len(d.To) == 0 || len(d.To)+len(d.CC) > 100 {
		return d, ErrInvalidInput
	}
	if d.Mode != "compose" {
		original, exists, err := s.repository.GetEmailMail(ctx, owner, d.ReplyMailID)
		if err != nil {
			return d, err
		}
		if !exists || original.MailboxID != d.MailboxID || original.InputVersion != d.ReplyInputVersion || d.ReplyTarget == nil || d.ReplyTarget.ProviderMessageID == "" || d.ReplyTarget.ProviderSelectionID == "" || original.CaptureID == "" {
			return d, ErrConflict
		}
	}
	if strings.TrimSpace(d.Subject) == "" || strings.TrimSpace(d.Body) == "" {
		return d, ErrInvalidInput
	}
	mailbox, exists, err := s.repository.GetEmailMailbox(ctx, owner, d.MailboxID)
	if err != nil {
		return d, err
	}
	if !exists || !mailbox.Active || mailbox.BindingGeneration != d.MailboxGeneration {
		return d, ErrConflict
	}
	attachments, contents, err := s.readDraftAttachments(ctx, owner, d.Attachments, true)
	if err != nil {
		return d, err
	}
	binding, err := browser.Admit(ctx, owner, mailbox.Provider)
	if err != nil {
		switch emailautomation.ErrorCode(err) {
		case app.ToolErrorEmailLoginRequired, app.ToolErrorEmailPageContractChanged:
			// This attempt has neither claimed a send snapshot nor called the provider.
			return d, errors.Join(ErrSendAdmissionNotStarted, err)
		}
		return d, err
	}
	// Probe hints are masked; the send script proves this exact account address before effects.
	if binding.Provider != mailbox.Provider {
		return d, ErrConflict
	}
	attachments, cleanup, err := s.stageAttachments(attachments, contents)
	if err != nil {
		return d, ErrAttachmentChanged
	}
	defer cleanup()
	// Issue the operation identity in the runtime's open epoch before the
	// durable begin, so a replayed product database can never reissue it.
	invocation := ""
	identityMode := "legacy_unsupported"
	var epochError error
	unstarted := d
	unstarted.Snapshot = nil // A new attempt must never borrow a previous identity.
	if lifecycle, ok := s.browser.(LifecycleBrowser); ok {
		if state, err := lifecycle.OperationEpoch(ctx, binding.Provider); err == nil {
			identityMode = "epoch"
			if invocation, err = app.NewOperationID(state.Generation, state.OpenEpoch); err != nil {
				recordSendDiagnostic(owner, unstarted, "identity", "epoch_allocation_failed", "not_started", err)
				return d, err
			}
		} else if errors.Is(err, emailautomation.ErrLifecycleUnavailable) {
			// Sends recorded in the Gateway send ledger use the Store identity.
			identityMode = "gateway_ledger"
		} else {
			identityMode, epochError = "legacy_epoch_failed", err
		}
	}
	claimed, err := r.ChangeEmailDraft(ctx, store.EmailDraftCommand{OwnerID: owner, Action: "begin", Draft: store.EmailDraft{ID: id}, ExpectedVersion: expected, SendKey: key, InvocationID: invocation})
	if err != nil {
		if epochError != nil {
			recordSendDiagnostic(owner, unstarted, "identity", identityMode, "not_started", epochError)
		}
		recordSendDiagnostic(owner, unstarted, "begin", identityMode, "not_started", err)
		return d, err
	}
	if !claimed.Execute {
		if epochError != nil {
			recordSendDiagnostic(owner, unstarted, "identity", identityMode, "not_started", epochError)
		}
		return claimed.Draft, nil
	}
	recordSendDiagnostic(owner, claimed.Draft, "identity", identityMode, "sending", epochError)
	receipt, sendErr := browser.SendForOwner(ctx, owner, app.EmailSendRequest{Attachments: attachments, Provider: binding.Provider, Account: binding.Account, To: d.To, CC: d.CC, Mode: d.Mode, AccountAddress: mailbox.Address, ReplyTarget: d.ReplyTarget, Subject: d.Subject, Body: d.Body, InvocationID: claimed.Draft.Snapshot.InvocationID, BrowserCredentialGeneration: binding.BrowserCredentialGeneration, ProbeRevision: binding.ProbeRevision, ScriptRevision: binding.SendScriptRevision, SettingVersion: binding.SettingVersion})
	state, code := "sent", ""
	var proof *app.EmailSendResult
	if sendErr != nil {
		state = "unknown"
		code = "email_send_outcome_unknown"
		switch emailautomation.ErrorCode(sendErr) {
		case app.ToolErrorEmailPageContractChanged, app.ToolErrorEmailAdmissionStale, app.ToolErrorEmailNotConfigured, app.ToolErrorEmailInvalidInput, app.ToolErrorEmailDraftConflict, app.ToolErrorEmailDraftVerificationFailed, app.ToolErrorEmailSendControlUnverified, app.ToolErrorEmailSendNotDispatched:
			state = "failed"
			code = string(emailautomation.ErrorCode(sendErr))
		}
	} else {
		proof = &receipt
		if receipt.Status == "not_sent" {
			// The provider explicitly rejected this dispatch: definitively not
			// sent. Its specific code names the cause; a login rejection has
			// already moved the provider setting to login_required.
			if receipt.Provider != binding.Provider || !receipt.NotSent.ValidFor(claimed.Draft.Snapshot.InvocationID, receipt.Provider) ||
				receipt.NotSent.RejectionErrorCode(receipt.Provider) == "" {
				state, code, proof = "unknown", "email_send_outcome_unknown", nil
			} else {
				state, code = "failed", receipt.NotSent.RejectionErrorCode(receipt.Provider)
			}
		}
	}
	recordSendDiagnostic(owner, claimed.Draft, "send_result", identityMode, state, sendErr)
	// Persist completion even if the HTTP client disconnected; an interrupted process leaves sending fenced.
	finishCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	out, err := r.ChangeEmailDraft(finishCtx, store.EmailDraftCommand{OwnerID: owner, Action: "finish", Draft: store.EmailDraft{ID: id, State: state}, SendKey: key, ErrorCode: code, Receipt: proof})
	if err != nil {
		recordSendDiagnostic(owner, claimed.Draft, "persist_result", identityMode, "uncommitted", err)
		return claimed.Draft, err
	}
	recordSendDiagnostic(owner, out.Draft, "persist_result", identityMode, out.Draft.State, nil)
	// The result is durable; acknowledge it now. A failure is retried by the
	// lifecycle maintenance loop and never affects the send outcome.
	if acked, ackErr := s.acknowledgeDraft(finishCtx, owner, out.Draft, mailbox.Provider); ackErr == nil {
		out.Draft = acked
	} else {
		recordSendDiagnostic(owner, out.Draft, "ack", identityMode, out.Draft.State, ackErr)
	}
	return out.Draft, nil
}

func (s *Service) acknowledgeDraft(ctx context.Context, owner string, d store.EmailDraft, provider string) (store.EmailDraft, error) {
	lifecycle, ok := s.browser.(LifecycleBrowser)
	if !ok || d.Receipt == nil || d.Receipt.Lifecycle == nil || d.Receipt.Lifecycle.Acknowledged {
		return d, nil
	}
	if err := lifecycle.AcknowledgeSend(ctx, provider, *d.Receipt.Lifecycle, "draft."+d.ID+"."+d.SendKey); err != nil {
		return d, err
	}
	out, err := s.repository.ChangeEmailDraft(ctx, store.EmailDraftCommand{OwnerID: owner, Action: "ack", Draft: store.EmailDraft{ID: d.ID}, SendKey: d.SendKey})
	if err != nil {
		return d, err
	}
	return out.Draft, nil
}

// ResolveDraft records the user's conclusion for a send whose outcome stays
// unknown after reconciliation. The runtime closes the original task without
// dispatching; sending again is a separate review with a new identity.
func (s *Service) ResolveDraft(ctx context.Context, owner, id string, expected int64, resolution string) (store.EmailDraft, error) {
	switch resolution {
	case "confirmed_sent", "confirmed_not_sent", "accept_unknown":
	default:
		return store.EmailDraft{}, ErrInvalidInput
	}
	rows, err := s.repository.ListEmailDrafts(ctx, owner, id)
	if err != nil {
		return store.EmailDraft{}, err
	}
	if len(rows) != 1 {
		return store.EmailDraft{}, ErrNotFound
	}
	d := rows[0]
	if d.State != "unknown" || d.Version != expected || d.Snapshot == nil {
		return d, ErrConflict
	}
	box, exists, err := s.repository.GetEmailMailbox(ctx, owner, d.MailboxID)
	if err != nil {
		return d, err
	}
	if !exists {
		return d, ErrConflict
	}
	// Gateway-ledger sends resolve in the ledger; App-CLI identities through
	// their original lifecycle key.
	if resolver, ok := s.browser.(OwnerSendResolver); ok {
		status, err := resolver.ResolveSendForOwner(ctx, owner, box.Provider, d.Snapshot.InvocationID, resolution)
		if err != nil {
			return d, err
		}
		if status != "resolved" {
			return d, ErrConflict
		}
	} else if browser, ok := s.browser.(LifecycleBrowser); ok {
		status, err := browser.ResolveSend(ctx, box.Provider, d.Snapshot.InvocationID, resolution)
		if err != nil {
			return d, err
		}
		if status != "resolved" {
			return d, ErrConflict
		}
	}
	out, err := s.repository.ChangeEmailDraft(ctx, store.EmailDraftCommand{OwnerID: owner, Action: "resolve_user", Draft: store.EmailDraft{ID: id},
		ExpectedVersion: expected, SendKey: d.SendKey, Resolution: resolution})
	if err != nil {
		return d, err
	}
	return out.Draft, nil
}

// ReconcileDraft links an existing captured Sent source by proved provider identity only.
func (s *Service) ReconcileDraft(ctx context.Context, owner, id string) (store.EmailDraft, error) {
	rows, err := s.repository.ListEmailDrafts(ctx, owner, id)
	if err != nil {
		return store.EmailDraft{}, err
	}
	d := rows[0]
	if (d.State == "unknown" || d.State == "sending" || d.State == "sent" && d.Receipt != nil && d.Receipt.ProviderMessageID == "") && d.Snapshot != nil {
		browser, ok := s.browser.(ComposeBrowser)
		if !ok {
			return d, ErrComposeUnavailable
		}
		box, ok, err := s.repository.GetEmailMailbox(ctx, owner, d.MailboxID)
		if err != nil {
			return d, err
		}
		if !ok || !box.Active || box.BindingGeneration != d.MailboxGeneration {
			return d, ErrConflict
		}
		binding, err := browser.Admit(ctx, owner, box.Provider)
		if err != nil {
			return d, err
		}
		snap := d.Snapshot
		receipt, err := browser.ReconcileSendForOwner(ctx, owner, app.EmailSendRequest{Attachments: snap.Attachments, Provider: binding.Provider, Account: binding.Account, Mode: "reconcile", AccountAddress: box.Address, To: snap.To, CC: snap.CC, Subject: snap.Subject, Body: snap.Body, ReplyTarget: snap.ReplyTarget, InvocationID: snap.InvocationID, BrowserCredentialGeneration: binding.BrowserCredentialGeneration, ProbeRevision: binding.ProbeRevision, ScriptRevision: binding.SendScriptRevision, SettingVersion: binding.SettingVersion})
		if emailautomation.ErrorCode(err) == app.ToolErrorEmailSendNotDispatched {
			// The runtime closed an original send that never released its
			// dispatch: it is definitively not sent and may be reviewed again.
			result, changeErr := s.repository.ChangeEmailDraft(ctx, store.EmailDraftCommand{OwnerID: owner, Action: "resolve_not_dispatched", Draft: store.EmailDraft{ID: id}, ExpectedVersion: d.Version, SendKey: d.SendKey})
			if changeErr != nil {
				return d, changeErr
			}
			return result.Draft, nil
		}
		if err != nil {
			return d, err
		}
		if receipt.Status == "sent" {
			result, err := s.repository.ChangeEmailDraft(ctx, store.EmailDraftCommand{OwnerID: owner, Action: "resolve", Draft: store.EmailDraft{ID: id, State: "sent"}, SendKey: d.SendKey, Receipt: &receipt})
			if err != nil {
				return d, err
			}
			d = result.Draft
		}
		if receipt.Status == "not_sent" {
			if receipt.Provider != box.Provider || !receipt.NotSent.ValidFor(snap.InvocationID, receipt.Provider) || receipt.ProviderMessageID != "" || receipt.ProviderThreadID != "" {
				return d, ErrConflict
			}
			result, err := s.repository.ChangeEmailDraft(ctx, store.EmailDraftCommand{OwnerID: owner, Action: "resolve_not_sent", Draft: store.EmailDraft{ID: id, State: "failed"}, ExpectedVersion: d.Version, SendKey: d.SendKey, ErrorCode: "email_send_not_dispatched", Receipt: &receipt})
			if err != nil {
				return d, err
			}
			d = result.Draft
		}
	}
	out, err := s.repository.ChangeEmailDraft(ctx, store.EmailDraftCommand{OwnerID: owner, Action: "reconcile", Draft: store.EmailDraft{ID: id}})
	return out.Draft, err
}
func (s *Service) ConfirmDraftSource(ctx context.Context, owner, id, source string) (store.EmailDraft, error) {
	out, err := s.repository.ChangeEmailDraft(ctx, store.EmailDraftCommand{OwnerID: owner, Action: "confirm_source", Draft: store.EmailDraft{ID: id, SentMailID: source}})
	return out.Draft, err
}

func (s *Service) SentSources(ctx context.Context, q store.EmailQuery) (MessagesView, error) {
	q.Direction = "sent"
	q.RequireNativeCapture = true
	return s.Messages(ctx, q)
}

func (s *Service) DraftPage(ctx context.Context, q store.EmailQuery) (store.EmailDraftPage, error) {
	return s.repository.ListEmailDraftPage(ctx, q)
}
