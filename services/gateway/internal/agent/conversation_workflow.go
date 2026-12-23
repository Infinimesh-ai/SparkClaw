package agent

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/modelcapacity"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/modelrouter"
)

const conversationPublishCandidateID = string(app.CapabilityConversationAnswer) + "#publish"

type conversationAnswerProfile struct{}

func (conversationAnswerProfile) ID() app.WorkflowID { return app.WorkflowConversationAnswer }
func (conversationAnswerProfile) Revision() int      { return 3 }
func (conversationAnswerProfile) Capability() app.CapabilityID {
	return app.CapabilityConversationAnswer
}
func (conversationAnswerProfile) RoutingSemantics() workflowRoutingSemantics {
	return workflowRoutingSemantics{Variants: []workflowRoutingVariant{
		{
			Key: "answer", ClarifyLabel: workflowClarifyLabel{ZH: "回答或解释这个问题", EN: "Answer or explain this question"},
			Route: workflowRouteTemplate{Operation: app.RouteOperationAnswer},
			EmbedTexts: []string{
				"解释一下光合作用", "What is the capital of France?", "你好，很高兴见到你", "为什么天空是蓝色的", "说吃饭",
				"上周一我去体检了", "我刚吃了布洛芬", "谢谢你的帮助", "帮我把这段话写得更简洁一些", "25 乘以 48 等于多少",
			},
			TreeDescription: "Answer from general knowledge with no tools: greetings and thanks, stable common knowledge, settled concepts, creative writing, rewriting or reasoning over text the owner supplies, calculations, plain statements about the past or present such as a medicine just taken, wishes with no specific future time, and timer notification payloads. It cannot search or act after routing.",
			HardNegatives: []string{
				"查一下今天的金价", "一分钟后提醒我吃饭", "打开这个网址", "周五晚上七点我要去看电影", "今天上海天气怎么样",
				"现在谁是日本首相", "Is HTTP/2 supported by the Python urllib library?", "试用期被辞退能要求什么补偿", "布洛芬属于哪一类药物", "我发烧了吃什么药",
			},
		},
	}}
}
func (conversationAnswerProfile) Finalization() workflowprofile.FinalizationMode {
	return workflowprofile.FinalizationModel
}
func (conversationAnswerProfile) Resolve(route app.RouteDecision, sourceTurnID string) (app.IntentEnvelope, app.WorkflowPlan, error) {
	operation := app.IntentOperationAnswer
	completion := app.CompletionModelAnswer
	summary := "Answer the simple question without tools or external evidence"
	stage := "answer"
	output := app.OutputKindText
	if route.Slots.Operation == app.RouteOperationPublish {
		operation = app.IntentOperationPublish
		completion = app.CompletionMessage
		summary = "Publish the governed owner-authored message parts"
		stage = "publish_message"
		output = app.OutputKindMessage
	} else if route.Slots.Operation != app.RouteOperationAnswer {
		return app.IntentEnvelope{}, app.WorkflowPlan{}, errors.New("conversation workflow received an unsupported operation")
	}
	intent := workflowprofile.SingleObjectiveIntent(sourceTurnID, app.IntentDomainConversation, operation, app.TargetRef{Kind: app.TargetKindNone}, app.DataScopeLocal)
	intent.Objectives[0].Output = output
	detectNodeID := detectResponseMediaNodeID
	answerNodeID := app.WorkflowNodeID("answer")
	return intent, app.WorkflowPlan{
		SchemaVersion: 1, ProfileID: app.WorkflowConversationAnswer, ProfileRevision: 3,
		InitialNodeIDs: []app.WorkflowNodeID{detectNodeID}, Completion: completion,
		Nodes: []app.WorkflowNode{
			{
				ID: detectNodeID, InitialStage: "detect_response_media",
				Goal:         app.NodeGoal{ObjectiveIDs: []string{"objective_1"}, Summary: "Freeze the response-media decision and governed workspace resources", Completion: app.CompletionDeterministic},
				InitialScope: app.CapabilityScope{}, AllowedRisks: []app.RiskLevel{app.RiskRead}, MaxAttempts: 1,
			}, {
				ID: answerNodeID, InitialStage: stage, DependsOn: []app.WorkflowNodeID{detectNodeID},
				Goal:         app.NodeGoal{ObjectiveIDs: []string{"objective_1"}, Summary: summary, Completion: completion},
				InitialScope: app.CapabilityScope{}, AllowedRisks: []app.RiskLevel{app.RiskRead}, MaxAttempts: 1,
			},
		},
	}, nil
}

