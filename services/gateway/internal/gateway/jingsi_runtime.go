package gateway

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/approval"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/config"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/goal"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/jingsiruntime"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/jingsiscope"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/modelrouter"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/textlang"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub"
)

// jingSiRepository is what the executor reads and writes besides the Agent
// Runtime itself.
type jingSiRepository interface {
	store.SessionRepository
	approval.Repository
	ListMessages(context.Context, string) ([]app.Message, error)
	ListToolCalls(context.Context, string) ([]app.ToolCall, error)
	GetOwnerProfileByID(context.Context, string) (app.OwnerProfile, bool, error)
	SaveArtifactObject(context.Context, app.ArtifactObject) (app.ArtifactObject, error)
	FindArtifactObjectByURI(ctx context.Context, uri, sessionID, runID string) (app.ArtifactObject, bool, error)
}

type jingSiAgentExecutor struct {
	runtime    agent.Runtime
	repository jingSiRepository
	approvals  *approval.Service
	// defaultRoot is the workspace of an owner without one of their own.
	defaultRoot string
	// assistantName is what the assistant calls itself in JingSi's
	// executions; empty keeps SparkClaw.
	assistantName string
	// models writes the result cards.
	models modelrouter.Router
	// devices reaches the desktops' built-in browsers.
	devices *jingSiDeviceBrowsers
	// hostPages are the pages of this host's browser that executions use.
	hostPages *jingSiHostPages
}

var _ jingsiruntime.CardWriter = jingSiAgentExecutor{}

// NewJingSiRuntimeProvider builds the provider, or nil when it is disabled.
// approvals must be the service every other entry point shares.
func NewJingSiRuntimeProvider(cfg config.Config, runtime agent.Runtime, repository jingSiRepository, approvals *approval.Service) (*jingsiruntime.Provider, error) {
	if !cfg.JingSiRuntime.Enabled {
		return nil, nil
	}
	if repository == nil {
		return nil, fmt.Errorf("JingSi Runtime repository is required")
	}
	if approvals == nil {
		approvals = approval.NewService(repository, runtime)
	}
	return jingsiruntime.New(jingsiruntime.Config{
		StateDir: cfg.JingSiRuntime.StateDir, BearerToken: cfg.JingSiRuntime.BearerToken,
		CallerID: "jingsi-service-v1", MaxConcurrent: cfg.JingSiRuntime.MaxConcurrent,
		Retention: time.Duration(cfg.JingSiRuntime.RetentionDays) * 24 * time.Hour,
	}, jingSiAgentExecutor{
		runtime: runtime, repository: repository, approvals: approvals, defaultRoot: cfg.Workspaces.DefaultRoot,
		assistantName: cfg.JingSiRuntime.AssistantName, models: modelrouter.New(cfg),
		devices: &jingSiDeviceBrowsers{}, hostPages: newJingSiHostPages(),
	})
}

func (e jingSiAgentExecutor) Execute(ctx context.Context, input jingsiruntime.ExecutionInput) (jingsiruntime.ExecutionOutput, error) {
	host := e.hostBrowser(input)
	if host != nil {
		e.runtime = e.runtime.WithBrowser(host)
	}
	output, err := e.execute(ctx, input)
	return e.settleHostBrowser(ctx, host, input, output, err), err
}

