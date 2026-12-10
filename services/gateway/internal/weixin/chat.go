package weixin

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/approval"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/config"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/connectorruntime"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/credential"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/delivery"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/messagecontrol"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/notification"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
)

const (
	// statusDeliveryFailed marks an inbound message whose reply was produced
	// but not handed to the provider; a redelivery retries only the send.
	statusDeliveryFailed = "delivery_failed"
	// statusDeliveryBlocked marks a message whose delivery failed for a
	// reason that cannot heal on its own (binding revoked, connector
	// disabled, payload rejected). The message is terminal: it is never
	// retried and does not hold the binding's cursor back.
	statusDeliveryBlocked = "delivery_blocked"

	// Pending reply kinds persisted on delivery_failed records. The kind
	// selects the retry action and the record status after a successful retry.
	pendingReplyWorkflowResult   = "workflow_result"
	pendingReplyControlText      = "control_text"
	pendingReplyAttachmentPrompt = "attachment_prompt"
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
	store             DispatcherRepository
	runtime           connectorruntime.AgentBridge
	cfg               config.NotificationChannelConfig
	workspaceBaseRoot string
	results           connectorruntime.ResultDeliverer
	credentials       credential.CredentialVault
	approvals         *approval.Service
}

// WithApprovals shares the gateway's approval service so WeChat applies the
// same decision rules under the same per-approval lock as every other entry.
func (d *Dispatcher) WithApprovals(service *approval.Service) *Dispatcher {
	copy := *d
	copy.approvals = service
	return &copy
}

func (d *Dispatcher) approvalService() (*approval.Service, error) {
	if d.approvals == nil {
		return nil, errors.New("weixin approval service is unavailable")
	}
	return d.approvals, nil
}

// standaloneApprovals gives dispatchers built outside the gateway (tests,
// tools) their own service; the gateway shares one through WithApprovals.
func standaloneApprovals(st DispatcherRepository, runtime connectorruntime.AgentRuntime) *approval.Service {
	repository, ok := st.(approval.Repository)
	if !ok || runtime == nil {
		return nil
	}
	return approval.NewService(repository, runtime)
}

func (d *Dispatcher) WithResultDeliverer(deliverer connectorruntime.ResultDeliverer) *Dispatcher {
	copy := *d
	copy.results = deliverer
	return &copy
}

func (d *Dispatcher) WithCredentialVault(vault credential.CredentialVault) *Dispatcher {
	copy := *d
	copy.credentials = vault
	return &copy
}

type InboundMessage struct {
	Binding         app.NotificationBinding
	FromUserID      string
	ContextToken    string
	Text            string
	Attachments     []app.MessageAttachment
	AttachmentError string // Controlled import failure; never model input or partial-source success.
	ExternalID      string
	ProviderCursor  string
	CreatedAt       time.Time
	ReceiveRecord   app.MessageReceiveRecord
}

func NewDispatcher(st DispatcherRepository, runtime connectorruntime.AgentRuntime, cfg config.NotificationChannelConfig) *Dispatcher {
	return &Dispatcher{store: st, runtime: connectorruntime.NewAgentBridge(runtime), cfg: cfg, approvals: standaloneApprovals(st, runtime)}
}

func NewDispatcherWithConfig(st DispatcherRepository, runtime connectorruntime.AgentRuntime, cfg config.Config) *Dispatcher {
	return &Dispatcher{
		store:             st,
		runtime:           connectorruntime.NewAgentBridge(runtime),
		cfg:               cfg.Tools.Notifications.Channels["weixin"],
		workspaceBaseRoot: strings.TrimSpace(cfg.Workspaces.DefaultRoot),
		approvals:         standaloneApprovals(st, runtime),
	}
}

