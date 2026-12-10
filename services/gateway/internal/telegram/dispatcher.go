package telegram

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/approval"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/channel"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/config"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/connectorruntime"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
)

type DispatcherRepository interface {
	store.OwnerRepository
	store.ConnectorRepository
	store.SessionRepository
	store.ConversationRepository
	store.RunRepository
	store.ApprovalRepository
	store.AuditRepository
	store.ArtifactMetadataRepository
	store.ScheduleRepository
	store.DeliveryRecordRepository
	store.ExternalChatRepository
	store.MCPRepository
}

type Dispatcher struct {
	store       DispatcherRepository
	runtime     connectorruntime.AgentBridge
	client      BotAPI
	transcriber VoiceTranscriber
	normalizer  func(context.Context, string, string, int) error
	cfg         config.Config
	channelCfg  config.NotificationChannelConfig
	core        channel.Dispatcher
}

// telegramProfile keeps Telegram's choices in the shared dispatch flow: an
// existing chat is reused unchanged, only fresh receives are authorized, and
// a failed send records its connector error code.
var telegramProfile = channel.Profile{
	Channel:           "telegram",
	Name:              "telegram",
	ConversationTitle: "Telegram conversation",
	OutboundErrorText: connectorErrorCode,
}

// telegramVocabulary lists the text replies Telegram reads as approval decisions.
var telegramVocabulary = channel.Vocabulary{
	Trim:    " \t\r\n.!?,",
	Approve: []string{"yes", "y", "ok", "approve", "confirm", "确认", "同意", "执行", "继续"},
	Reject:  []string{"no", "n", "reject", "cancel", "取消", "拒绝", "停止"},
}

// WithApprovals shares the gateway's approval service so Telegram applies the
// same decision rules under the same per-approval lock as every other entry.
func (d *Dispatcher) WithApprovals(service *approval.Service) *Dispatcher {
	copy := *d
	copy.core = copy.core.WithApprovals(service)
	return &copy
}

func (d *Dispatcher) WithResultDeliverer(deliverer connectorruntime.ResultDeliverer) *Dispatcher {
	copy := *d
	copy.core = copy.core.WithResultDeliverer(deliverer)
	return &copy
}

func NewDispatcher(st DispatcherRepository, runtime connectorruntime.AgentRuntime, cfg config.Config, transcribers ...VoiceTranscriber) *Dispatcher {
	transcriber := VoiceTranscriber(DisabledVoiceTranscriber{})
	if len(transcribers) > 0 && transcribers[0] != nil {
		transcriber = transcribers[0]
	}
	return &Dispatcher{
		store:       st,
		runtime:     connectorruntime.NewAgentBridge(runtime),
		transcriber: transcriber,
		normalizer:  normalizeTelegramAudio,
		cfg:         cfg,
		channelCfg:  cfg.Tools.Notifications.Channels["telegram"],
		// Standalone dispatchers (tests, tools) get their own approval
		// service; the gateway shares one through WithApprovals.
		core: channel.New(st, runtime, telegramProfile),
	}
}

func (d *Dispatcher) WithAudioNormalizer(normalizer func(context.Context, string, string, int) error) *Dispatcher {
	copy := *d
	if normalizer != nil {
		copy.normalizer = normalizer
	}
	return &copy
}

func (d *Dispatcher) WithClient(client BotAPI) *Dispatcher {
	copy := *d
	copy.client = client
	return &copy
}