func (e jingSiAgentExecutor) execute(ctx context.Context, input jingsiruntime.ExecutionInput) (jingsiruntime.ExecutionOutput, error) {
	authorizedContext := ""
	if input.Memory != nil {
		authorizedContext = input.Memory.Summary
	}
	background := jingsiruntime.ContextPackage{}
	if input.Context != nil {
		background = *input.Context
	}
	// The run records the exposure rule it was admitted under; JingSi's grant
	// is projected exactly as received and never widened.
	grant := jingSiGrant(input)
	scopes := grant.Scopes()
	if input.GoalRun != nil && input.GoalRun.Operation == goal.OperationNote {
		return e.takeGoalNotes(ctx, input, background)
	}
	attachments, workspaceRoot, err := e.resolveAttachments(ctx, background.Attachments)
	if err != nil {
		if errors.Is(err, errJingSiAttachment) {
			return jingsiruntime.ExecutionOutput{
				State: "failed", SummaryCode: "attachment_unavailable",
				Summary: jingSiText(input.Goal, "附件不可用，任务未执行。", "An attachment is unavailable, so the task did not run."),
			}, nil
		}
		return jingsiruntime.ExecutionOutput{}, err
	}
	sessionID := ""
	if run, found, err := e.repository.GetRun(ctx, input.ExecutionID); err != nil {
		return jingsiruntime.ExecutionOutput{}, err
	} else if found {
		sessionID = run.SessionID
		if input.GoalRun != nil {
			// What the interrupted round had changed went with its process.
			return jingsiruntime.ExecutionOutput{
				State: "failed", SummaryCode: "goal_run_interrupted",
				Summary: jingSiText(input.Goal, "这一轮被中断，没有结果。", "This round was interrupted and has no result."),
			}, nil
		}
	}
	if sessionID == "" {
		session, err := e.repository.CreateSessionWithScope(
			ctx, "JingSi task "+input.Authorization.TaskID, app.DefaultOwnerID, workspaceRoot, jingsiscope.AdapterID, true,
		)
		if err != nil {
			return jingsiruntime.ExecutionOutput{}, err
		}
		sessionID = session.ID
	}
	var round *jingSiGoalRound
	if input.GoalRun != nil {
		if round, err = e.newGoalRound(ctx, input, sessionID); err != nil {
			return jingsiruntime.ExecutionOutput{}, err
		}
		e.runtime = e.runtime.WithGoals(round)
		ctx = agent.WithGoalAction(ctx, round.action())
	}
	var device *jingSiDeviceBrowser
	if input.Placement.Desktop() {
		device = e.devices.open(*input.Placement, jingSiDeviceTask{id: input.Placement.TaskRef})
		e.runtime = e.runtime.WithBrowser(device)
	}
	ctx, emit := jingSiStream(ctx, input.Emit)
	result, err := e.runtime.HandleMessageStreamWithIngressAndContext(
		ctx,
		sessionID,
		input.ExecutionID+":message",
		input.ExecutionID,
		input.Goal,
		attachments,
		app.MessageIngressContext{
			Source: app.MessageSourceContext{
				Kind: app.MessageSourceThirdPartyDevice, Adapter: jingsiscope.AdapterID,
				NativeMessageID: input.ExecutionID, NativeThreadRef: background.SessionRef,
			},
			OwnerID: app.DefaultOwnerID,
			Authorization: app.MessageAuthorization{
				PrincipalID: "jingsi:" + input.Authorization.SpaceID + ":" + input.Authorization.TaskID,
				Scope:       scopes,
			},
			ReturnRoute:          app.ReturnRoute{Mode: app.ReturnNowhere},
			ClientTimezone:       background.ClientTimezone,
			ProvidedConversation: providedConversation(background.RecentMessages),
			AssistantName:        e.assistantName,
		},
		authorizedContext,
		emit,
	)
	if err != nil {
		return jingSiOutput(input, result.Run, result.Message), err
	}
	output, err := e.output(ctx, input, result.Run, result.Message)
	output = device.settle(input, output)
	if err == nil && round != nil {
		output.GoalRun, err = round.output()
	}
	return output, err
}

func providedConversation(messages []jingsiruntime.ContextMessage) []app.ProvidedMessage {
	if len(messages) == 0 {
		return nil
	}
	provided := make([]app.ProvidedMessage, 0, len(messages))
	for _, message := range messages {
		provided = append(provided, app.ProvidedMessage{Role: message.Role, Content: message.Content, At: message.At})
	}
	return provided
}

