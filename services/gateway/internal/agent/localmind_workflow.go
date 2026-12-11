package agent

import (
	"strings"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

const (
	localMindDelegationWaitLimit = 10 * time.Minute
	localMindPollWaitMS          = 30_000
	localMindPollAttempts        = 24
	localMindEndpointFact        = "localmind_endpoint_id"
	localMindSnapshotFact        = "localmind_snapshot_revision"
)

type localMindReadProfile struct{}
type localMindWriteProfile struct{}
type localMindQueryProfile struct{}
type localMindCancelProfile struct{}

func (localMindReadProfile) ID() app.WorkflowID           { return app.WorkflowLocalMindRead }
func (localMindReadProfile) Revision() int                { return 1 }
func (localMindReadProfile) Capability() app.CapabilityID { return app.CapabilityLocalMindRead }
func (localMindReadProfile) Finalization() workflowprofile.FinalizationMode {
	return workflowprofile.FinalizationGrounded
}
func (localMindReadProfile) RoutingSemantics() workflowRoutingSemantics {
	return localMindDelegationSemantics(false)
}
func (p localMindReadProfile) Resolve(route app.RouteDecision, sourceTurnID string) (app.IntentEnvelope, app.WorkflowPlan, error) {
	return resolveLocalMindDelegation(p.ID(), p.Revision(), app.ToolCapabilityLocalMindDelegateRead, app.RiskRead, route, sourceTurnID)
}
func (localMindReadProfile) Prepare(*app.WorkflowState) (workflowprofile.Preparation, error) {
	return workflowprofile.Preparation{}, nil
}
func (localMindReadProfile) Assess(state *app.WorkflowState, outcome app.ToolOutcome) app.NodeAssessment {
	return assessLocalMindDelegation(state, outcome)
}
func (localMindReadProfile) StageContext(state *app.WorkflowState) workflowprofile.StageContext {
	return localMindStageContext(state)
}
func (localMindReadProfile) TransitionInstruction(app.ToolOutcome, app.NodeAssessment) string {
	return ""
}
func (localMindReadProfile) DirectStage(*app.WorkflowState) bool { return true }
func (localMindReadProfile) DirectStageArguments(state *app.WorkflowState) map[string]any {
	return localMindDelegationArguments(state)
}
func (localMindReadProfile) AlwaysDirectWorkflowProfile() {}

func (localMindWriteProfile) ID() app.WorkflowID           { return app.WorkflowLocalMindWrite }
func (localMindWriteProfile) Revision() int                { return 1 }
func (localMindWriteProfile) Capability() app.CapabilityID { return app.CapabilityLocalMindWrite }
func (localMindWriteProfile) Finalization() workflowprofile.FinalizationMode {
	return workflowprofile.FinalizationGrounded
}
func (localMindWriteProfile) RoutingSemantics() workflowRoutingSemantics {
	return localMindDelegationSemantics(true)
}
func (p localMindWriteProfile) Resolve(route app.RouteDecision, sourceTurnID string) (app.IntentEnvelope, app.WorkflowPlan, error) {
	return resolveLocalMindDelegation(p.ID(), p.Revision(), app.ToolCapabilityLocalMindDelegateWrite, app.RiskDangerous, route, sourceTurnID)
}
func (localMindWriteProfile) Prepare(*app.WorkflowState) (workflowprofile.Preparation, error) {
	return workflowprofile.Preparation{}, nil
}
func (localMindWriteProfile) Assess(state *app.WorkflowState, outcome app.ToolOutcome) app.NodeAssessment {
	return assessLocalMindDelegation(state, outcome)
}
func (localMindWriteProfile) StageContext(state *app.WorkflowState) workflowprofile.StageContext {
	return localMindStageContext(state)
}
func (localMindWriteProfile) TransitionInstruction(app.ToolOutcome, app.NodeAssessment) string {
	return ""
}
func (localMindWriteProfile) DirectStage(*app.WorkflowState) bool { return true }
func (localMindWriteProfile) DirectStageArguments(state *app.WorkflowState) map[string]any {
	return localMindDelegationArguments(state)
}
func (localMindWriteProfile) AlwaysDirectWorkflowProfile() {}

func (localMindQueryProfile) ID() app.WorkflowID           { return app.WorkflowLocalMindQuery }
func (localMindQueryProfile) Revision() int                { return 1 }
func (localMindQueryProfile) Capability() app.CapabilityID { return app.CapabilityLocalMindQuery }
func (localMindQueryProfile) Finalization() workflowprofile.FinalizationMode {
	return workflowprofile.FinalizationGrounded
}
func (localMindQueryProfile) RoutingSemantics() workflowRoutingSemantics {
	return workflowRoutingSemantics{Variants: []workflowRoutingVariant{{
		Key: "query_task", ClarifyLabel: workflowClarifyLabel{ZH: "查看 LocalMind 任务状态", EN: "Check a LocalMind task"}, Route: workflowRouteTemplate{Operation: app.RouteOperationRead},
		EmbedTexts: []string{
			"查询 LocalMind 任务 taskId: task-123 的状态", "LocalMind 刚才那个任务完成了吗", "LocalMind 的任务结果出来没有",
			"看看 LocalMind 上一个任务跑到哪了", "LocalMind 给的结果发我看看", "get the latest LocalMind task status",
		},
		TreeDescription: "Read the current state or result of one LocalMind task. The owner must name LocalMind and give a task ID or clearly mean the latest LocalMind task in this session.",
		HardNegatives:   []string{"让 LocalMind 总结这份材料", "让 LocalMind 创建报告", "取消 LocalMind 任务", "查询本地定时任务"},
		SourceKinds:     localMindSourceKinds(),
	}}}
}
func (p localMindQueryProfile) Resolve(route app.RouteDecision, sourceTurnID string) (app.IntentEnvelope, app.WorkflowPlan, error) {
	intent := workflowprofile.SingleObjectiveIntent(sourceTurnID, app.IntentDomainWorkspace, app.IntentOperationRead, app.TargetRef{Kind: app.TargetKindLocalMindTask, Ref: route.Slots.TargetRef}, app.DataScopeWorkspace)
	return intent, singleLocalMindTaskPlan(p.ID(), p.Revision(), "query_localmind_task", localMindCapabilityRequirement(app.ToolCapabilityLocalMindTaskStatus, route), app.RiskRead), nil
}
func (localMindQueryProfile) Prepare(*app.WorkflowState) (workflowprofile.Preparation, error) {
	return workflowprofile.Preparation{}, nil
}
func (localMindQueryProfile) Assess(_ *app.WorkflowState, outcome app.ToolOutcome) app.NodeAssessment {
	return assessLocalMindManagement(outcome, "localmind_task_queried", "localmind_task_query_failed")
}
func (localMindQueryProfile) StageContext(state *app.WorkflowState) workflowprofile.StageContext {
	return localMindStageContext(state)
}
func (localMindQueryProfile) TransitionInstruction(app.ToolOutcome, app.NodeAssessment) string {
	return ""
}
func (localMindQueryProfile) DirectStage(*app.WorkflowState) bool { return true }
func (localMindQueryProfile) DirectStageArguments(state *app.WorkflowState) map[string]any {
	return map[string]any{"task_id": localMindRouteTaskID(state), "wait_ms": 0}
}
func (localMindQueryProfile) AlwaysDirectWorkflowProfile() {}

func (localMindCancelProfile) ID() app.WorkflowID           { return app.WorkflowLocalMindCancel }
func (localMindCancelProfile) Revision() int                { return 1 }
func (localMindCancelProfile) Capability() app.CapabilityID { return app.CapabilityLocalMindCancel }
func (localMindCancelProfile) Finalization() workflowprofile.FinalizationMode {
	return workflowprofile.FinalizationGrounded
}
func (localMindCancelProfile) RoutingSemantics() workflowRoutingSemantics {
	return workflowRoutingSemantics{Variants: []workflowRoutingVariant{{
		Key: "cancel_task", ClarifyLabel: workflowClarifyLabel{ZH: "取消 LocalMind 任务", EN: "Cancel a LocalMind task"}, Route: workflowRouteTemplate{Operation: app.RouteOperationDelete},
		EmbedTexts: []string{
			"取消 LocalMind 任务 taskId: task-123", "把 LocalMind 刚才那个任务停掉", "LocalMind 那个还在跑的任务不要了",
			"终止 LocalMind 的 task-42", "停掉 LocalMind 正在执行的任务", "cancel the latest LocalMind task",
		},
		TreeDescription: "Request cancellation of one LocalMind task. The owner must name LocalMind and give a task ID or clearly mean the latest LocalMind task in this session.",
		HardNegatives:   []string{"查询 LocalMind 任务状态", "让 LocalMind 总结内容", "取消本地定时任务", "取消明天的提醒"},
		SourceKinds:     localMindSourceKinds(),
	}}}
}
func (p localMindCancelProfile) Resolve(route app.RouteDecision, sourceTurnID string) (app.IntentEnvelope, app.WorkflowPlan, error) {
	intent := workflowprofile.SingleObjectiveIntent(sourceTurnID, app.IntentDomainWorkspace, app.IntentOperationDelete, app.TargetRef{Kind: app.TargetKindLocalMindTask, Ref: route.Slots.TargetRef}, app.DataScopeWorkspace)
	return intent, singleLocalMindTaskPlan(p.ID(), p.Revision(), "cancel_localmind_task", localMindCapabilityRequirement(app.ToolCapabilityLocalMindTaskCancel, route), app.RiskDangerous), nil
}
func (localMindCancelProfile) Prepare(*app.WorkflowState) (workflowprofile.Preparation, error) {
	return workflowprofile.Preparation{}, nil
}
func (localMindCancelProfile) Assess(_ *app.WorkflowState, outcome app.ToolOutcome) app.NodeAssessment {
	return assessLocalMindManagement(outcome, "localmind_task_cancel_requested", "localmind_task_cancel_failed")
}
func (localMindCancelProfile) StageContext(state *app.WorkflowState) workflowprofile.StageContext {
	return localMindStageContext(state)
}
func (localMindCancelProfile) TransitionInstruction(app.ToolOutcome, app.NodeAssessment) string {
	return ""
}
func (localMindCancelProfile) DirectStage(*app.WorkflowState) bool { return true }
func (localMindCancelProfile) DirectStageArguments(state *app.WorkflowState) map[string]any {
	return map[string]any{"task_id": localMindRouteTaskID(state)}
}
func (localMindCancelProfile) AlwaysDirectWorkflowProfile() {}

func localMindSourceKinds() []app.MessageSourceKind {
	return []app.MessageSourceKind{app.MessageSourceWeb, app.MessageSourceThirdPartyDevice, app.MessageSourceTimer}
}

func localMindDelegationSemantics(write bool) workflowRoutingSemantics {
	variant := workflowRoutingVariant{
		Key: "delegate_read", ClarifyLabel: workflowClarifyLabel{ZH: "交给 LocalMind 阅读或分析", EN: "Ask LocalMind to read or analyze"}, Route: workflowRouteTemplate{Operation: app.RouteOperationRead},
		EmbedTexts: []string{
			"请 LocalMind 阅读并总结当前这段文字", "请 LocalMind 调研这个问题并回答", "让 LocalMind 比较一下这两个方案的优缺点",
			"交给 LocalMind 分析这份数据的趋势", "用 LocalMind 帮我读读这篇论文", "ask LocalMind to compare these options without changing files",
		},
		TreeDescription: "Explicitly hand LocalMind a task that answers, reads, researches, compares, or summarizes without changing any workspace content.",
		HardNegatives:   []string{"让 LocalMind 创建一份报告", "更新 LocalMind 里的文档", "查询 LocalMind 任务状态", "LocalMind 是什么"},
		SourceKinds:     localMindSourceKinds(),
	}
	if write {
		variant.Key = "delegate_write"
		variant.ClarifyLabel = workflowClarifyLabel{ZH: "交给 LocalMind 修改内容", EN: "Ask LocalMind to modify content"}
		variant.Route.Operation = app.RouteOperationEdit
		variant.EmbedTexts = []string{
			"让 LocalMind 创建一份项目报告", "请 LocalMind 更新那个文档", "让 LocalMind 把会议记录整理成新文件",
			"叫 LocalMind 把旧文件重命名", "用 LocalMind 把表格导出成 CSV", "ask LocalMind to rename and convert the file",
		}
		variant.TreeDescription = "Explicitly hand LocalMind work that creates, updates, renames, converts, exports, or deletes LocalMind workspace content. It needs approval."
		variant.HardNegatives = []string{"让 LocalMind 阅读并总结", "让 LocalMind 调研后回答", "查询 LocalMind 任务状态", "取消 LocalMind 任务"}
	}
	return workflowRoutingSemantics{Variants: []workflowRoutingVariant{variant}}
}

func resolveLocalMindDelegation(profileID app.WorkflowID, revision int, delegateCapability string, delegateRisk app.RiskLevel, route app.RouteDecision, sourceTurnID string) (app.IntentEnvelope, app.WorkflowPlan, error) {
	operation := app.IntentOperationRead
	if delegateRisk == app.RiskDangerous {
		operation = app.IntentOperationEdit
	}
	intent := workflowprofile.SingleObjectiveIntent(sourceTurnID, app.IntentDomainWorkspace, operation, app.TargetRef{Kind: app.TargetKindNone}, app.DataScopeWorkspace)
	delegateNodeID := app.WorkflowNodeID("delegate_to_localmind")
	queryNodeID := app.WorkflowNodeID("query_current_task")
	delegateRequirement := localMindCapabilityRequirement(delegateCapability, route)
	pollScope := app.CapabilityScope{Requirements: []app.CapabilityRequirement{localMindCapabilityRequirement(app.ToolCapabilityLocalMindTaskStatus, route)}}
	return intent, app.WorkflowPlan{
		SchemaVersion: 1, ProfileID: profileID, ProfileRevision: revision,
		InitialNodeIDs: []app.WorkflowNodeID{delegateNodeID}, Completion: app.CompletionEvidence,
		Nodes: []app.WorkflowNode{
			{
				ID: delegateNodeID, InitialStage: "delegate_to_localmind",
				Goal:         app.NodeGoal{ObjectiveIDs: []string{"objective_1"}, Summary: "Delegate exactly the current text request to LocalMind", Completion: app.CompletionEvidence},
				InitialScope: app.CapabilityScope{Requirements: []app.CapabilityRequirement{delegateRequirement}},
				AllowedRisks: []app.RiskLevel{delegateRisk}, MaxAttempts: 1,
			},
			{
				ID: queryNodeID, InitialStage: "query_current_task", DependsOn: []app.WorkflowNodeID{delegateNodeID},
				Goal:         app.NodeGoal{ObjectiveIDs: []string{"objective_1"}, Summary: "Wait for the delegated LocalMind task to reach a terminal state", Completion: app.CompletionEvidence},
				InitialScope: pollScope,
				Transitions: []app.ScopeTransition{{
					ID: "localmind_task_still_pending", On: app.TransitionPredicate{
						OutcomeSignals: []app.OutcomeSignal{app.OutcomeSignalLocalMindTaskPending},
						Assessments:    []app.AssessmentStatus{app.AssessmentNeedsMoreEvidence},
					}, NextStage: "query_current_task", Replace: &pollScope, MaxActivations: localMindPollAttempts - 1,
				}},
				AllowedRisks: []app.RiskLevel{app.RiskRead}, MaxAttempts: localMindPollAttempts,
			},
		},
	}, nil
}

func singleLocalMindTaskPlan(profileID app.WorkflowID, revision int, nodeID app.WorkflowNodeID, requirement app.CapabilityRequirement, risk app.RiskLevel) app.WorkflowPlan {
	return app.WorkflowPlan{
		SchemaVersion: 1, ProfileID: profileID, ProfileRevision: revision,
		InitialNodeIDs: []app.WorkflowNodeID{nodeID}, Completion: app.CompletionEvidence,
		Nodes: []app.WorkflowNode{{
			ID: nodeID, InitialStage: string(nodeID),
			Goal:         app.NodeGoal{ObjectiveIDs: []string{"objective_1"}, Summary: "Invoke the single bound LocalMind task operation", Completion: app.CompletionEvidence},
			InitialScope: app.CapabilityScope{Requirements: []app.CapabilityRequirement{requirement}},
			AllowedRisks: []app.RiskLevel{risk}, MaxAttempts: 1,
		}},
	}
}

func localMindCapabilityRequirement(name string, route app.RouteDecision) app.CapabilityRequirement {
	requirement := app.CapabilityRequirement{Name: name}
	endpointID := strings.TrimSpace(route.Facts[localMindEndpointFact])
	snapshotRevision := strings.TrimSpace(route.Facts[localMindSnapshotFact])
	if endpointID != "" && snapshotRevision != "" {
		requirement.Qualifiers = map[string]string{
			app.CapabilityQualifierEndpointID:       endpointID,
			app.CapabilityQualifierSnapshotRevision: snapshotRevision,
		}
	}
	return requirement
}

func assessLocalMindDelegation(state *app.WorkflowState, outcome app.ToolOutcome) app.NodeAssessment {
	assessment := workflowprofile.BaseNodeAssessment(outcome)
	if outcome.NodeID == "delegate_to_localmind" {
		if toolCallCompletedStatus(outcome.Status) && localMindTaskRef(outcome.Refs) != nil {
			assessment.Status, assessment.ReasonCode = app.AssessmentComplete, "localmind_task_delegated"
		} else {
			assessment.Status, assessment.ReasonCode = app.AssessmentBlocked, "localmind_task_delegation_failed"
		}
		return assessment
	}
	ref := localMindTaskRef(outcome.Refs)
	if ref == nil || !toolCallCompletedStatus(outcome.Status) {
		assessment.Status, assessment.ReasonCode = app.AssessmentBlocked, "localmind_task_query_failed"
		return assessment
	}
	switch {
	case workflowprofile.ContainsOutcomeSignal(outcome.Signals, app.OutcomeSignalLocalMindTaskCompleted):
		assessment.Status, assessment.ReasonCode = app.AssessmentComplete, "localmind_task_completed"
	case workflowprofile.ContainsOutcomeSignal(outcome.Signals, app.OutcomeSignalLocalMindTaskFailed):
		assessment.Status, assessment.ReasonCode = app.AssessmentBlocked, "localmind_task_failed"
	case workflowprofile.ContainsOutcomeSignal(outcome.Signals, app.OutcomeSignalLocalMindTaskCancelled):
		assessment.Status, assessment.ReasonCode = app.AssessmentBlocked, "localmind_task_cancelled"
	case workflowprofile.ContainsOutcomeSignal(outcome.Signals, app.OutcomeSignalLocalMindTaskPending):
		if localMindDelegationDeadlineExpired(state) && ref.Attributes["wait_ms"] == "0" {
			assessment.Status, assessment.ReasonCode = app.AssessmentBlocked, "localmind_task_wait_timeout"
		} else {
			assessment.Status, assessment.ReasonCode = app.AssessmentNeedsMoreEvidence, "localmind_task_pending"
		}
	default:
		assessment.Status, assessment.ReasonCode = app.AssessmentBlocked, "localmind_task_state_invalid"
	}
	return assessment
}

func assessLocalMindManagement(outcome app.ToolOutcome, completedReason, failedReason string) app.NodeAssessment {
	assessment := workflowprofile.BaseNodeAssessment(outcome)
	if toolCallCompletedStatus(outcome.Status) && localMindTaskRef(outcome.Refs) != nil {
		assessment.Status, assessment.ReasonCode = app.AssessmentComplete, completedReason
	} else {
		assessment.Status, assessment.ReasonCode = app.AssessmentBlocked, failedReason
	}
	return assessment
}

func toolCallCompletedStatus(status app.ToolCallStatus) bool {
	return status.Completed()
}

func localMindStageContext(state *app.WorkflowState) workflowprofile.StageContext {
	return workflowprofile.StageContextForState(state, "localmind_task", "external", "workspace", "", "Dispatched by an explicit LocalMind Workflow contract.")
}

func localMindDelegationArguments(state *app.WorkflowState) map[string]any {
	if state == nil || len(state.ActiveNodeIDs) != 1 {
		return nil
	}
	if state.ActiveNodeIDs[0] == "delegate_to_localmind" {
		return map[string]any{"request": state.Route.Slots.Query}
	}
	task := latestLocalMindWorkflowTask(state)
	args := map[string]any{"task_id": task.Ref, "wait_ms": localMindTaskWaitMS(state)}
	if version := strings.TrimSpace(task.Attributes["state_version"]); version != "" {
		args["known_state_version"] = version
	}
	return args
}

func localMindTaskWaitMS(state *app.WorkflowState) int {
	acceptedAt, ok := localMindDelegationAcceptedAt(state)
	if !ok {
		return 0
	}
	remaining := time.Until(acceptedAt.Add(localMindDelegationWaitLimit))
	if remaining <= 0 {
		return 0
	}
	wait := int(remaining / time.Millisecond)
	if wait > localMindPollWaitMS {
		return localMindPollWaitMS
	}
	if wait < 0 {
		return 0
	}
	return wait
}

func localMindDelegationDeadlineExpired(state *app.WorkflowState) bool {
	acceptedAt, ok := localMindDelegationAcceptedAt(state)
	return ok && !time.Now().Before(acceptedAt.Add(localMindDelegationWaitLimit))
}

func localMindDelegationAcceptedAt(state *app.WorkflowState) (time.Time, bool) {
	if state == nil {
		return time.Time{}, false
	}
	for _, ref := range state.Nodes["delegate_to_localmind"].OutcomeRefs {
		if ref.Kind != string(app.TargetKindLocalMindTask) {
			continue
		}
		acceptedAt, err := time.Parse(time.RFC3339Nano, ref.Attributes["accepted_at"])
		if err == nil {
			return acceptedAt, true
		}
	}
	return time.Time{}, false
}

func latestLocalMindWorkflowTask(state *app.WorkflowState) app.ResourceRef {
	if state == nil {
		return app.ResourceRef{}
	}
	for _, nodeID := range []app.WorkflowNodeID{"query_current_task", "delegate_to_localmind"} {
		refs := state.Nodes[nodeID].OutcomeRefs
		for index := len(refs) - 1; index >= 0; index-- {
			if refs[index].Kind == string(app.TargetKindLocalMindTask) {
				return refs[index]
			}
		}
	}
	return app.ResourceRef{}
}

func localMindRouteTaskID(state *app.WorkflowState) string {
	if state == nil {
		return ""
	}
	return strings.TrimSpace(state.Route.Slots.TargetRef)
}

func localMindTaskRef(refs []app.ResourceRef) *app.ResourceRef {
	for index := len(refs) - 1; index >= 0; index-- {
		if refs[index].Kind == string(app.TargetKindLocalMindTask) && strings.TrimSpace(refs[index].Ref) != "" {
			ref := refs[index]
			return &ref
		}
	}
	return nil
}