func (d *Dispatcher) HandleUpdate(ctx context.Context, binding app.NotificationBinding, update Update) error {
	if d.client == nil {
		return NewConnectorError(CodeBindingUnavailable, false, nil)
	}
	if update.CallbackQuery != nil {
		return d.handleCallback(ctx, binding, update)
	}
	message := update.Message
	if message == nil || message.From == nil || message.Chat.Type != "private" {
		return nil
	}
	chatSession, err := d.ensureChatSession(ctx, binding, *message.From, message.Chat.ID, message.MessageThreadID)
	if err != nil {
		return NewConnectorError(CodeBindingUnavailable, true, err)
	}
	text := strings.TrimSpace(message.Text)
	if text == "" {
		text = strings.TrimSpace(message.Caption)
	}
	command, isCommand := telegramCommand(text)
	if isCommand {
		switch command {
		case "new":
			return d.resetConversation(ctx, binding, chatSession, message)
		case "status":
			pending := 0
			approvals, err := d.store.ListApprovals(ctx, app.ApprovalStatusPending)
			if err != nil {
				return NewConnectorError("approval_store_unavailable", true, err)
			}
			for _, approval := range approvals {
				if approval.SessionID == chatSession.LinkedSessionID {
					pending++
				}
			}
			return d.sendAndRecord(ctx, binding, chatSession, message.Chat.ID, message.MessageThreadID,
				fmt.Sprintf("Telegram is connected. Pending approvals: %d.", pending), "cmd-status:"+strconv.FormatInt(message.MessageID, 10), "", nil)
		case "help", "start":
			return d.sendAndRecord(ctx, binding, chatSession, message.Chat.ID, message.MessageThreadID,
				"Commands:\n/new start a new conversation\n/status show connector status\n/help show help\n\nYou can send text, photos, supported documents, or voice notes.",
				"cmd-help:"+strconv.FormatInt(message.MessageID, 10), "", nil)
		}
	}

	externalID := inboundMessageExternalID(message)
	admission, err := d.core.Admit(ctx, chatSession, externalID, app.MessageReceiveRecord{})
	if err != nil {
		return storeConnectorError(err)
	}
	receives, receive := d.core.Receives(), admission.Receive
	if admission.Seen {
		switch admission.Existing.Status {
		case "processed":
			return d.resumeOutbound(ctx, binding, chatSession, message.Chat.ID, message.MessageThreadID, admission.Existing.LinkedRunID)
		case "needs_user_instruction":
			return nil
		}
	}
	approval, ok, err := d.core.PendingApproval(ctx, chatSession.LinkedSessionID)
	if err != nil {
		return NewConnectorError("approval_store_unavailable", true, err)
	}
	if ok {
		if decision, parsed := channel.ParseApprovalReply(text, telegramVocabulary); parsed {
			inbound, err := d.saveInbound(ctx, chatSession, binding, externalID, text, "received", approval.RunID)
			if err != nil {
				return NewConnectorError("external_chat_store_unavailable", true, err)
			}
			if _, err := receives.Advance(ctx, receive, "processed", inbound.ID, approval.RunID); err != nil {
				return NewConnectorError("receive_store_unavailable", true, err)
			}
			return d.resolveApproval(ctx, binding, chatSession, message.Chat.ID, message.MessageThreadID, approval, decision, "Telegram text reply")
		}
	}

	attachments, voiceText, err := d.messageAttachments(ctx, chatSession, message)
	if err != nil {
		if _, persistErr := receives.Advance(ctx, receive, "failed", "", ""); persistErr != nil {
			return NewConnectorError("receive_store_unavailable", true, persistErr)
		}
		return d.sendAndRecord(ctx, binding, chatSession, message.Chat.ID, message.MessageThreadID,
			attachmentErrorMessage(err), "attachment-error:"+externalID, "", nil)
	}
	if text == "" {
		text = strings.TrimSpace(voiceText)
	} else if strings.TrimSpace(voiceText) != "" {
		text += "\n\nVoice transcript: " + strings.TrimSpace(voiceText)
	}
	if text == "" && len(attachments) == 0 {
		if _, err := receives.Advance(ctx, receive, "rejected", "", ""); err != nil {
			return NewConnectorError("receive_store_unavailable", true, err)
		}
		return nil
	}
	receive, err = receives.Advance(ctx, receive, "normalized", "", "")
	if err != nil {
		return NewConnectorError("receive_store_unavailable", true, err)
	}
	if text == "" {
		contextText := attachmentContext(attachments)
		inbound, err := d.saveInbound(ctx, chatSession, binding, externalID, contextText, "needs_user_instruction", "")
		if err != nil {
			return NewConnectorError("external_chat_store_unavailable", true, err)
		}
		if _, err := d.store.AddMessage(ctx, app.Message{
			ID:          stableTelegramID("message", binding.ID, externalID),
			SessionID:   chatSession.LinkedSessionID,
			Role:        "user",
			Content:     contextText,
			Attachments: attachments,
			CreatedAt:   telegramMessageTime(message),
		}); err != nil {
			if _, persistErr := receives.Advance(ctx, receive, "failed", inbound.ID, ""); persistErr != nil {
				return NewConnectorError("receive_store_unavailable", true, persistErr)
			}
			return NewConnectorError("message_store_unavailable", true, err)
		}
		if _, err := receives.Advance(ctx, receive, "processed", inbound.ID, ""); err != nil {
			return NewConnectorError("receive_store_unavailable", true, err)
		}
		return d.sendAndRecord(ctx, binding, chatSession, message.Chat.ID, message.MessageThreadID,
			"I received the attachment. Tell me whether to read, summarize, extract, modify, or inspect it.", "attachment-help:"+externalID, "", nil)
	}

	runID := stableTelegramID("run", binding.ID, externalID)
	inbound, err := d.saveInbound(ctx, chatSession, binding, externalID, text, "processing", runID)
	if err != nil {
		return NewConnectorError("external_chat_store_unavailable", true, err)
	}
	receive, err = receives.Advance(ctx, receive, "routed", inbound.ID, runID)
	if err != nil {
		return NewConnectorError("receive_store_unavailable", true, err)
	}
	_ = d.client.SendChatAction(ctx, message.Chat.ID, message.MessageThreadID, "typing")
	ingress := telegramIngress(binding, chatSession, externalID, message.MessageThreadID)
	result, err := d.runtime.Handle(ctx, connectorruntime.AgentRequest{
		SessionID:   chatSession.LinkedSessionID,
		MessageID:   stableTelegramID("message", binding.ID, externalID),
		RunID:       runID,
		Text:        text,
		Attachments: attachments,
		Ingress:     &ingress,
	})
	if err != nil {
		inbound.Status = "failed"
		inbound.Error = connectorErrorCode(err)
		if _, persistErr := d.store.SaveExternalChatMessage(ctx, inbound); persistErr != nil {
			return errors.Join(err, NewConnectorError("external_chat_store_unavailable", true, persistErr))
		}
		if _, persistErr := receives.Advance(ctx, receive, "failed", inbound.ID, runID); persistErr != nil {
			return NewConnectorError("receive_store_unavailable", true, persistErr)
		}
		return err
	}
	inbound.Status = "processed"
	inbound.LinkedRunID = result.Run.ID
	if _, err := d.store.SaveExternalChatMessage(ctx, inbound); err != nil {
		return NewConnectorError("external_chat_store_unavailable", true, err)
	}
	if _, err := receives.Advance(ctx, receive, "processed", inbound.ID, result.Run.ID); err != nil {
		return NewConnectorError("receive_store_unavailable", true, err)
	}
	if len(result.Approvals) > 0 {
		approval := result.Approvals[len(result.Approvals)-1]
		return d.sendAndRecord(ctx, binding, chatSession, message.Chat.ID, message.MessageThreadID, approvalPrompt(approval), result.Run.ID, result.Run.ID, approvalKeyboard(approval.ID))
	}
	return d.core.DeliverAgentResult(ctx, result, ingress)
}