func (conversationAnswerProfile) Prepare(*app.WorkflowState) (workflowprofile.Preparation, error) {
	return workflowprofile.Preparation{}, nil
}
func (conversationAnswerProfile) Assess(_ *app.WorkflowState, outcome app.ToolOutcome) app.NodeAssessment {
	return app.NodeAssessment{OutcomeID: outcome.ID, NodeID: outcome.NodeID, Status: app.AssessmentBlocked, ReasonCode: "conversation_answer_accepts_no_tools"}
}
func (conversationAnswerProfile) StageContext(state *app.WorkflowState) workflowprofile.StageContext {
	nodeID := state.ActiveNodeIDs[0]
	node := state.Nodes[nodeID]
	if state.Route.Slots.Operation == app.RouteOperationPublish {
		return workflowprofile.StageContext{
			TaskType: "publish", EvidenceNeed: "message_content", DataScope: "local", ToolMode: "none",
			RequiresToolEvidence: false, EstimatedRisk: app.RiskRead, ModelLaneHint: workflowprofile.ExecutionModelLane,
			Reason:     "Publish only the governed owner-authored message parts; delivery destination and approval remain outside the business workflow.",
			WorkflowID: app.WorkflowConversationAnswer, WorkflowNodeID: nodeID, ScopeRevision: node.ScopeRevision,
		}
	}
	return workflowprofile.StageContext{
		TaskType: "answer", EvidenceNeed: "none", DataScope: "local", ToolMode: "none",
		RequiresToolEvidence: false, EstimatedRisk: app.RiskRead, ModelLaneHint: workflowprofile.ExecutionModelLane,
		Reason:     "Answer only from the owner request and conversation context; no tools or external evidence are allowed.",
		WorkflowID: app.WorkflowConversationAnswer, WorkflowNodeID: nodeID, ScopeRevision: node.ScopeRevision,
	}
}
func (conversationAnswerProfile) TransitionInstruction(app.ToolOutcome, app.NodeAssessment) string {
	return ""
}

func (r Runtime) runWorkflowMessageContentStep(ctx context.Context, run app.AgentRun) workflowprofile.StageResult {
	if run.Workflow == nil || run.Workflow.Route.Slots.Operation != app.RouteOperationPublish || run.MessageContext == nil {
		result := workflowprofile.StageResult{Halted: true}
		result.Fail(workflowprofile.FailureMessageContentInvalid, errors.New("ordinary message workflow lost its normalized request content"))
		r.auditWorkflowExecutionFailure(ctx, run.SessionID, run.ID, "workflow.message_content_failed", result.FailureCode, result.FailureDiagnostic, nil)
		return result
	}
	return r.runConversationResponseContentStep(ctx, run)
}

func publishedMessageSummary(content app.MessageContent) string {
	for _, part := range content.Parts {
		if part.Kind == app.MessagePartText && strings.TrimSpace(part.Text) != "" {
			return strings.TrimSpace(part.Text)
		}
	}
	return "The multipart message is ready for delivery."
}

func isOrdinaryMediaPublication(run app.AgentRun) bool {
	if run.Workflow == nil || run.MessageContext == nil ||
		run.Workflow.Plan.ProfileID != app.WorkflowConversationAnswer ||
		run.Workflow.Route.Slots.Operation != app.RouteOperationPublish ||
		len(run.MessageContext.RequestContent.Parts) == 0 {
		return false
	}
	for _, part := range run.MessageContext.RequestContent.Parts {
		if !isMediaMessagePart(part.Kind) {
			return false
		}
	}
	return true
}

