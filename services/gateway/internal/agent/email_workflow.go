package agent

import (
	"errors"
	"strings"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

type browserEmailProfile struct{}

func (browserEmailProfile) ID() app.WorkflowID           { return app.WorkflowBrowserEmail }
func (browserEmailProfile) Revision() int                { return 2 }
func (browserEmailProfile) Capability() app.CapabilityID { return app.CapabilityBrowserEmail }
func (browserEmailProfile) RoutingSemantics() workflowRoutingSemantics {
	return workflowRoutingSemantics{Variants: []workflowRoutingVariant{{
		Key: "send", ClarifyLabel: workflowClarifyLabel{ZH: "发送一封邮件", EN: "Send one email"},
		Route: workflowRouteTemplate{Operation: app.RouteOperationSend},
		EmbedTexts: []string{
			"用 Gmail 给 alice@example.com 发一封邮件", "通过 Outlook 发邮件给 Bob", "从 QQ 邮箱发送邮件", "Send an email with Gmail",
			"发封邮件给 li@example.cn，告诉他报告已经改好了", "给团队邮箱写封信，主题是周会取消", "帮我发个邮件通知房东下月初交租",
		},
		TreeDescription: "Send exactly one new plain-text email through the configured QQ Mail, Outlook, or Gmail browser account. Runtime picks the provider; the request supplies the recipient, an optional one-line subject, and the body.",
		HardNegatives: []string{
			"打开 QQ 邮箱网页", "给邮件添加附件", "回复这封邮件", "检查 Outlook 是否登录", "读一下新来的邮件",
		},
	}, {
		Key: "read", ClarifyLabel: workflowClarifyLabel{ZH: "读取一封邮件及附件", EN: "Read one email and its attachments"},
		Route: workflowRouteTemplate{Operation: app.RouteOperationRead},
		EmbedTexts: []string{
			"读取 Gmail 同步时间范围内的一封邮件", "读取 QQ 邮箱邮件并保存附件", "采集 Outlook 同步时间范围内的一封邮件", "Read one email from the current sync interval",
			"收一下最新同步到的那封邮件", "把刚同步的邮件和附件存到工作区", "看看邮箱里新来的一封信", "Capture a Gmail email from the current sync interval with its attachments",
		},
		TreeDescription: "Capture exactly one email from the current synchronization interval, with its attachments, from the configured QQ Mail, Outlook, or Gmail account into workspace files. Runtime picks the account and returns a capture receipt, not a summary. It does not search folders or reply.",
		HardNegatives:   []string{"发送邮件", "回复这封邮件", "批量读取全部邮件", "检查 Outlook 是否登录", "打开 QQ 邮箱网页"},
	}}}
}
func (browserEmailProfile) Finalization() workflowFinalizationMode {
	return workflowFinalizationGrounded
}

func (p browserEmailProfile) Resolve(route app.RouteDecision, sourceTurnID string) (app.IntentEnvelope, app.WorkflowPlan, error) {
	if route.Slots.Operation != app.RouteOperationSend && route.Slots.Operation != app.RouteOperationRead {
		return app.IntentEnvelope{}, app.WorkflowPlan{}, errors.New("browser.email only supports send and read")
	}
	reading := route.Slots.Operation == app.RouteOperationRead
	revisionFact := app.EmailRouteFactSendScriptRevision
	if reading {
		revisionFact = app.EmailRouteFactReadScriptRevision
	}
	for _, key := range []string{
		app.EmailRouteFactProvider, app.EmailRouteFactAccount, app.EmailRouteFactAccountHint,
		app.EmailRouteFactSettingVersion, app.EmailRouteFactBrowserCredentialGeneration, app.EmailRouteFactProbeRevision,
		revisionFact, app.EmailRouteFactValidatedAt, app.EmailRouteFactInvocationID,
	} {
		if strings.TrimSpace(route.Facts[key]) == "" {
			return app.IntentEnvelope{}, app.WorkflowPlan{}, errors.New("browser.email is missing fresh login admission")
		}
	}

	intent := singleObjectiveIntent(sourceTurnID, app.IntentDomainWeb, app.IntentOperationSend, app.TargetRef{Kind: app.TargetKindNone}, app.DataScopeLocal)
	intent.Objectives[0].Output = app.OutputKindMessage
	nodeID := app.WorkflowNodeID("email_send")
	bindings := []app.ArgumentBinding{
		{Capability: app.ToolCapabilityBrowserEmailSend, Argument: "provider", ResourceKind: "email_admission", Source: app.ArgumentBindingRouteFact, SourceKey: app.EmailRouteFactProvider},
		{Capability: app.ToolCapabilityBrowserEmailSend, Argument: "account", ResourceKind: "email_admission", Source: app.ArgumentBindingRouteFact, SourceKey: app.EmailRouteFactAccount},
		{Capability: app.ToolCapabilityBrowserEmailSend, Argument: "account_hint", ResourceKind: "email_admission", Source: app.ArgumentBindingRouteFact, SourceKey: app.EmailRouteFactAccountHint},
		{Capability: app.ToolCapabilityBrowserEmailSend, Argument: "setting_version", ResourceKind: "email_admission", Source: app.ArgumentBindingRouteFact, SourceKey: app.EmailRouteFactSettingVersion},
		{Capability: app.ToolCapabilityBrowserEmailSend, Argument: "browser_credential_generation", ResourceKind: "email_admission", Source: app.ArgumentBindingRouteFact, SourceKey: app.EmailRouteFactBrowserCredentialGeneration},
		{Capability: app.ToolCapabilityBrowserEmailSend, Argument: "probe_revision", ResourceKind: "email_admission", Source: app.ArgumentBindingRouteFact, SourceKey: app.EmailRouteFactProbeRevision},
		{Capability: app.ToolCapabilityBrowserEmailSend, Argument: "send_script_revision", ResourceKind: "email_admission", Source: app.ArgumentBindingRouteFact, SourceKey: app.EmailRouteFactSendScriptRevision},
		{Capability: app.ToolCapabilityBrowserEmailSend, Argument: "validated_at", ResourceKind: "email_admission", Source: app.ArgumentBindingRouteFact, SourceKey: app.EmailRouteFactValidatedAt},
		{Capability: app.ToolCapabilityBrowserEmailSend, Argument: "invocation_id", ResourceKind: "email_admission", Source: app.ArgumentBindingRouteFact, SourceKey: app.EmailRouteFactInvocationID},
	}
	capability, stage, risk := app.ToolCapabilityBrowserEmailSend, "send_email", app.RiskDangerous
	goal := "Send one exact approved plain-text email through the fresh Runtime-selected browser account"
	if reading {
		intent = singleObjectiveIntent(sourceTurnID, app.IntentDomainWeb, app.IntentOperationRead, app.TargetRef{Kind: app.TargetKindNone}, app.DataScopeLocal)
		intent.Objectives[0].Output = app.OutputKindMessage
		nodeID, capability, stage, risk = "email_read", app.ToolCapabilityBrowserEmailRead, "read_email", app.RiskRead
		goal = "Capture exactly one email from the current synchronization interval and its available attachments from the fresh Runtime-selected account into workspace source files. Return only the capture receipt; no model analysis or summary is implemented."
		for index := range bindings {
			bindings[index].Capability = capability
			if bindings[index].Argument == "send_script_revision" {
				bindings[index].Argument = "read_script_revision"
				bindings[index].SourceKey = revisionFact
			}
		}
	}
	return intent, app.WorkflowPlan{
		SchemaVersion: 1, ProfileID: p.ID(), ProfileRevision: p.Revision(), InitialNodeIDs: []app.WorkflowNodeID{nodeID},
		Completion: app.CompletionEvidence, ResultProjection: app.WorkflowResultOutputsOnly,
		Nodes: []app.WorkflowNode{{
			ID: nodeID, InitialStage: stage,
			Goal: app.NodeGoal{ObjectiveIDs: []string{"objective_1"}, Summary: goal, Completion: app.CompletionEvidence},
			InitialScope: app.CapabilityScope{Requirements: []app.CapabilityRequirement{{
				Name: capability, Qualifiers: map[string]string{app.CapabilityQualifierOperation: string(route.Slots.Operation)},
			}}},
			ArgumentBindings: bindings, AllowedRisks: []app.RiskLevel{risk}, MaxAttempts: 1,
		}},
	}, nil
}

func (browserEmailProfile) Prepare(*app.WorkflowState) (workflowPreparation, error) {
	return workflowPreparation{}, nil
}

func (browserEmailProfile) Assess(_ *app.WorkflowState, outcome app.ToolOutcome) app.NodeAssessment {
	assessment := baseNodeAssessment(outcome)
	if containsOutcomeSignal(outcome.Signals, app.OutcomeSignalEmailSent) {
		assessment.Status, assessment.ReasonCode = app.AssessmentComplete, "email_sent"
	} else if containsOutcomeSignal(outcome.Signals, app.OutcomeSignalEmailRead) {
		assessment.Status, assessment.ReasonCode = app.AssessmentComplete, "email_read"
	} else {
		assessment.Status, assessment.ReasonCode = app.AssessmentBlocked, "email_operation_failed"
	}
	return assessment
}

func (browserEmailProfile) StageContext(state *app.WorkflowState) workflowStageContext {
	if state != nil && state.Nodes["email_read"].Stage == "read_email" {
		stage := workflowStageContextForState(state, "email_read", "email_capture_receipt", "local", "", "Capture exactly one email from the current synchronization interval and its available attachments. Supply no model parameters and report only the capture receipt; model analysis is not implemented.")
		stage.EstimatedRisk = app.RiskRead
		return stage
	}
	stage := workflowStageContextForState(state, "email_send", "email_send_receipt", "local", "", "Dispatched by the browser.email send contract.")
	stage.EstimatedRisk = app.RiskDangerous
	return stage
}

func (browserEmailProfile) TransitionInstruction(app.ToolOutcome, app.NodeAssessment) string {
	return ""
}