func (d *Dispatcher) handleCallback(ctx context.Context, binding app.NotificationBinding, update Update) error {
	query := update.CallbackQuery
	if query == nil || query.Message == nil {
		return nil
	}
	parts := strings.Split(query.Data, ":")
	if len(parts) != 3 || parts[0] != "approval" || (parts[2] != "approve" && parts[2] != "reject") {
		_ = d.client.AnswerCallbackQuery(ctx, query.ID, "Unsupported action")
		return nil
	}
	chatSession, err := d.ensureChatSession(ctx, binding, query.From, query.Message.Chat.ID, query.Message.MessageThreadID)
	if err != nil {
		return NewConnectorError(CodeBindingUnavailable, true, err)
	}
	approval, ok, err := d.core.ApprovalByID(ctx, parts[1])
	if err != nil {
		return NewConnectorError("approval_store_unavailable", true, err)
	}
	if !ok || approval.Status != app.ApprovalStatusPending || approval.SessionID != chatSession.LinkedSessionID {
		_ = d.client.AnswerCallbackQuery(ctx, query.ID, "This approval is no longer pending")
		return nil
	}
	if err := d.client.AnswerCallbackQuery(ctx, query.ID, "Received"); err != nil {
		return err
	}
	if _, err := d.saveInbound(ctx, chatSession, binding, "callback:"+query.ID, query.Data, "received", approval.RunID); err != nil {
		return NewConnectorError("external_chat_store_unavailable", true, err)
	}
	return d.resolveApproval(ctx, binding, chatSession, query.Message.Chat.ID, query.Message.MessageThreadID, approval, parts[2] == "approve", "Telegram button")
}

