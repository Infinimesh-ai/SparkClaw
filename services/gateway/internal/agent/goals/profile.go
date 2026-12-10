package goals

import (
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/goal"
)

type Profile struct{}

func (Profile) ID() app.WorkflowID           { return app.WorkflowGoalManage }
func (Profile) Revision() int                { return 1 }
func (Profile) Capability() app.CapabilityID { return app.CapabilityGoalManage }
func (Profile) Finalization() workflowFinalizationMode {
	return workflowFinalizationModel
}
func (Profile) Prepare(*app.WorkflowState) (workflowPreparation, error) {
	return workflowPreparation{}, nil
}
func (Profile) TransitionInstruction(app.ToolOutcome, app.NodeAssessment) string { return "" }
func (Profile) StageContext(s *app.WorkflowState) workflowStageContext {
	return workflowStageContextForState(s, "goal", "records", "local", "", "Use only the bound goal document.")
}
func (Profile) Assess(_ *app.WorkflowState, o app.ToolOutcome) app.NodeAssessment {
	return terminalGenericAssessment(o, "goal_updated", "goal_update_failed")
}

func goalVariant(key, zh, en string, op app.RouteOperation, description string, examples, negatives []string) workflowRoutingVariant {
	return workflowRoutingVariant{Key: key, ClarifyLabel: workflowClarifyLabel{ZH: zh, EN: en}, Route: workflowRouteTemplate{Operation: op}, TreeDescription: description, EmbedTexts: examples, HardNegatives: negatives}
}

// RoutingSemantics is used only for main-chat intent routing; the 目标 tab
// and daily checks bind a GoalAction and never route.
func (Profile) RoutingSemantics() workflowRoutingSemantics {
	return workflowRoutingSemantics{Variants: []workflowRoutingVariant{
		goalVariant("create", "新建一个长期目标", "Create a long-running goal", app.RouteOperationCreate,
			"The owner asks to set up a new long-running goal that SparkClaw follows every day: tracking stocks, news, prices or tickets, or a personal plan such as running, saving or losing weight.",
			[]string{"帮我建个目标，每天跟踪 AI 新闻", "以后每天提醒我记账，帮我盯着", "帮我建一个每周跑 3 次的目标", "新建目标：每天收盘后汇总大盘", "帮我长期关注黄金价格", "Set up a goal to track AI news every day", "建个目标帮我三个月减重 5 公斤"},
			[]string{"提醒我明天 9 点开会", "一分钟后提醒我吃饭", "今天的 AI 新闻有哪些", "黄金现在多少钱", "每天早上八点提醒我喝水"}),
		goalVariant("view", "查看目标进展", "Check a goal's progress", app.RouteOperationRead,
			"The owner asks how one of their existing goals is going, or what its latest check found, without changing it.",
			[]string{"我的跑步目标怎么样了", "股票那个目标最近有什么", "减重目标进展如何", "AI 新闻目标今天说了什么", "How is my running goal going?", "存钱计划完成多少了"},
			[]string{"今天股市怎么样", "跑步有什么好处", "查看我的定时任务", "我的药箱里有什么"}),
		goalVariant("edit", "修改目标设置", "Change a goal's settings", app.RouteOperationEdit,
			"The owner changes an existing goal: its name, what it watches, when it is done, what it must not do, its rhythm or how it reports.",
			[]string{"把股票目标改到晚上 9 点跟进", "AI 新闻那个目标别看融资新闻了", "跑步目标改名叫晨跑计划", "股票目标的重点关注改成跌超 3%", "Move my news goal's daily check to 7 am", "减重目标的汇报只要体重变化就行"},
			[]string{"把喝水提醒改到下午三点", "修改这个文档", "把药箱里布洛芬数量改成 5", "把明天的会议提醒推迟一小时"}),
		goalVariant("update", "更新目标进度", "Report progress on a goal", app.RouteOperationTransform,
			"The owner reports a fact one of their goals watches, such as a run done, weight measured or money saved.",
			[]string{"今天跑了 5 公里", "我存到 800 了", "今天体重 68.5 公斤", "单词背完了 30 个", "I ran 5 km today", "这周已经跑了两次"},
			[]string{"今天天气不错", "跑步机多少钱", "我刚吃了布洛芬", "帮我记一下明天开会"}),
		goalVariant("discuss", "讨论一个目标", "Discuss a goal", app.RouteOperationAnswer,
			"The owner wants to discuss or get advice about one of their existing goals, such as adjusting a plan or understanding what a goal's check reported.",
			[]string{"帮我分析一下跑步计划要不要调整", "股票目标里说的科创 50 为什么跌这么多", "我的存钱计划是不是太激进了", "Should I change my running plan?", "减重目标这周没达标，你觉得问题在哪", "我的新闻目标汇报太长了，聊聊怎么精简"},
			[]string{"为什么科创 50 跌这么多", "怎么科学跑步", "解释一下什么是科创 50", "存钱有什么好方法"}),
	}}
}

func goalNode() app.WorkflowNode {
	return app.WorkflowNode{
		ID: "goal_workflow", InitialStage: "goal_workflow",
		Goal: app.NodeGoal{ObjectiveIDs: []string{"objective_1"}, Summary: "Run the bound goal operation on one owner goal document", Completion: app.CompletionEvidence},
		InitialScope: app.CapabilityScope{Requirements: []app.CapabilityRequirement{
			{Name: app.ToolCapabilityGoalDocRead}, {Name: app.ToolCapabilityGoalDocWrite}, {Name: app.ToolCapabilityGoalWebSearch},
		}},
		// No approval-requiring tool can exist in this scope (design 5.3).
		AllowedRisks: []app.RiskLevel{app.RiskRead, app.RiskDraft}, MaxAttempts: 1, InvocationMode: app.WorkflowInvocationDirectOnce,
	}
}

func (p Profile) Resolve(route app.RouteDecision, turn string) (app.IntentEnvelope, app.WorkflowPlan, error) {
	n := goalNode()
	return singleObjectiveIntent(turn, app.IntentDomainGoal, app.IntentOperation(route.Slots.Operation), app.TargetRef{Kind: app.TargetKindNone}, app.DataScopeLocal),
		app.WorkflowPlan{SchemaVersion: 1, ProfileID: p.ID(), ProfileRevision: p.Revision(), InitialNodeIDs: []app.WorkflowNodeID{n.ID}, Completion: app.CompletionEvidence, Nodes: []app.WorkflowNode{n}}, nil
}

// GoalOperationForRoute maps the main-chat route operation to a goal operation.
func GoalOperationForRoute(op app.RouteOperation) string {
	switch op {
	case app.RouteOperationCreate:
		return goal.OperationCreate
	case app.RouteOperationRead:
		return goal.OperationView
	case app.RouteOperationEdit:
		return goal.OperationEdit
	case app.RouteOperationTransform:
		return goal.OperationUpdate
	default:
		return goal.OperationDiscuss
	}
}

// StructuralGatherNodes declares the structurally judged goal node (design
// Section 5.2): its document reads and searches join the run ledger, so a
// repeated identical read is rejected. The declaration changes no Profile
// rule and so no Profile revision.
func (Profile) StructuralGatherNodes() map[app.WorkflowNodeID][]string {
	return map[app.WorkflowNodeID][]string{"goal_workflow": {app.ToolCapabilityGoalDocRead, app.ToolCapabilityGoalWebSearch}}
}
