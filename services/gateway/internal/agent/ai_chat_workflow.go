package agent

import (
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/aichatexport"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolspec"
)

type aiChatProfile struct{ provider string }

func (p aiChatProfile) ID() app.WorkflowID           { return app.WorkflowID("ai_chat." + p.provider) }
func (p aiChatProfile) Capability() app.CapabilityID { return app.CapabilityID(p.ID()) }
func (aiChatProfile) Revision() int                  { return 1 }
func (aiChatProfile) Finalization() workflowprofile.FinalizationMode {
	return workflowprofile.FinalizationGrounded
}
func (p aiChatProfile) RoutingSemantics() workflowRoutingSemantics {
	name := p.provider
	return workflowRoutingSemantics{Variants: []workflowRoutingVariant{{
		Key: "read", ClarifyLabel: workflowClarifyLabel{ZH: "导出 " + name + " 的历史对话", EN: "Export the " + name + " conversation"},
		Route: workflowRouteTemplate{Operation: app.RouteOperationRead},
		EmbedTexts: []string{
			"导出 " + name + " 平台已有对话并保存到工作区", "导出 " + name + " 历史聊天的这条对话", "把我在 " + name + " 上的这段聊天备份下来",
			name + " 的这个对话链接，帮我存成原始 JSON", "把 " + name + " 里那条对话记录导出到本地",
			"Export this " + name + " conversation to workspace", "Save the raw JSON of my " + name + " chat from this link",
		},
		TreeDescription: "Export one existing " + name + " conversation through RevivalStack and save its original JSON in the workspace. It needs the conversation URL; ask for it when missing. It sends no prompt and writes no summary.",
		HardNegatives:   []string{"打开AI网站", "向AI提问", "总结这篇网页文章", "搜索最新消息", "和我聊聊AI", "登录AI平台", "检测平台登录状态"},
	}}}
}
func (p aiChatProfile) Resolve(route app.RouteDecision, turn string) (app.IntentEnvelope, app.WorkflowPlan, error) {
	if _, err := aichatexport.ConversationID(p.provider, route.Slots.TargetRef); err != nil {
		return app.IntentEnvelope{}, app.WorkflowPlan{}, err
	}
	intent := workflowprofile.SingleObjectiveIntent(turn, app.IntentDomainWeb, app.IntentOperationRead, app.TargetRef{Kind: app.TargetKindExplicitURL, Ref: route.Slots.TargetRef}, app.DataScopeLocal)
	return intent, app.WorkflowPlan{SchemaVersion: 1, ProfileID: p.ID(), ProfileRevision: p.Revision(), InitialNodeIDs: []app.WorkflowNodeID{"export"}, Completion: app.CompletionEvidence, ResultProjection: app.WorkflowResultOutputsOnly, Nodes: []app.WorkflowNode{{ID: "export", InitialStage: "capture", Goal: app.NodeGoal{ObjectiveIDs: []string{"objective_1"}, Summary: "Save original RevivalStack JSON and return its workspace receipt", Completion: app.CompletionEvidence}, InitialScope: app.CapabilityScope{Requirements: []app.CapabilityRequirement{{Name: toolspec.AIChatExport}}}, ArgumentBindings: []app.ArgumentBinding{{Capability: toolspec.AIChatExport, Argument: "url", ResourceKind: "url", Source: app.ArgumentBindingRouteSlot, SourceKey: "target_ref"}}, AllowedRisks: []app.RiskLevel{app.RiskDraft}, MaxAttempts: 1}}}, nil
}
func (aiChatProfile) Prepare(*app.WorkflowState) (workflowprofile.Preparation, error) {
	return workflowprofile.Preparation{}, nil
}
func (aiChatProfile) DirectStage(*app.WorkflowState) bool { return true }
func (aiChatProfile) AlwaysDirectWorkflowProfile()        {}
func (p aiChatProfile) DirectStageArguments(*app.WorkflowState) map[string]any {
	return map[string]any{"provider": p.provider}
}
func (aiChatProfile) Assess(_ *app.WorkflowState, out app.ToolOutcome) app.NodeAssessment {
	a := workflowprofile.BaseNodeAssessment(out)
	a.Status = app.AssessmentBlocked
	a.ReasonCode = "ai_chat_export_failed"
	if out.Status == app.ToolCallStatusCompleted && len(out.Refs) > 0 {
		a.Status = app.AssessmentComplete
		a.ReasonCode = "ai_chat_saved"
		a.SelectedRefs = out.Refs
	}
	return a
}
func (aiChatProfile) StageContext(s *app.WorkflowState) workflowprofile.StageContext {
	return workflowprofile.StageContextForState(s, "export", "ai_conversation", "private", "", "Save the original file and report its path and coverage. Do not summarize or create memories.")
}
func (aiChatProfile) TransitionInstruction(app.ToolOutcome, app.NodeAssessment) string {
	return "Report only the verified workspace receipt and coverage limitations."
}