func (d *Dispatcher) resolveApproval(ctx context.Context, binding app.NotificationBinding, chatSession app.ExternalChatSession, chatID, threadID int64, pending app.Approval, approved bool, actor string) error {
	notes := channel.ApprovalNotes{Approved: "approved from " + actor, Rejected: "rejected from " + actor, RejectReason: "user rejected approval from Telegram"}
	return d.core.DecideApproval(ctx, chatSession, pending, approved, notes, telegramApprovalReplies{
		dispatcher: d, binding: binding, chatSession: chatSession, chatID: chatID, threadID: threadID, pending: pending,
	})
}

// telegramApprovalReplies answers an approval decision in the Telegram chat.
type telegramApprovalReplies struct {
	dispatcher       *Dispatcher
	binding          app.NotificationBinding
	chatSession      app.ExternalChatSession
	chatID, threadID int64
	pending          app.Approval
}

func (r telegramApprovalReplies) Notice(ctx context.Context, notice channel.Notice, runID string) error {
	text := ""
	switch notice.Kind {
	case channel.NoticeGone:
		return nil
	case channel.NoticeInputRequired:
		text = "This approval needs details that can only be entered in the SparkClaw app."
	case channel.NoticeHostOnly:
		text = "This approval can only be decided in the SparkClaw app."
	case channel.NoticeNotWaiting:
		text = "This approval is no longer pending."
	case channel.NoticeFailed:
		return r.dispatcher.sendAndRecord(ctx, r.binding, r.chatSession, r.chatID, r.threadID, "The approved action failed.", "approval-failed:"+r.pending.ID, runID, nil)
	case channel.NoticeRejected:
		text = "Canceled. The requested action was not executed."
	case channel.NoticeExecuted:
		text = "Approved and executed."
	}
	return r.dispatcher.sendAndRecord(ctx, r.binding, r.chatSession, r.chatID, r.threadID, text, "approval:"+r.pending.ID, runID, nil)
}

func (r telegramApprovalReplies) Prompt(ctx context.Context, next app.Approval, runID string) error {
	return r.dispatcher.sendAndRecord(ctx, r.binding, r.chatSession, r.chatID, r.threadID, approvalPrompt(next), "approval:"+r.pending.ID, runID, approvalKeyboard(next.ID))
}

func (r telegramApprovalReplies) Deliver(ctx context.Context, result agent.Result) error {
	ingress := telegramIngress(r.binding, r.chatSession, "approval:"+r.pending.ID, r.threadID)
	return r.dispatcher.core.DeliverAgentResult(ctx, result, ingress)
}

// storeConnectorError maps a shared-flow store failure onto the connector
// error Telegram reports for that store.
func storeConnectorError(err error) error {
	var storeErr *channel.StoreStepError
	if !errors.As(err, &storeErr) {
		return err
	}
	switch storeErr.Store {
	case channel.ReceiveStore:
		return NewConnectorError("receive_store_unavailable", true, storeErr.Err)
	default:
		return NewConnectorError("external_chat_store_unavailable", true, storeErr.Err)
	}
}

func telegramIngress(binding app.NotificationBinding, chatSession app.ExternalChatSession, nativeMessageID string, threadID int64) app.MessageIngressContext {
	nativeThreadRef := ""
	if threadID != 0 {
		nativeThreadRef = strconv.FormatInt(threadID, 10)
	}
	return channel.Ingress(binding, chatSession, nativeMessageID, nativeThreadRef)
}