// jingSiStream routes the run's answer text and tool activity to emit, for
// the first run and for one resumed after an approval alike.
func jingSiStream(ctx context.Context, emit func(jingsiruntime.StreamUpdate)) (context.Context, agent.StreamHandler) {
	if emit == nil {
		return ctx, nil
	}
	handler := agent.StreamHandler(func(event agent.StreamEvent) error {
		if event.Type == "text_delta" {
			emit(jingsiruntime.StreamUpdate{Text: event.Text})
		}
		return nil
	})
	ctx = agent.WithFinalAnswerStart(ctx, func() { emit(jingsiruntime.StreamUpdate{Reset: true}) })
	ctx = agent.WithToolActivity(ctx, func(tool string, activity agent.ToolActivity) {
		emit(jingsiruntime.StreamUpdate{ToolName: tool, ToolStatus: string(activity)})
	})
	return agent.WithResumeStream(ctx, handler), handler
}

func jingSiOutput(input jingsiruntime.ExecutionInput, run app.AgentRun, message app.Message) jingsiruntime.ExecutionOutput {
	summary := strings.TrimSpace(message.Content)
	if summary == "" {
		summary = strings.TrimSpace(run.Summary)
	}
	return jingsiruntime.ExecutionOutput{
		State: mapAgentState(run.State), Summary: summary,
		ArtifactRefs: jingSiArtifactRefs(input.ExecutionID, message.Attachments),
		TraceRef:     jingsiruntime.OpaqueRef{ID: "trace:" + input.ExecutionID, Version: "v1"},
	}
}

// output projects a run and, for a caller that resolves approvals, what the
// run waits for.
func (e jingSiAgentExecutor) output(ctx context.Context, input jingsiruntime.ExecutionInput, run app.AgentRun, message app.Message) (jingsiruntime.ExecutionOutput, error) {
	output := jingSiOutput(input, run, message)
	if output.State == "failed" {
		output.SummaryCode = agent.ToolFailureReason(run)
		if run.MessageContext != nil && run.MessageContext.Route.Reason == agent.ReasonExternalDeliveryUnsupported {
			output.SummaryCode = agent.ReasonExternalDeliveryUnsupported
		}
	}
	if !input.Interactive || output.State != "approval_required" {
		return output, nil
	}
	pending, err := e.repository.ListApprovals(ctx, app.ApprovalStatusPending)
	if err != nil {
		return jingsiruntime.ExecutionOutput{}, err
	}
	for _, item := range pending {
		if item.RunID != input.ExecutionID {
			continue
		}
		if agent.ExternalSendApproval(item) {
			// JingSi delivers results itself; SparkClaw never sends one.
			output.State, output.SummaryCode, output.Approvals = "failed", "external_delivery_unsupported", nil
			output.Summary = jingSiText(input.Goal, "此任务不能由执行端直接对外发送。", "This task cannot send its result to an external recipient.")
			return output, nil
		}
		if agent.BrowserHandoffApproval(item) && (!input.BrowserHandoffs || input.GoalRun != nil) {
			// A caller from before browser_placement does not know the to-do, and
			// nobody watches a round of a goal, so it fails as before.
			continue
		}
		output.Approvals = append(output.Approvals, jingSiApproval(item))
	}
	return output, nil
}

// jingSiApproval projects an approval. Detail follows the stored approval's
// field names but omits SparkClaw's session, run, tool-call and policy keys,
// sealed arguments and absolute paths.
func jingSiApproval(item app.Approval) jingsiruntime.Approval {
	out := jingsiruntime.Approval{
		ID: item.ID, Title: item.Summary, Summary: item.Reason, Risk: string(item.Risk), Status: string(item.Status),
		ToolName: item.Tool, CreatedAt: item.CreatedAt.UTC(),
	}
	if out.Title == "" {
		out.Title = item.Tool
	}
	resources := make([]string, 0, len(item.Resources))
	for _, resource := range item.Resources {
		if !filepath.IsAbs(resource) {
			resources = append(resources, resource)
		}
	}
	// Keys with a leading underscore are SparkClaw's own annotations.
	arguments := toolhub.PPTXPublicArguments(item.Arguments)
	for key := range arguments {
		if strings.HasPrefix(key, "_") {
			delete(arguments, key)
		}
	}
	detail := map[string]any{
		"id": item.ID, "tool": item.Tool, "risk": item.Risk, "status": item.Status, "summary": item.Summary, "reason": item.Reason,
		"resources": resources, "arguments": arguments,
		"arguments_immutable": item.ArgumentsImmutable, "created_at": item.CreatedAt.UTC(),
	}
	if presentation := browserHandoffApprovalPresentation(item); presentation != nil {
		out.Kind = jingsiruntime.ApprovalKindBrowserHandoff
		detail["presentation"] = map[string]any{"kind": presentation.Kind}
	}
	if item.InputForm != nil {
		detail["input_form"], detail["input_form_digest"] = item.InputForm, item.InputFormDigest
	}
	if raw, err := json.Marshal(detail); err != nil {
		out.DetailTruncated = true
	} else {
		out.Detail = raw
	}
	return out
}