func (d *Dispatcher) HandleInbound(ctx context.Context, inbound InboundMessage) error {
	text := strings.TrimSpace(inbound.Text)
	if text == "" && len(inbound.Attachments) == 0 && inbound.AttachmentError == "" {
		return nil
	}
	chatSession, err := d.ensureChatSession(ctx, inbound)
	if err != nil {
		return fmt.Errorf("weixin owner profile is temporarily unavailable: %w", err)
	}
	externalID := strings.TrimSpace(inbound.ExternalID)
	if externalID == "" {
		externalID = stableInboundID(inbound)
	}
	receives := messagecontrol.NewReceiveLifecycle(d.store)
	receive := inbound.ReceiveRecord
	if receive.ID == "" {
		// Inbound work was admitted by the running weixin connector; resolving
		// its own source endpoint must not re-check the enable gate (a disable
		// mid-drain would otherwise strand the admitted message).
		endpoint, err := messagecontrol.NewEndpointRegistry(d.store).GetAdmittedSource(ctx, app.EndpointID(chatSession.ID))
		if err != nil {
			return err
		}
		receive, _, err = receives.Begin(ctx, endpoint, externalID)
		if err != nil {
			return fmt.Errorf("weixin receive state unavailable: %w", err)
		}
		receive, err = receives.Advance(ctx, receive, "authorized", "", "")
		if err != nil {
			return fmt.Errorf("weixin receive state unavailable: %w", err)
		}
	}
	// A message whose previous dispatch failed may be delivered again by the
	// provider (the cursor is only advanced after successful dispatch); reuse
	// its record so the retry does not duplicate the chat history.
	retryID := ""
	existing, ok, err := d.store.FindExternalChatMessageByExternalID(ctx, chatSession.ID, externalID)
	if err != nil {
		return fmt.Errorf("read weixin external chat message: %w", err)
	}
	if ok {
		if existing.Status != "failed" && existing.Status != statusDeliveryFailed {
			return nil
		}
		// The reply for this message was already produced and persisted; only
		// the provider hand-off failed. Retry just that step — re-entering
		// the runtime would replay the workflow's side effects (tool calls,
		// browser actions, file writes, outbound sends).
		if existing.Status == statusDeliveryFailed && existing.PendingReplyKind != "" {
			return d.retryPendingReply(ctx, inbound, chatSession, existing, receives, receive)
		}
		retryID = existing.ID
	}
	receivedAt := inbound.CreatedAt
	if receivedAt.IsZero() {
		receivedAt = time.Now().UTC()
	}
	receive, err = receives.Advance(ctx, receive, "normalized", "", "")
	if err != nil {
		return fmt.Errorf("weixin receive state unavailable: %w", err)
	}
	if text != "" && len(inbound.Attachments) == 0 && inbound.AttachmentError == "" {
		if handled, err := d.handleControlText(ctx, inbound, chatSession, externalID, retryID, text, receivedAt); handled {
			status := "processed"
			if err != nil {
				status = "failed"
			}
			if _, persistErr := receives.Advance(ctx, receive, status, "", ""); persistErr != nil {
				return fmt.Errorf("weixin receive state unavailable: %w", persistErr)
			}
			return err
		}
	}
	if inbound.AttachmentError != "" || text == "" && len(inbound.Attachments) > 0 {
		inboundMsg, err := d.handleAttachmentOnlyInbound(ctx, inbound, chatSession, externalID, retryID, receivedAt)
		if _, persistErr := receives.Advance(ctx, receive, inboundMsg.Status, inboundMsg.ID, ""); persistErr != nil {
			return fmt.Errorf("weixin receive state unavailable: %w", persistErr)
		}
		return err
	}
	inboundMsg, err := d.store.SaveExternalChatMessage(ctx, app.ExternalChatMessage{
		ID:                retryID,
		ChatSessionID:     chatSession.ID,
		BindingID:         inbound.Binding.ID,
		Direction:         "inbound",
		Role:              "user",
		ExternalMessageID: externalID,
		Content:           text,
		ContextToken:      inbound.ContextToken,
		Status:            "received",
		CreatedAt:         receivedAt,
	})
	if err != nil {
		return fmt.Errorf("persist weixin inbound message: %w", err)
	}
	processing := inboundMsg
	processing.Status = "processing"
	processing, err = d.store.SaveExternalChatMessage(ctx, processing)
	if err != nil {
		return fmt.Errorf("persist weixin processing message: %w", err)
	}
	receive, err = receives.Advance(ctx, receive, "routed", inboundMsg.ID, "")
	if err != nil {
		return fmt.Errorf("weixin receive state unavailable: %w", err)
	}
	recipient := d.replyRecipient(inbound)
	if _, err := notification.SendWeixinTyping(ctx, d.store, d.credentials, d.cfg,
		recipient,
		inbound.ContextToken,
		inbound.Binding.CredentialRef,
		inbound.Binding.BaseURL,
		notification.TypingStatusTyping,
	); err != nil {
		d.auditTypingFailure(ctx, chatSession, inbound, "start", err)
	}
	defer func() {
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		if _, err := notification.SendWeixinTyping(cleanupCtx, d.store, d.credentials, d.cfg,
			recipient,
			inbound.ContextToken,
			inbound.Binding.CredentialRef,
			inbound.Binding.BaseURL,
			notification.TypingStatusCancel,
		); err != nil {
			d.auditTypingFailure(ctx, chatSession, inbound, "cancel", err)
		}
	}()

	ingress := weixinIngress(inbound, chatSession, externalID)
	result, err := d.runtime.Handle(ctx, connectorruntime.AgentRequest{
		SessionID:   chatSession.LinkedSessionID,
		MessageID:   stableWeixinAgentID("message", inbound.Binding.ID, externalID),
		RunID:       stableWeixinAgentID("run", inbound.Binding.ID, externalID),
		Text:        text,
		Attachments: inbound.Attachments,
		Ingress:     &ingress,
	})
	if err != nil {
		processing.Status = "failed"
		processing.Error = err.Error()
		if _, persistErr := d.store.SaveExternalChatMessage(ctx, processing); persistErr != nil {
			return errors.Join(err, fmt.Errorf("persist weixin failed message: %w", persistErr))
		}
		if _, persistErr := receives.Advance(ctx, receive, "failed", inboundMsg.ID, ""); persistErr != nil {
			return fmt.Errorf("weixin receive state unavailable: %w", persistErr)
		}
		return err
	}
	processing.LinkedRunID = result.Run.ID
	var deliveryErr error
	if len(result.Approvals) > 0 {
		answer := weixinApprovalPrompt(result.Approvals[len(result.Approvals)-1])
		processing, deliveryErr = d.finishControlReply(ctx, inbound, chatSession, processing, answer, result.Run.ID, "processed")
	} else {
		processing, deliveryErr = d.finishWorkflowReply(ctx, processing, result, ingress)
	}
	if _, persistErr := receives.Advance(ctx, receive, processing.Status, inboundMsg.ID, result.Run.ID); persistErr != nil {
		return fmt.Errorf("weixin receive state unavailable: %w", persistErr)
	}
	return deliveryErr
}