func (d *Dispatcher) resetConversation(ctx context.Context, binding app.NotificationBinding, chatSession app.ExternalChatSession, message *Message) error {
	externalID := inboundMessageExternalID(message)
	if _, err := d.saveInbound(ctx, chatSession, binding, externalID, message.Text, "received", ""); err != nil {
		return NewConnectorError("external_chat_store_unavailable", true, err)
	}
	chatSession, err := d.core.ResetConversation(ctx, chatSession, binding, "")
	if err != nil {
		return storeConnectorError(err)
	}
	return d.sendAndRecord(ctx, binding, chatSession, message.Chat.ID, message.MessageThreadID, "A new conversation has started.", "cmd-new:"+externalID, "", nil)
}

func (d *Dispatcher) sendAndRecord(ctx context.Context, binding app.NotificationBinding, chatSession app.ExternalChatSession, chatID, threadID int64, answer, sourceID, runID string, keyboard *InlineKeyboardMarkup) error {
	if sourceID == "" {
		sourceID = stableTelegramID("answer", binding.ID, answer)
	}
	if keyboard == nil {
		if sent, err := d.sendMediaAnswer(ctx, chatSession, chatID, threadID, answer); sent {
			return d.recordOutbound(ctx, chatSession, binding, "out:"+sourceID+":media", answer, runID, err)
		}
	}
	for index, chunk := range splitTelegramText(answer, 4000) {
		externalID := fmt.Sprintf("out:%s:%d", sourceID, index)
		sent, err := d.core.OutboundSent(ctx, chatSession, externalID)
		if err != nil {
			return NewConnectorError("external_chat_store_unavailable", true, err)
		}
		if sent {
			continue
		}
		markup := keyboard
		if index > 0 {
			markup = nil
		}
		_, err = d.client.SendMessage(ctx, chatID, threadID, chunk, markup)
		if recordErr := d.recordOutbound(ctx, chatSession, binding, externalID, chunk, runID, err); recordErr != nil {
			return recordErr
		}
	}
	return nil
}

func (d *Dispatcher) recordOutbound(ctx context.Context, chatSession app.ExternalChatSession, binding app.NotificationBinding, externalID, content, runID string, sendErr error) error {
	return d.core.RecordOutbound(ctx, chatSession, binding.ID, channel.Record{
		ID:         stableTelegramID("outbound", chatSession.ID, externalID),
		ExternalID: externalID,
		Content:    content,
		RunID:      runID,
	}, sendErr)
}

func (d *Dispatcher) resumeOutbound(ctx context.Context, binding app.NotificationBinding, chatSession app.ExternalChatSession, chatID, threadID int64, runID string) error {
	message, ok, err := d.core.UnsentOutbound(ctx, chatSession, runID)
	if err != nil {
		return NewConnectorError("external_chat_store_unavailable", true, err)
	}
	if !ok {
		return nil
	}
	sourceID := strings.TrimPrefix(message.ExternalMessageID, "out:")
	if separator := strings.LastIndex(sourceID, ":"); separator > 0 {
		sourceID = sourceID[:separator]
	}
	return d.sendAndRecord(ctx, binding, chatSession, chatID, threadID, message.Content, sourceID, runID, nil)
}

func (d *Dispatcher) saveInbound(ctx context.Context, chatSession app.ExternalChatSession, binding app.NotificationBinding, externalID, content, status, runID string) (app.ExternalChatMessage, error) {
	return d.core.SaveInbound(ctx, chatSession, binding.ID, channel.Record{
		ID:           stableTelegramID("inbound", chatSession.ID, externalID),
		ExternalID:   externalID,
		Content:      content,
		ContextToken: binding.ContextToken,
		RunID:        runID,
		Status:       status,
	})
}

func (d *Dispatcher) ensureChatSession(ctx context.Context, binding app.NotificationBinding, user User, chatID, threadID int64) (app.ExternalChatSession, error) {
	return d.core.EnsureChat(ctx, channel.ChatSpec{
		Binding:          binding,
		ExternalUserID:   strconv.FormatInt(user.ID, 10),
		ExternalChatID:   strconv.FormatInt(chatID, 10),
		ExternalThreadID: threadIDString(threadID),
		DisplayName:      user.DisplayName(),
		ProviderCursor:   binding.ProviderCursor,
		ContextToken:     binding.ContextToken,
		Owner: func(ctx context.Context) (channel.Owner, error) {
			return d.chatOwner(ctx, binding)
		},
	})
}