// ResolveExecutionApproval applies one decision through the shared approval service.
// A decision that is already recorded (the process stopped after recording
// it) is never executed again; the run is projected as it stands.
func (e jingSiAgentExecutor) ResolveExecutionApproval(ctx context.Context, input jingsiruntime.ExecutionInput, decision jingsiruntime.ApprovalDecision) (jingsiruntime.ExecutionOutput, error) {
	host := e.hostBrowser(input)
	if host != nil {
		ctx = agent.WithDeviceBrowser(ctx, host)
	}
	output, err := e.resolveApproval(ctx, input, decision)
	return e.settleHostBrowser(ctx, host, input, output, err), err
}

func (e jingSiAgentExecutor) resolveApproval(ctx context.Context, input jingsiruntime.ExecutionInput, decision jingsiruntime.ApprovalDecision) (jingsiruntime.ExecutionOutput, error) {
	request := approval.Decision{
		ApprovalID: decision.ApprovalID, Status: app.ApprovalStatusRejected,
		CanSubmitInputs: true, RejectReason: "owner rejected approval",
	}
	if decision.Approve {
		request.Status = app.ApprovalStatusApproved
	}
	if len(decision.Inputs) > 0 {
		request.InputDecodeErr = json.Unmarshal(decision.Inputs, &request.Input)
	}
	owned := func(item app.Approval) bool { return item.RunID == input.ExecutionID }
	var device *jingSiDeviceBrowser
	if input.Placement.Desktop() && decision.Approve {
		task, err := e.deviceTask(ctx, input, decision.ApprovalID)
		if err != nil {
			return jingsiruntime.ExecutionOutput{}, err
		}
		device = e.devices.open(*input.Placement, task)
		if !device.available() {
			// The desktop left while the task waited. Nothing the owner
			// approved is done, here or in another browser.
			request.Status, request.RejectReason = app.ApprovalStatusRejected, jingsiruntime.SummaryDeviceBrowserUnavailable
			if _, err := e.approvals.Decide(ctx, request, owned); err != nil && !errors.Is(err, approval.ErrAlreadyResolved) {
				return jingsiruntime.ExecutionOutput{}, err
			}
			return jingSiDeviceUnavailable(input), nil
		}
		ctx = agent.WithDeviceBrowser(ctx, device)
	}
	ctx, _ = jingSiStream(ctx, input.Emit)
	outcome, err := e.approvals.Decide(ctx, request, owned)
	var invalid *approval.InvalidInputError
	refused := errors.As(err, &invalid) || errors.Is(err, approval.ErrInputChanged) || errors.Is(err, approval.ErrInputRequired)
	if err != nil && !refused && !errors.Is(err, approval.ErrAlreadyResolved) {
		return jingsiruntime.ExecutionOutput{}, err
	}
	if outcome.Approval.Status == app.ApprovalStatusRejected && agent.BrowserHandoffApproval(outcome.Approval) {
		// 取消 on a browser step ends the task as the owner's own cancel.
		return jingsiruntime.ExecutionOutput{
			State: "canceled", TraceRef: jingsiruntime.OpaqueRef{ID: "trace:" + input.ExecutionID, Version: "v1"},
		}, nil
	}
	if outcome.Approval.Status == app.ApprovalStatusRejected {
		return jingsiruntime.ExecutionOutput{
			State: "failed", SummaryCode: "approval_rejected",
			Summary:  jingSiText(input.Goal, "操作未获批准，任务已停止。", "The action was not approved, so the task stopped."),
			TraceRef: jingsiruntime.OpaqueRef{ID: "trace:" + input.ExecutionID, Version: "v1"},
		}, nil
	}
	if outcome.Continuation != nil && outcome.Continuation.Resumed {
		output, err := e.output(ctx, input, outcome.Continuation.Result.Run, outcome.Continuation.Result.Message)
		return device.settle(input, output), err
	}
	run, found, err := e.repository.GetRun(ctx, input.ExecutionID)
	if err != nil {
		return jingsiruntime.ExecutionOutput{}, err
	}
	if !found {
		return jingsiruntime.ExecutionOutput{}, errors.New("approved run is unavailable")
	}
	message, err := e.assistantMessage(ctx, run)
	if err != nil {
		return jingsiruntime.ExecutionOutput{}, err
	}
	output, err := e.output(ctx, input, run, message)
	if err != nil {
		return jingsiruntime.ExecutionOutput{}, err
	}
	switch {
	case refused:
		output.SummaryCode = "approval_inputs_invalid"
	case output.State == "approval_required" && len(output.Approvals) == 0:
		// The process stopped between recording the decision and finishing
		// the action, so whether it took effect is unknown.
		output.SummaryCode = "approval_interrupted"
	}
	return device.settle(input, output), nil
}