// finishControlReply sends a control answer (approval prompt or confirmation,
// clear-conversation notice, attachment clarification) and applies the shared
// delivery bookkeeping to the inbound record, so a failed send is retried on
// the provider's redelivery — and nothing else is.
func (d *Dispatcher) finishControlReply(ctx context.Context, inbound InboundMessage, chatSession app.ExternalChatSession, record app.ExternalChatMessage, answer, runID, successStatus string) (app.ExternalChatMessage, error) {
	sendErr := d.sendControlResult(ctx, inbound, chatSession, answer, runID)
	if runID != "" {
		record.LinkedRunID = runID
	}
	kind := pendingReplyControlText
	if successStatus == "needs_user_instruction" {
		kind = pendingReplyAttachmentPrompt
	}
	record, persistErr := d.recordReplyOutcome(ctx, record, kind, answer, successStatus, sendErr)
	return record, errors.Join(sendErr, persistErr)
}

// finishWorkflowReply hands a produced workflow result to the delivery layer
// and applies the shared bookkeeping so a failed hand-off retries only the
// delivery step, never the workflow that produced it.
func (d *Dispatcher) finishWorkflowReply(ctx context.Context, record app.ExternalChatMessage, result agent.Result, ingress app.MessageIngressContext) (app.ExternalChatMessage, error) {
	workflowResult, err := connectorruntime.WorkflowResultFromAgentResult(result, ingress)
	if err != nil {
		// Nothing deliverable was produced; without a payload a retry falls
		// back to the full (idempotent) dispatch path.
		persisted, persistErr := d.recordReplyOutcome(ctx, record, "", "", "processed", err)
		return persisted, errors.Join(err, persistErr)
	}
	kind, payload := "", ""
	if raw, marshalErr := json.Marshal(workflowResult); marshalErr == nil {
		kind, payload = pendingReplyWorkflowResult, string(raw)
	}
	record.LinkedRunID = result.Run.ID
	deliveryErr := d.deliverWorkflowResult(ctx, workflowResult)
	record, persistErr := d.recordReplyOutcome(ctx, record, kind, payload, "processed", deliveryErr)
	return record, errors.Join(deliveryErr, persistErr)
}