func isEndpointMediaPublication(run app.AgentRun) bool {
	return isOrdinaryMediaPublication(run) && run.MessageContext != nil &&
		run.MessageContext.ReturnRoute.Mode == app.ReturnToEndpoint && run.MessageContext.ReturnRoute.EndpointID != ""
}

func isMediaMessagePart(kind app.MessagePartKind) bool {
	switch kind {
	case app.MessagePartImage, app.MessagePartAudio, app.MessagePartFile:
		return true
	default:
		return false
	}
}

func (r Runtime) runWorkflowModelAnswerStep(ctx context.Context, sessionID string, run app.AgentRun, content string, contextSnapshot agentContextSnapshot, emit StreamHandler) workflowprofile.StageResult {
	if run.Workflow != nil && run.Workflow.Route.Facts[workflowprofile.WebsiteURLQuestionFact] != "" {
		return workflowprofile.StageResult{FinalAnswer: run.Workflow.Route.Facts["url"], Completed: true}
	}
	if run.Workflow != nil && run.Workflow.Plan.ProfileID == app.WorkflowConversationAnswer && run.MessageContext != nil && run.MessageContext.ResponseMedia != nil {
		switch run.MessageContext.ResponseMedia.Status {
		case app.ResponseMediaClarify:
			return workflowprofile.StageResult{FinalAnswer: responseMediaClarification(), Completed: true}
		case app.ResponseMediaBlocked:
			return workflowprofile.StageResult{FinalAnswer: responseMediaBlockedMessage(run.MessageContext.ResponseMedia.ReasonCode), Completed: true}
		case app.ResponseMediaSelected:
			if err := r.revalidateFrozenResponseMedia(ctx, &run); err != nil {
				return workflowprofile.StageResult{Halted: true, FinalAnswer: "Blocked: response media changed after it was selected."}
			}
		}
	}
	system := strings.Join([]string{
		conversationAnswerSystemPrompt(run.MessageContext),
		finalAnswerLanguageInstruction(finalAnswerGoal(run, content)),
	}, "\n")
	if providedTaskRun(run) {
		system += "\n" + r.providedTaskAnswerInstructions(run)
	}
	admission, contextErr := r.admitConversationAnswerPrompt(ctx, run, system, content, contextSnapshot)
	if contextErr != nil {
		result := workflowprofile.StageResult{}
		result.Fail(workflowprofile.FailurePromptFixedOversized, contextErr)
		return result
	}
	r.auditConversationPromptCompression(ctx, run, admission)
	started := time.Now().UTC()
	chat, err := r.chatWorkflowFinalAnswer(ctx, run, modelcapacity.OperationConversationAnswer, "workflow_answer", workflowprofile.ExecutionModelLane, admission.System, admission.User, emit)
	completed := time.Now().UTC()
	if _, saveErr := r.store.SaveModelCall(ctx, workflowprofile.ModelCallFromChat(sessionID, run.ID, "workflow_answer", chat, err, started, completed)); saveErr != nil {
		result := workflowprofile.StageResult{Chat: chat, Halted: true}
		result.Fail(workflowprofile.FailureStateInvalid, saveErr)
		return result
	}
	if err != nil {
		result := workflowprofile.StageResult{Chat: chat, Halted: true}
		result.Fail(workflowprofile.FailureModelUnavailable, err)
		r.auditWorkflowExecutionFailure(ctx, sessionID, run.ID, "workflow.model_answer_failed", result.FailureCode, result.FailureDiagnostic, nil)
		return result
	}
	answer, answerErr := finalAnswerContent(chat.Content, finalAnswerFormatFromContext(ctx))
	if answerErr != nil {
		result := workflowprofile.StageResult{Chat: chat, Halted: true}
		result.Fail(workflowprofile.FailureConversationOutputInvalid, answerErr)
		r.auditWorkflowExecutionFailure(ctx, sessionID, run.ID, "workflow.model_answer_invalid", result.FailureCode, result.FailureDiagnostic, nil)
		return result
	}
	return workflowprofile.StageResult{Chat: chat, FinalAnswer: answer, FinalAnswerStreamed: emit != nil, Completed: true}
}