// chatOwner is the binding's owner profile, or the default profile when the
// binding names none; its workspace falls back to the configured default.
func (d *Dispatcher) chatOwner(ctx context.Context, binding app.NotificationBinding) (channel.Owner, error) {
	ownerID := strings.TrimSpace(binding.OwnerID)
	if ownerID == "" {
		ownerID = app.DefaultOwnerID
	}
	profile, ok, err := d.store.GetOwnerProfileByID(ctx, ownerID)
	if err != nil {
		return channel.Owner{}, err
	}
	if !ok {
		profile, err = d.store.GetOwnerProfile(ctx)
		if err != nil {
			return channel.Owner{}, err
		}
	}
	workspaceRoot := strings.TrimSpace(profile.WorkspaceRoot)
	if workspaceRoot == "" {
		workspaceRoot = strings.TrimSpace(d.cfg.Workspaces.DefaultRoot)
	}
	return channel.Owner{ID: profile.ID, WorkspaceRoot: workspaceRoot}, nil
}

func telegramCommand(text string) (string, bool) {
	fields := strings.Fields(strings.TrimSpace(text))
	if len(fields) == 0 || !strings.HasPrefix(fields[0], "/") {
		return "", false
	}
	command := strings.TrimPrefix(strings.ToLower(strings.SplitN(fields[0], "@", 2)[0]), "/")
	return command, command != ""
}

func approvalPrompt(approval app.Approval) string {
	action := strings.TrimSpace(approval.Summary)
	if action == "" {
		action = approval.Tool
	}
	return "Approval required before execution:\n" + action
}

func approvalKeyboard(approvalID string) *InlineKeyboardMarkup {
	return &InlineKeyboardMarkup{InlineKeyboard: [][]InlineKeyboardButton{{
		{Text: "Confirm", CallbackData: "approval:" + approvalID + ":approve"},
		{Text: "Cancel", CallbackData: "approval:" + approvalID + ":reject"},
	}}}
}

func splitTelegramText(text string, maxRunes int) []string {
	text = strings.TrimSpace(text)
	if text == "" {
		return []string{" "}
	}
	runes := []rune(text)
	chunks := []string{}
	for len(runes) > maxRunes {
		cut := maxRunes
		for index := maxRunes; index > maxRunes/2; index-- {
			if runes[index-1] == '\n' {
				cut = index
				break
			}
		}
		chunks = append(chunks, strings.TrimSpace(string(runes[:cut])))
		runes = runes[cut:]
	}
	if tail := strings.TrimSpace(string(runes)); tail != "" {
		chunks = append(chunks, tail)
	}
	return chunks
}

func attachmentContext(attachments []app.MessageAttachment) string {
	lines := []string{"Telegram attachment received without an instruction:"}
	for _, attachment := range attachments {
		lines = append(lines, fmt.Sprintf("- name=%s path=%s content_type=%s bytes=%d", attachment.Name, attachment.RelPath, attachment.ContentType, attachment.Bytes))
	}
	return strings.Join(lines, "\n")
}

func attachmentErrorMessage(err error) string {
	switch connectorErrorCode(err) {
	case CodeAttachmentTooLarge:
		return "The attachment is too large for this Telegram connector."
	case CodeAttachmentUnsupported:
		return "This attachment type is not supported."
	case CodeVoiceUnavailable:
		return "Voice transcription is unavailable. Please send text instead."
	default:
		return "The attachment could not be processed."
	}
}

func inboundMessageExternalID(message *Message) string {
	return strconv.FormatInt(message.Chat.ID, 10) + ":" + strconv.FormatInt(message.MessageID, 10)
}

func telegramMessageTime(message *Message) time.Time {
	if message.Date <= 0 {
		return time.Now().UTC()
	}
	return time.Unix(message.Date, 0).UTC()
}

func stableTelegramID(prefix string, parts ...string) string {
	return channel.StableID(prefix, parts...)
}

func workspacePath(root, relPath string) (string, bool) {
	root, err := filepath.Abs(strings.TrimSpace(root))
	if err != nil || root == "" {
		return "", false
	}
	path, err := filepath.Abs(filepath.Join(root, filepath.FromSlash(relPath)))
	return path, err == nil && strings.HasPrefix(path, root+string(filepath.Separator))
}