// retryPendingReply re-sends a reply that a previous dispatch of the same
// message already produced. The linked run has finished and its side effects
// must not run twice, so only the provider hand-off is repeated.
func (d *Dispatcher) retryPendingReply(ctx context.Context, inbound InboundMessage, chatSession app.ExternalChatSession, msg app.ExternalChatMessage, receives messagecontrol.ReceiveLifecycle, receive app.MessageReceiveRecord) error {
	var deliveryErr error
	switch msg.PendingReplyKind {
	case pendingReplyWorkflowResult:
		var pending app.WorkflowResult
		if err := json.Unmarshal([]byte(msg.PendingReply), &pending); err != nil {
			deliveryErr = fmt.Errorf("persisted weixin reply payload is unreadable: %w", err)
		} else {
			deliveryErr = d.deliverWorkflowResult(ctx, pending)
		}
	default:
		deliveryErr = d.sendControlResult(ctx, inbound, chatSession, msg.PendingReply, msg.LinkedRunID)
	}
	msg, persistErr := d.recordReplyOutcome(ctx, msg, msg.PendingReplyKind, msg.PendingReply, retrySuccessStatus(msg.PendingReplyKind), deliveryErr)
	if persistErr != nil {
		return errors.Join(deliveryErr, persistErr)
	}
	if _, persistErr := receives.Advance(ctx, receive, msg.Status, msg.ID, msg.LinkedRunID); persistErr != nil {
		return fmt.Errorf("weixin receive state unavailable: %w", persistErr)
	}
	return deliveryErr
}

// retrySuccessStatus maps a pending reply kind to the record status after a
// successful delivery retry. Attachment prompts keep waiting for the user's
// instruction; every other reply completes the message.
func retrySuccessStatus(kind string) string {
	if kind == pendingReplyAttachmentPrompt {
		return "needs_user_instruction"
	}
	return "processed"
}

// recordReplyOutcome persists the delivery outcome of a produced reply on the
// inbound message record. Retryable failures keep the reply payload so the
// next redelivery retries only the provider send; blocked failures are
// terminal and record the reason.
func (d *Dispatcher) recordReplyOutcome(ctx context.Context, msg app.ExternalChatMessage, kind, payload, successStatus string, deliveryErr error) (app.ExternalChatMessage, error) {
	switch {
	case deliveryErr == nil:
		msg.Status = successStatus
		msg.Error = ""
		msg.PendingReplyKind, msg.PendingReply = "", ""
		msg.DispatchAttempts = 0
	case delivery.IsBlocked(deliveryErr):
		msg.Status = statusDeliveryBlocked
		msg.Error = deliveryErr.Error()
		msg.PendingReplyKind, msg.PendingReply = "", ""
	default:
		msg.Status = statusDeliveryFailed
		msg.Error = deliveryErr.Error()
		msg.PendingReplyKind, msg.PendingReply = kind, payload
	}
	return d.store.SaveExternalChatMessage(ctx, msg)
}

// handleControlText intercepts text-only messages that must not reach the
// agent: clear-conversation commands and replies to a pending approval.
func (d *Dispatcher) handleControlText(ctx context.Context, inbound InboundMessage, chatSession app.ExternalChatSession, externalID, retryID, text string, receivedAt time.Time) (bool, error) {
	if isClearConversationRequest(text) {
		return true, d.handleClearConversation(ctx, inbound, chatSession, externalID, retryID, text, receivedAt)
	}
	handled, err := d.handleApprovalReply(ctx, inbound, chatSession, externalID, retryID, text, receivedAt)
	return handled || err != nil, err
}

// handleAttachmentOnlyInbound asks for an instruction or a complete source
// instead of invoking the agent with missing attachment content.
func (d *Dispatcher) handleAttachmentOnlyInbound(ctx context.Context, inbound InboundMessage, chatSession app.ExternalChatSession, externalID, retryID string, receivedAt time.Time) (app.ExternalChatMessage, error) {
	inboundContent := pendingAttachmentContext(inbound.Attachments)
	answer := attachmentClarificationPrompt(inbound.Attachments)
	if inbound.AttachmentError != "" {
		inboundContent = firstNonEmpty(inbound.Text, "附件未能完整读取")
		answer = inbound.AttachmentError
	}
	inboundMsg, err := d.store.SaveExternalChatMessage(ctx, app.ExternalChatMessage{
		ID:                retryID,
		ChatSessionID:     chatSession.ID,
		BindingID:         inbound.Binding.ID,
		Direction:         "inbound",
		Role:              "user",
		ExternalMessageID: externalID,
		Content:           inboundContent,
		ContextToken:      inbound.ContextToken,
		Status:            "needs_user_instruction",
		CreatedAt:         receivedAt,
	})
	if err != nil {
		return app.ExternalChatMessage{}, fmt.Errorf("persist weixin attachment message: %w", err)
	}
	if _, err := d.store.AddMessage(ctx, app.Message{
		SessionID:        chatSession.LinkedSessionID,
		Role:             "user",
		Content:          inboundContent,
		Attachments:      inbound.Attachments,
		FilesUnavailable: inbound.AttachmentError != "",
		CreatedAt:        receivedAt,
	}); err != nil {
		return inboundMsg, fmt.Errorf("persist attachment-only conversation message: %w", err)
	}
	return d.finishControlReply(ctx, inbound, chatSession, inboundMsg, answer, "", "needs_user_instruction")
}