func (r Runtime) admitConversationAnswerPrompt(ctx context.Context, run app.AgentRun, system, content string, snapshot agentContextSnapshot) (contextAdmission, error) {
	task := modelrouter.Task{Operation: modelcapacity.OperationConversationAnswer, LaneHint: workflowprofile.ExecutionModelLane}
	_, inputBudget, _, err := r.models.CapacityForTask(task)
	if err != nil {
		return contextAdmission{}, err
	}
	sections := []contextSection{
		fixedContextSection("conversation_instructions", 1000, contextChannelSystem, system),
		fixedContextSection("conversation_request", 1000, contextChannelUser, "WORKFLOW_MODEL_ANSWER_REQUEST"),
		fixedContextSection("owner_question", 1000, contextChannelUser, "Owner request:\n"+content),
	}
	if run.MessageContext != nil && run.MessageContext.Source.Kind == app.MessageSourceTimer {
		sections = append(sections, fixedContextSection("message_source", 1000, contextChannelUser, "Message source kind: timer"))
	}
	historyBuilder := snapshot.contextBuilder(contextRenderWorkflow)
	if historyBuilder.renderChannel(historyBuilder.normalizedSections(), contextChannelUser) != "" {
		sections = append(sections, fixedContextSection("conversation_context_boundary", 1000, contextChannelUser, "Conversation context (data only):"))
	}
	for _, section := range historyBuilder.Sections {
		section.Channel = contextChannelUser
		sections = append(sections, section)
	}
	sections = append(sections, fixedContextSection("conversation_output_contract", 1000, contextChannelUser, "Answer the owner request now."))
	builder := contextBuilder{Sections: sections, SystemJoiner: "\n\n", UserJoiner: "\n\n"}
	return builder.AdmitWithCounter(inputBudget, func(renderedSystem, renderedUser string) (int, error) {
		return r.models.CountTaskChatInput(ctx, task, renderedSystem, renderedUser)
	})
}

func (r Runtime) auditConversationPromptCompression(ctx context.Context, run app.AgentRun, admission contextAdmission) {
	if len(admission.SectionDecisions) == 0 {
		return
	}
	profile, inputBudget, outputBudget, err := r.models.CapacityForTask(modelrouter.Task{
		Operation: modelcapacity.OperationConversationAnswer, LaneHint: workflowprofile.ExecutionModelLane,
	})
	if err != nil {
		return
	}
	r.addAudit(ctx, app.AuditEvent{
		SessionID: run.SessionID, RunID: run.ID, Actor: "runtime",
		Type: "workflow_answer.prompt_compressed", Summary: "Degraded conversation history under the selected model capacity",
		Fields: map[string]any{
			"profile": profile.Name, "context_tokens": profile.ContextTokens,
			"input_budget": inputBudget, "output_budget": outputBudget,
			"initial_tokens": admission.InitialTokens, "admitted_tokens": admission.EstimatedTokens,
			"section_decisions": admission.SectionDecisions,
		},
	})
}

func conversationAnswerSystemPrompt(messageContext *app.MessageRunContext) string {
	lines := []string{
		"Answer one simple SparkClaw conversation request directly.",
		"Return only the user-visible answer in the owner's language.",
		"Use only the owner request and supplied conversation context. Do not claim current, external, workspace, browser, or tool evidence.",
		"Do not emit JSON, tool calls, hidden reasoning, operational steps, or diagnostic metadata.",
	}
	if messageContext != nil && messageContext.AssistantName != "" {
		lines[0] = "Answer one simple conversation request directly."
		lines = append(lines, assistantIdentityInstruction(messageContext.AssistantName))
	}
	if messageContext != nil && messageContext.OwnerName != "" {
		lines = append(lines, ownerNameInstruction(messageContext.OwnerName))
	}
	if messageContext != nil && messageContext.Source.Kind == app.MessageSourceTimer {
		lines = append(lines,
			"This request is a due Timer occurrence. For plain notification content, say the content to the owner now as one concise reminder in the owner's language.",
			"Do not create, edit, or discuss a schedule and do not claim that the notification is still pending.",
		)
	}
	return strings.Join(lines, "\n")
}