func (e jingSiAgentExecutor) assistantMessage(ctx context.Context, run app.AgentRun) (app.Message, error) {
	messages, err := e.repository.ListMessages(ctx, run.SessionID)
	if err != nil {
		return app.Message{}, err
	}
	for index := len(messages) - 1; index >= 0; index-- {
		if messages[index].RunID == run.ID && messages[index].Role == "assistant" {
			return messages[index], nil
		}
	}
	return app.Message{}, nil
}

func (e jingSiAgentExecutor) DiscardExecution(ctx context.Context, executionID string) error {
	e.hostPages.closeExecution(ctx, e.runtime.Browser(), executionID)
	return e.runtime.DiscardProvidedTask(ctx, executionID)
}

// CleanupExecution deletes the hidden session of an execution with its
// messages, runs and tool records.
func (e jingSiAgentExecutor) CleanupExecution(ctx context.Context, executionID string) error {
	run, found, err := e.repository.GetRun(ctx, executionID)
	if err != nil || !found {
		return err
	}
	session, found, err := e.repository.GetSession(ctx, run.SessionID)
	if err != nil || !found {
		return err
	}
	if !session.Hidden || session.Source != jingsiscope.AdapterID {
		return nil
	}
	_, err = e.repository.DeleteSession(ctx, session.ID)
	return err
}

var errJingSiAttachment = errors.New("context attachment is unavailable")