func (d *Dispatcher) handleClearConversation(ctx context.Context, inbound InboundMessage, chatSession app.ExternalChatSession, externalID, retryID, text string, receivedAt time.Time) error {
	oldSessionID := chatSession.LinkedSessionID
	inboundMsg, err := d.store.SaveExternalChatMessage(ctx, app.ExternalChatMessage{
		ID:                retryID,
		ChatSessionID:     chatSession.ID,
		BindingID:         inbound.Binding.ID,
		Direction:         "inbound",
		Role:              "user",
		ExternalMessageID: externalID,
		Content:           text,
		ContextToken:      inbound.ContextToken,
		Status:            "received",
		CreatedAt:         receivedAt,
	})
	if err != nil {
		return fmt.Errorf("persist weixin clear request: %w", err)
	}
	session, err := d.store.CreateSessionWithScope(ctx, "微信会话", chatSession.OwnerID, chatSession.WorkspaceRoot, "weixin", true)
	if err != nil {
		return err
	}
	chatSession.LinkedSessionID = session.ID
	chatSession.Status = "active"
	chatSession.AuthorizedOwnerID = inbound.Binding.OwnerID
	chatSession.AuthorizedActorID = inbound.Binding.ActorID
	if inbound.ContextToken != "" {
		chatSession.LastContextToken = inbound.ContextToken
	}
	chatSession, err = d.store.SaveExternalChatSession(ctx, chatSession)
	if err != nil {
		return fmt.Errorf("persist weixin chat session reset: %w", err)
	}
	recordAudit(ctx, d.store, app.AuditEvent{
		SessionID: session.ID,
		Actor:     "gateway",
		Type:      "weixin_chat.cleared",
		Summary:   "Weixin chat linked to a fresh Agent session",
		Fields: map[string]any{
			"binding_id":         inbound.Binding.ID,
			"chat_session_id":    chatSession.ID,
			"old_agent_session":  oldSessionID,
			"new_agent_session":  session.ID,
			"external_user_id":   chatSession.ExternalUserID,
			"old_context_hidden": true,
		},
	})
	answer := "对话已清空。后续消息会从新的上下文开始。"
	_, sendErr := d.finishControlReply(ctx, inbound, chatSession, inboundMsg, answer, "", "processed")
	return sendErr
}

func (d *Dispatcher) sendAssistantAnswer(ctx context.Context, inbound InboundMessage, answer, runID string) (notification.Result, error) {
	recipient := d.replyRecipient(inbound)
	if mediaPath, ok := singleMediaMarkdownPath(answer); ok {
		imagePath, ok, err := d.workspaceMediaPath(ctx, mediaPath, inbound)
		if err != nil {
			return notification.Result{}, err
		}
		if ok {
			return notification.SendWeixinImage(ctx, d.store, d.credentials, d.cfg,
				recipient,
				inbound.ContextToken,
				inbound.Binding.CredentialRef,
				inbound.Binding.BaseURL,
				imagePath,
				"",
				runID,
			)
		}
	}
	filePath, fileName, ok, err := d.workspaceFilePath(ctx, answer, inbound)
	if err != nil {
		return notification.Result{}, err
	}
	if ok {
		return notification.SendWeixinFile(ctx, d.store, d.credentials, d.cfg,
			recipient,
			inbound.ContextToken,
			inbound.Binding.CredentialRef,
			inbound.Binding.BaseURL,
			filePath,
			fileName,
			"",
			runID,
		)
	}
	return notification.SendWeixinText(ctx, d.store, d.credentials, d.cfg,
		recipient,
		inbound.ContextToken,
		inbound.Binding.CredentialRef,
		inbound.Binding.BaseURL,
		answer,
		runID,
	)
}

func isClearConversationRequest(text string) bool {
	value := strings.TrimSpace(strings.ToLower(text))
	value = strings.Trim(value, " \t\r\n。.!！,，")
	switch value {
	case "清空对话", "清空会话", "清除对话", "清除会话", "重置对话", "重置会话", "重新开始", "开始新对话", "新对话", "clear chat", "clear conversation", "reset chat", "reset conversation", "new chat":
		return true
	default:
		return false
	}
}

func (d *Dispatcher) deliverAgentResult(ctx context.Context, result agent.Result, ingress app.MessageIngressContext) error {
	workflowResult, err := connectorruntime.WorkflowResultFromAgentResult(result, ingress)
	if err != nil {
		return err
	}
	return d.deliverWorkflowResult(ctx, workflowResult)
}

func (d *Dispatcher) deliverWorkflowResult(ctx context.Context, result app.WorkflowResult) error {
	if d.results == nil {
		return errors.New("weixin workflow result delivery is unavailable")
	}
	_, err := d.results.DeliverWorkflowResult(ctx, result)
	return err
}

func (d *Dispatcher) sendControlResult(ctx context.Context, inbound InboundMessage, chatSession app.ExternalChatSession, answer, runID string) error {
	sendResult, sendErr := d.sendAssistantAnswer(ctx, inbound, answer, runID)
	outbound := app.ExternalChatMessage{
		ChatSessionID: chatSession.ID, BindingID: inbound.Binding.ID, Direction: "outbound", Role: "assistant",
		Content: answer, ContextToken: inbound.ContextToken, LinkedRunID: runID, Status: "sent",
	}
	if sendErr != nil {
		outbound.Status, outbound.Error = "failed", sendErr.Error()
	} else if sendResult.Status != "" {
		outbound.Status = sendResult.Status
	}
	_, persistErr := d.store.SaveExternalChatMessage(ctx, outbound)
	return errors.Join(sendErr, persistErr)
}

func weixinIngress(inbound InboundMessage, chatSession app.ExternalChatSession, nativeMessageID string) app.MessageIngressContext {
	ownerID := firstNonEmpty(chatSession.OwnerID, inbound.Binding.OwnerID, app.DefaultOwnerID)
	endpointID := app.EndpointID(chatSession.ID)
	return app.MessageIngressContext{
		Source: app.MessageSourceContext{
			Kind: app.MessageSourceThirdPartyDevice, Adapter: strings.ToLower(strings.TrimSpace(inbound.Binding.Channel)),
			EndpointID: endpointID, NativeMessageID: nativeMessageID, NativeThreadRef: inbound.ContextToken,
		},
		OwnerID: ownerID, Authorization: app.MessageAuthorization{PrincipalID: ownerID, Scope: app.EffectiveMessagingBindingScopes(inbound.Binding.Scopes)},
		ReturnRoute: app.ReturnRoute{Mode: app.ReturnToSource, SourceEndpointID: endpointID, SourceAdmitted: true},
	}
}

func stableWeixinAgentID(prefix, bindingID, externalID string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(bindingID) + "\x00" + strings.TrimSpace(externalID)))
	return prefix + "_wx_" + hex.EncodeToString(sum[:])[:32]
}

func attachmentClarificationPrompt(attachments []app.MessageAttachment) string {
	hasImage := false
	hasDocument := false
	hasOther := false
	for _, attachment := range attachments {
		switch {
		case isImageAttachment(attachment):
			hasImage = true
		case isDocumentAttachment(attachment):
			hasDocument = true
		default:
			hasOther = true
		}
	}
	switch {
	case hasDocument && !hasImage && !hasOther:
		return "我已收到文档。你想让我对它做什么？\n\n我可以帮你：总结内容、提取关键信息、按问题查找答案、检查风险点、修改 Word/Excel/PPT/PDF 并把新文件发回。"
	case hasImage && !hasDocument && !hasOther:
		return "我已收到图片。你想让我对它做什么？\n\n我可以帮你：描述图片内容、直接读出图片内原文、整理要点、生成说明，或按你的要求继续处理。"
	case hasDocument:
		return "我已收到附件。你想让我对它们做什么？\n\n我可以读取文档内容、查看图片、总结/提取/问答，也可以按要求修改文档并把新文件发回。"
	default:
		return "我已收到附件。你想让我对它们做什么？\n\n请直接回复你的要求，我会根据附件类型选择可用的读取、分析或处理工具。"
	}
}

func pendingAttachmentContext(attachments []app.MessageAttachment) string {
	lines := []string{"VX attachment received without user instruction. Ask the user what to do before processing; use these attachment paths if the next user message refers to this attachment:"}
	for _, attachment := range attachments {
		relPath := filepath.ToSlash(strings.TrimSpace(attachment.RelPath))
		if relPath == "" {
			continue
		}
		name := strings.TrimSpace(attachment.Name)
		if name == "" {
			name = filepath.Base(relPath)
		}
		fields := []string{
			"- name=" + name,
			"path=" + relPath,
		}
		if attachment.ContentType != "" {
			fields = append(fields, "content_type="+attachment.ContentType)
		}
		if attachment.Bytes > 0 {
			fields = append(fields, fmt.Sprintf("bytes=%d", attachment.Bytes))
		}
		lines = append(lines, strings.Join(fields, " "))
	}
	return strings.Join(lines, "\n")
}