// resolveAttachments maps object references to registered uploads and returns
// the one workspace they live in. A task runs in a single workspace, so
// attachments from different ones are refused.
func (e jingSiAgentExecutor) resolveAttachments(ctx context.Context, refs []jingsiruntime.ContextAttachment) ([]agent.MessageAttachment, string, error) {
	var attachments []agent.MessageAttachment
	workspaceRoot := ""
	for _, ref := range refs {
		sessionID, relPath, ok := decodeLinkObjectID(ref.ObjectRef)
		if !ok {
			return nil, "", errJingSiAttachment
		}
		root := ""
		if sessionID != "" {
			session, found, err := e.repository.GetSession(ctx, sessionID)
			if err != nil {
				return nil, "", err
			}
			if !found || session.OwnerID != app.DefaultOwnerID {
				return nil, "", errJingSiAttachment
			}
			root = strings.TrimSpace(session.WorkspaceRoot)
		}
		if root == "" {
			root = ownerWorkspaceRoot(ctx, e.repository, app.DefaultOwnerID, e.defaultRoot)
		}
		clean, path, size, ok := workspaceObjectFile(root, relPath)
		if root == "" || !ok || workspaceRoot != "" && workspaceRoot != root {
			return nil, "", errJingSiAttachment
		}
		workspaceRoot = root
		uri := "workspace://" + filepath.ToSlash(clean)
		object, found, err := e.repository.FindArtifactObjectByURI(ctx, uri, sessionID, "")
		if err != nil {
			return nil, "", err
		}
		if !found || object.SessionID != sessionID {
			return nil, "", errJingSiAttachment
		}
		sum, err := fileSHA256(path)
		if err != nil {
			return nil, "", errJingSiAttachment
		}
		contentType := object.ContentType
		if contentType == "" {
			contentType = ref.MediaType
		}
		attachments = append(attachments, agent.MessageAttachment{
			ArtifactID: object.ID, Name: filepath.Base(clean), RelPath: filepath.ToSlash(clean), URI: uri,
			ContentType: contentType, Bytes: int(size), SHA256: sum,
		})
	}
	return attachments, workspaceRoot, nil
}

// jingSiText picks the language of a fixed sentence from the goal.
func jingSiText(goal, chinese, english string) string {
	if textlang.IsChinese(goal) {
		return chinese
	}
	return english
}

// jingSiArtifactRefs projects the attachments the run delivered with its
// assistant message into opaque versioned references. The id is a digest of
// the execution and the artifact object identity, so a replay or a restart
// re-entry yields the same reference while no store id, path or URI crosses
// the surface. Attachments without a registered artifact object have no
// stable identity and are not projected.
func jingSiArtifactRefs(executionID string, attachments []app.MessageAttachment) []jingsiruntime.ArtifactRef {
	refs := make([]jingsiruntime.ArtifactRef, 0, len(attachments))
	seen := map[string]bool{}
	for _, attachment := range attachments {
		objectID := strings.TrimSpace(attachment.ArtifactID)
		if objectID == "" || seen[objectID] {
			continue
		}
		seen[objectID] = true
		sum := sha256.Sum256([]byte(executionID + "\x00" + objectID))
		refs = append(refs, jingsiruntime.ArtifactRef{
			ID: "artifact:" + hex.EncodeToString(sum[:16]), Version: "v1",
			Kind: jingSiArtifactKind(attachment.ContentType), MediaType: strings.TrimSpace(attachment.ContentType),
		})
	}
	return refs
}

func jingSiArtifactKind(contentType string) string {
	switch {
	case strings.HasPrefix(contentType, "image/"):
		return "image"
	case strings.HasPrefix(contentType, "audio/"):
		return "audio"
	default:
		return "file"
	}
}

// jingSiGrant projects the verified authorization envelope and the tool-call
// budget into the typed grant the Agent Runtime consumes. The provider
// validated the envelope before Execute is called; nothing here may widen it.
// max_output_bytes stays with the provider, which bounds the result summary.
func jingSiGrant(input jingsiruntime.ExecutionInput) jingsiscope.Grant {
	return jingsiscope.Grant{
		Tools:          append([]string(nil), input.Authorization.ToolScope...),
		ApprovalPolicy: input.Authorization.ApprovalPolicy,
		MaxToolCalls:   input.Budget.MaxToolCalls,
		DataScope:      append([]string(nil), input.Authorization.DataScope...),
		NetworkScope:   append([]string(nil), input.Authorization.NetworkScope...),
		Purpose:        input.Authorization.Purpose.Name,
		GrantID:        input.Authorization.Grant.ID,
		GrantVersion:   input.Authorization.Grant.Version,
	}
}

func mapAgentState(value string) string {
	switch value {
	case "completed":
		return "succeeded"
	case "approval_pending", "browser_login_blocked":
		return "approval_required"
	case "cancelled":
		return "canceled"
	case "clarification_required":
		// The provider reports it as failed to a caller that did not
		// negotiate clarification.
		return "clarification_required"
	case "failed", "blocked":
		return "failed"
	default:
		return "failed"
	}
}