func isImageAttachment(attachment app.MessageAttachment) bool {
	contentType := strings.ToLower(strings.TrimSpace(attachment.ContentType))
	if strings.HasPrefix(contentType, "image/") {
		return true
	}
	relPath := strings.ToLower(filepath.ToSlash(strings.TrimSpace(attachment.RelPath)))
	switch filepath.Ext(relPath) {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".bmp":
		return true
	default:
		return false
	}
}

func isDocumentAttachment(attachment app.MessageAttachment) bool {
	contentType := strings.ToLower(strings.TrimSpace(attachment.ContentType))
	if strings.Contains(contentType, "pdf") ||
		strings.Contains(contentType, "word") ||
		strings.Contains(contentType, "excel") ||
		strings.Contains(contentType, "powerpoint") ||
		strings.Contains(contentType, "spreadsheet") ||
		strings.Contains(contentType, "presentation") ||
		strings.HasPrefix(contentType, "text/") {
		return true
	}
	relPath := strings.ToLower(filepath.ToSlash(strings.TrimSpace(attachment.RelPath)))
	switch filepath.Ext(relPath) {
	case ".txt", ".md", ".csv", ".tsv", ".pdf", ".docx", ".xlsx", ".pptx":
		return true
	default:
		return false
	}
}

func (d *Dispatcher) replyRecipient(inbound InboundMessage) string {
	if from := strings.TrimSpace(inbound.FromUserID); from != "" {
		return from
	}
	return strings.TrimSpace(inbound.Binding.ExternalUserID)
}

func (d *Dispatcher) auditTypingFailure(ctx context.Context, chatSession app.ExternalChatSession, inbound InboundMessage, phase string, err error) {
	recordAudit(ctx, d.store, app.AuditEvent{
		SessionID: chatSession.LinkedSessionID,
		Actor:     "gateway",
		Type:      "weixin_chat.typing_failed",
		Summary:   "Weixin sendtyping failed; continuing message handling",
		Fields: map[string]any{
			"binding_id":      inbound.Binding.ID,
			"chat_session_id": chatSession.ID,
			"phase":           phase,
			"error":           err.Error(),
		},
	})
}

func (d *Dispatcher) ensureChatSession(ctx context.Context, inbound InboundMessage) (app.ExternalChatSession, error) {
	externalUserID := strings.TrimSpace(inbound.FromUserID)
	if externalUserID == "" {
		externalUserID = strings.TrimSpace(inbound.Binding.ExternalUserID)
	}
	profile, err := d.ensureOwnerProfile(ctx, inbound, externalUserID)
	if err != nil {
		return app.ExternalChatSession{}, err
	}
	ownerID := profile.ID
	workspaceRoot := strings.TrimSpace(profile.WorkspaceRoot)
	existing, ok, err := d.store.FindExternalChatSession(ctx, inbound.Binding.ID, externalUserID, "")
	if err != nil {
		return app.ExternalChatSession{}, err
	}
	if ok {
		changed := false
		if existing.OwnerID != ownerID && ownerID != "" {
			existing.OwnerID = ownerID
			changed = true
		}
		if existing.WorkspaceRoot != workspaceRoot && workspaceRoot != "" {
			existing.WorkspaceRoot = workspaceRoot
			changed = true
		}
		if inbound.ContextToken != "" && existing.LastContextToken != inbound.ContextToken {
			existing.LastContextToken = inbound.ContextToken
			changed = true
		}
		if inbound.ProviderCursor != "" && existing.ProviderCursor != inbound.ProviderCursor {
			existing.ProviderCursor = inbound.ProviderCursor
			changed = true
		}
		if existing.AuthorizedOwnerID != inbound.Binding.OwnerID || existing.AuthorizedActorID != inbound.Binding.ActorID {
			existing.AuthorizedOwnerID = inbound.Binding.OwnerID
			existing.AuthorizedActorID = inbound.Binding.ActorID
			changed = true
		}
		if changed {
			return d.store.SaveExternalChatSession(ctx, existing)
		}
		return existing, nil
	}
	session, err := d.store.CreateSessionWithScope(ctx, "微信会话", ownerID, workspaceRoot, "weixin", true)
	if err != nil {
		return app.ExternalChatSession{}, err
	}
	return d.store.SaveExternalChatSession(ctx, app.ExternalChatSession{
		OwnerID:           ownerID,
		AuthorizedOwnerID: inbound.Binding.OwnerID,
		AuthorizedActorID: inbound.Binding.ActorID,
		WorkspaceRoot:     workspaceRoot,
		BindingID:         inbound.Binding.ID,
		Channel:           "weixin",
		Provider:          inbound.Binding.Provider,
		ExternalUserID:    externalUserID,
		ExternalChatID:    externalUserID,
		DisplayName:       inbound.Binding.DisplayName,
		LinkedSessionID:   session.ID,
		Status:            "active",
		ProviderCursor:    inbound.ProviderCursor,
		LastContextToken:  inbound.ContextToken,
	})
}

func (d *Dispatcher) ensureOwnerProfile(ctx context.Context, inbound InboundMessage, externalUserID string) (app.OwnerProfile, error) {
	externalRef := weixinExternalRef(inbound.Binding.ID, externalUserID)
	ownerID := weixinOwnerID(inbound.Binding.ID, externalUserID)
	if profile, ok, err := d.store.GetOwnerProfileByID(ctx, ownerID); err != nil {
		return app.OwnerProfile{}, err
	} else if ok {
		if strings.TrimSpace(profile.WorkspaceRoot) == "" {
			profile.WorkspaceRoot = d.weixinWorkspaceRoot(profile.ID)
			candidate, err := d.store.SaveOwnerProfile(ctx, profile)
			return store.ReconcileOwnerProfileWrite(ctx, d.store, candidate, err)
		}
		return profile, nil
	}
	if profile, ok, err := d.store.FindOwnerProfileByExternalRef(ctx, "weixin", externalRef); err != nil {
		return app.OwnerProfile{}, err
	} else if ok {
		if strings.TrimSpace(profile.WorkspaceRoot) == "" {
			profile.WorkspaceRoot = d.weixinWorkspaceRoot(profile.ID)
			candidate, err := d.store.SaveOwnerProfile(ctx, profile)
			return store.ReconcileOwnerProfileWrite(ctx, d.store, candidate, err)
		}
		return profile, nil
	}
	displayName := strings.TrimSpace(inbound.Binding.DisplayName)
	if displayName == "" {
		displayName = "微信用户"
	}
	candidate, err := d.store.SaveOwnerProfile(ctx, app.OwnerProfile{
		ID:               ownerID,
		Source:           "weixin",
		ExternalRef:      externalRef,
		WorkspaceRoot:    d.weixinWorkspaceRoot(ownerID),
		DefaultChannel:   "weixin",
		DefaultBindingID: inbound.Binding.ID,
		DisplayName:      displayName,
		Preferences:      map[string]string{},
	})
	return store.ReconcileOwnerProfileWrite(ctx, d.store, candidate, err)
}

func weixinExternalRef(bindingID, externalUserID string) string {
	return strings.TrimSpace(bindingID) + ":" + strings.TrimSpace(externalUserID)
}

func weixinOwnerID(bindingID, externalUserID string) string {
	seed := strings.TrimSpace(bindingID) + "\x00" + strings.TrimSpace(externalUserID)
	sum := sha256.Sum256([]byte(seed))
	return "wx_" + hex.EncodeToString(sum[:])[:24]
}

func (d *Dispatcher) weixinWorkspaceRoot(ownerID string) string {
	base := strings.TrimSpace(d.workspaceBaseRoot)
	if base == "" || strings.TrimSpace(ownerID) == "" {
		return ""
	}
	root := filepath.Join(base, "users", ownerID)
	_ = os.MkdirAll(root, 0o755)
	return root
}

func stableInboundID(inbound InboundMessage) string {
	parts := []string{
		inbound.Binding.ID,
		strings.TrimSpace(inbound.FromUserID),
		strings.TrimSpace(inbound.ContextToken),
		strings.TrimSpace(inbound.Text),
	}
	for _, attachment := range inbound.Attachments {
		parts = append(parts,
			strings.TrimSpace(attachment.RelPath),
			strings.TrimSpace(attachment.SHA256),
			fmt.Sprint(attachment.Bytes),
		)
	}
	if !inbound.CreatedAt.IsZero() {
		parts = append(parts, inbound.CreatedAt.UTC().Format(time.RFC3339Nano))
	}
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return "wxin_" + hex.EncodeToString(sum[:])[:32]
}
