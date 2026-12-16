// Package schedule is the scheduled-task Workflow domain: the
// schedule.manage Profile, the target resolution its edit and delete stages
// use, and the route of a typed scheduled-task action.
package schedule

import (
	"errors"
	"strings"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/semanticrouting"
)

// ManageProfile is the schedule.manage Workflow.
type ManageProfile struct{}

// ActionRoute is the route of a typed scheduled-task action; query is the
// action's message content cleaned for routing.
func ActionRoute(catalog workflowprofile.RouteCatalog, action workflowprofile.ScheduleAction, query string) (app.RouteDecision, error) {
	switch action.Operation {
	case app.RouteOperationCreate:
		if strings.TrimSpace(action.ScheduleID) != "" || strings.TrimSpace(action.ExpectedUpdatedAt) != "" ||
			action.Text != nil || action.DueTime != nil || action.Timezone != nil || action.Recurrence != nil {
			return app.RouteDecision{}, errors.New("schedule create action must contain only the create operation")
		}
	case app.RouteOperationEdit, app.RouteOperationDelete:
		if strings.TrimSpace(action.ScheduleID) == "" || strings.TrimSpace(action.ExpectedUpdatedAt) == "" {
			return app.RouteDecision{}, errors.New("schedule action target and expected_updated_at are required")
		}
	default:
		return app.RouteDecision{}, errors.New("schedule action operation must be create, edit, or delete")
	}
	path, err := catalog.PathTo(app.CapabilityScheduleManage)
	if err != nil {
		return app.RouteDecision{}, err
	}
	facts := map[string]string{}
	if action.Operation != app.RouteOperationCreate {
		facts["schedule_expected_updated_at"] = strings.TrimSpace(action.ExpectedUpdatedAt)
	}
	for key, value := range map[string]*string{
		"schedule_text": action.Text, "schedule_due_time": action.DueTime,
		"schedule_timezone": action.Timezone, "schedule_recurrence": action.Recurrence,
	} {
		if value != nil {
			facts[key] = *value
		}
	}
	decision := app.RouteDecision{
		SchemaVersion: app.RouteDecisionSchemaVersion, Status: app.RouteMatched, CatalogRevision: catalog.Revision(),
		CapabilityPath: path, Slots: app.RouteSlots{Operation: action.Operation, Query: query, TargetRef: strings.TrimSpace(action.ScheduleID)},
		Facts: facts, Confidence: 1, Reason: "The owner submitted a typed scheduled-task action through WebChat.",
	}
	if err := catalog.ValidateDecision(decision); err != nil {
		return app.RouteDecision{}, err
	}
	return decision, nil
}

func (ManageProfile) ID() app.WorkflowID           { return app.WorkflowScheduleManage }
func (ManageProfile) Revision() int                { return 5 }
func (ManageProfile) Capability() app.CapabilityID { return app.CapabilityScheduleManage }
func (ManageProfile) RoutingSemantics() semanticrouting.WorkflowSemantics {
	return semanticrouting.WorkflowSemantics{Variants: []semanticrouting.IntentVariant{
		{
			Key: "create", ClarifyLabel: semanticrouting.ClarifyLabel{ZH: "创建一个定时任务", EN: "Create a scheduled task"}, Route: semanticrouting.RouteTemplate{Operation: app.RouteOperationCreate},
			EmbedTexts: []string{
				"一分钟后提醒我吃饭", "一分钟后告知我吃饭", "下午三点叫我开会", "Remind me to call Alice tomorrow",
				"半小时后查一下上海天气", "每天早上八点提醒我喝水", "到时候跟我说该出发了", "明天下午三点我参加项目复盘", "后天早上八点我要去机场", "周六下午我约了朋友打球",
			},
			TreeDescription: "Create a future system-triggered reminder, notification, query, or action: explicit requests to remind, notify, or act later or on a recurring schedule, and statements of the owner's own plan or appointment at a specific future date or time, which become a reminder for it.",
			HardNegatives: []string{
				"提醒投递为什么失败", "删除这句话里的提醒两个字", "把喝水提醒改到四点", "我以后想多运动", "上周一我去体检了",
			},
		},
		{
			Key: "read", ClarifyLabel: semanticrouting.ClarifyLabel{ZH: "查看已有日程", EN: "View existing schedules"}, Route: semanticrouting.RouteTemplate{Operation: app.RouteOperationRead},
			EmbedTexts:      []string{"显示明天的日程", "打开本机日程", "查看我的定时任务", "列出明天的提醒", "我现在有哪些计划任务", "Show my scheduled reminders"},
			TreeDescription: "List or inspect existing scheduled tasks and reminders without changing them.",
			HardNegatives:   []string{"为什么提醒没有触发", "查看聊天记录", "告诉我明天有什么会议", "删除喝水提醒"},
		},
		{
			Key: "edit", ClarifyLabel: semanticrouting.ClarifyLabel{ZH: "修改已有定时任务", EN: "Modify an existing scheduled task"}, Route: semanticrouting.RouteTemplate{Operation: app.RouteOperationEdit},
			EmbedTexts:      []string{"把喝水提醒改到下午三点", "修改明天的定时任务", "将那个提醒推迟半小时", "开会提醒改成每周一次", "把叫我出发的提醒提前到七点", "Reschedule my call reminder"},
			TreeDescription: "Change the time, recurrence, or content of one existing scheduled task, resolving it from the task list.",
			HardNegatives:   []string{"修改文档里的提醒内容", "创建一个新提醒", "为什么提醒时间不对", "取消喝水提醒"},
		},
		{
			Key: "delete", ClarifyLabel: semanticrouting.ClarifyLabel{ZH: "取消已有定时任务", EN: "Cancel an existing scheduled task"}, Route: semanticrouting.RouteTemplate{Operation: app.RouteOperationDelete},
			EmbedTexts:      []string{"删除喝水提醒", "取消明天的定时任务", "不要再执行那个每周提醒", "开会的提醒不用了", "把晚上那个提醒撤掉", "Cancel my scheduled reminder"},
			TreeDescription: "Cancel or delete one existing scheduled task, resolving it from the task list.",
			HardNegatives:   []string{"删除这句话里的提醒两个字", "删除文档", "提醒为什么被取消了", "取消 LocalMind 任务"},
		},
	}}
}
func (ManageProfile) Finalization() workflowprofile.FinalizationMode {
	return workflowprofile.FinalizationModel
}

func (p ManageProfile) Resolve(route app.RouteDecision, sourceTurnID string) (app.IntentEnvelope, app.WorkflowPlan, error) {
	operation := route.Slots.Operation
	intent := workflowprofile.SingleObjectiveIntent(sourceTurnID, app.IntentDomainSchedule, app.IntentOperation(operation), app.TargetRef{Kind: app.TargetKindNone}, app.DataScopeLocal)
	nodeID := scheduleNodeID
	initialScope := app.CapabilityScope{Requirements: []app.CapabilityRequirement{{
		Name: app.ToolCapabilityScheduleManage, Qualifiers: map[string]string{app.CapabilityQualifierOperation: string(operation)},
	}}}
	initialStage := string(operation)
	maxAttempts := 1
	allowedRisks := []app.RiskLevel{app.RiskRead, app.RiskReversible}
	transitions := []app.ScopeTransition{}
	bindings := []app.ArgumentBinding{}
	if operation == app.RouteOperationEdit || operation == app.RouteOperationDelete {
		initialStage = "discover_target"
		initialScope = app.CapabilityScope{Requirements: []app.CapabilityRequirement{{
			Name: app.ToolCapabilityScheduleManage, Qualifiers: map[string]string{app.CapabilityQualifierOperation: string(operation), "stage": "discover"},
		}}}
		mutationScope := app.CapabilityScope{Requirements: []app.CapabilityRequirement{{
			Name: app.ToolCapabilityScheduleManage, Qualifiers: map[string]string{app.CapabilityQualifierOperation: string(operation), "stage": "mutate"},
		}}}
		chooseScope := app.CapabilityScope{Requirements: []app.CapabilityRequirement{{Name: app.ToolCapabilityWorkflowInput}}}
		transitions = []app.ScopeTransition{{
			ID: "schedule_target_resolved", NextStage: "mutate_schedule",
			On:      app.TransitionPredicate{OutcomeSignals: []app.OutcomeSignal{app.OutcomeSignalScheduleTargetResolved}, Assessments: []app.AssessmentStatus{app.AssessmentNeedsMoreEvidence}},
			Replace: &mutationScope, MaxActivations: 1,
		}, {
			ID: "schedule_target_ambiguous", NextStage: chooseTargetStage,
			On:      app.TransitionPredicate{OutcomeSignals: []app.OutcomeSignal{app.OutcomeSignalScheduleTargetAmbiguous}, Assessments: []app.AssessmentStatus{app.AssessmentNeedsMoreEvidence}},
			Replace: &chooseScope, MaxActivations: 1,
		}}
		bindings = []app.ArgumentBinding{
			{Capability: app.ToolCapabilityScheduleManage, Argument: "reminder_id", ResourceKind: "schedule", Source: app.ArgumentBindingOutcomeRef},
			{Capability: app.ToolCapabilityScheduleManage, Argument: "expected_updated_at", ResourceKind: "schedule", Source: app.ArgumentBindingOutcomeRef, SourceKey: "updated_at"},
		}
		if operation == app.RouteOperationEdit {
			for _, binding := range schedulePatchBindings {
				if _, ok := route.Facts[binding.fact]; ok {
					bindings = append(bindings, app.ArgumentBinding{Capability: app.ToolCapabilityScheduleManage, Argument: binding.argument, ResourceKind: "schedule_patch", Source: app.ArgumentBindingRouteFact, SourceKey: binding.fact})
				}
			}
		}
		maxAttempts = 3
		allowedRisks = append(allowedRisks, app.RiskDraft)
	}
	return intent, app.WorkflowPlan{
		SchemaVersion: 1, ProfileID: p.ID(), ProfileRevision: p.Revision(),
		InitialNodeIDs: []app.WorkflowNodeID{nodeID}, Completion: app.CompletionEvidence,
		Nodes: []app.WorkflowNode{{
			ID: nodeID, InitialStage: initialStage,
			Goal:         app.NodeGoal{ObjectiveIDs: []string{"objective_1"}, Summary: "Discover one owner-visible schedule before applying any requested mutation", Completion: app.CompletionEvidence},
			InitialScope: initialScope, Transitions: transitions, ArgumentBindings: bindings,
			AllowedRisks: allowedRisks, MaxAttempts: maxAttempts,
		}},
	}, nil
}

func (ManageProfile) Prepare(*app.WorkflowState) (workflowprofile.Preparation, error) {
	return workflowprofile.Preparation{}, nil
}

func (ManageProfile) Assess(state *app.WorkflowState, outcome app.ToolOutcome) app.NodeAssessment {
	assessment := workflowprofile.BaseNodeAssessment(outcome)
	node := state.Nodes[outcome.NodeID]
	switch node.Stage {
	case string(app.RouteOperationCreate):
		return workflowprofile.TerminalGenericAssessment(outcome, "schedule_created", "schedule_create_failed")
	case string(app.RouteOperationRead):
		if workflowprofile.ContainsOutcomeSignal(outcome.Signals, app.OutcomeSignalSchedulesListed) {
			assessment.Status, assessment.ReasonCode = app.AssessmentComplete, "schedules_listed"
		} else {
			assessment.Status, assessment.ReasonCode = app.AssessmentBlocked, "schedule_list_failed"
		}
	case "discover_target":
		selected, choices, reason := selectScheduleTarget(state.Route, outcome.Refs)
		if len(choices) > 0 {
			assessment.Status, assessment.ReasonCode = app.AssessmentNeedsMoreEvidence, reason
			assessment.Signals = []app.OutcomeSignal{app.OutcomeSignalScheduleTargetAmbiguous}
			assessment.SelectedRefs = scheduleChoiceRefs(choices)
			return assessment
		}
		if selected == nil {
			assessment.Status, assessment.ReasonCode = app.AssessmentBlocked, reason
			return assessment
		}
		assessment.Status, assessment.ReasonCode = app.AssessmentNeedsMoreEvidence, "schedule_target_resolved"
		assessment.Signals = []app.OutcomeSignal{app.OutcomeSignalScheduleTargetResolved}
		assessment.SelectedRefs = []app.ResourceRef{*selected}
	case chooseTargetStage:
		chosen := chosenScheduleTarget(node.OutcomeRefs, outcome.Refs)
		if chosen == nil {
			assessment.Status, assessment.ReasonCode = app.AssessmentBlocked, scheduleTargetAmbiguous
			return assessment
		}
		assessment.Status, assessment.ReasonCode = app.AssessmentNeedsMoreEvidence, scheduleTargetChosen
		assessment.Signals = []app.OutcomeSignal{app.OutcomeSignalScheduleTargetResolved}
		assessment.SelectedRefs = []app.ResourceRef{*chosen}
	case "mutate_schedule":
		if workflowprofile.ContainsOutcomeSignal(outcome.Signals, app.OutcomeSignalScheduleChanged) {
			assessment.Status, assessment.ReasonCode = app.AssessmentComplete, "schedule_changed"
		} else {
			assessment.Status, assessment.ReasonCode = app.AssessmentBlocked, "schedule_change_failed"
		}
	default:
		assessment.Status, assessment.ReasonCode = app.AssessmentBlocked, "schedule_stage_invalid"
	}
	return assessment
}

func (ManageProfile) StageContext(state *app.WorkflowState) workflowprofile.StageContext {
	operation := string(state.Route.Slots.Operation)
	return workflowprofile.StageContextForState(state, operation, "schedule", "local", "", "Dispatched by the schedule.manage workflow contract.")
}

// StructuralGatherNodes declares the node a typed result proves complete
// (agent workflow_structural_gathers.go).
func (ManageProfile) StructuralGatherNodes() map[app.WorkflowNodeID][]string {
	return map[app.WorkflowNodeID][]string{"schedule_manage": {app.ToolCapabilityScheduleManage}}
}

// DirectStage runs the stages whose arguments the request already settles
// without a model step: finding the target lists the owner's schedules (the
// target is then picked deterministically), a cancellation needs only the
// resolved target, and an edit whose new values arrived as typed facts needs
// nothing else. An edit described in words keeps its model step, which works
// out the new values.
func (ManageProfile) DirectStage(state *app.WorkflowState) bool {
	switch scheduleActiveStage(state) {
	case "discover_target", chooseTargetStage:
		return true
	case "mutate_schedule":
		if state.Route.Slots.Operation == app.RouteOperationDelete {
			return true
		}
		return state.Route.Slots.Operation == app.RouteOperationEdit && len(schedulePatchFacts(state.Route)) > 0
	default:
		return false
	}
}

func (ManageProfile) DirectStageArguments(state *app.WorkflowState) map[string]any {
	args := map[string]any{}
	switch scheduleActiveStage(state) {
	case "discover_target":
		// Only pending tasks can change. Listing without a status would let
		// past reminders, which sort first, crowd them out of the page.
		args["status"], args["limit"] = "pending", scheduleDiscoverLimit
		return args
	case "mutate_schedule":
	default:
		return args
	}
	for _, ref := range state.Nodes[scheduleNodeID].OutcomeRefs {
		if ref.Kind == "schedule" {
			args["reminder_id"], args["expected_updated_at"] = ref.Ref, ref.Attributes["updated_at"]
		}
	}
	if state.Route.Slots.Operation == app.RouteOperationEdit {
		for argument, value := range schedulePatchFacts(state.Route) {
			args[argument] = value
		}
	}
	return args
}

const scheduleNodeID = app.WorkflowNodeID("schedule_manage")

func scheduleActiveStage(state *app.WorkflowState) string {
	if state == nil || len(state.ActiveNodeIDs) != 1 {
		return ""
	}
	return state.Nodes[state.ActiveNodeIDs[0]].Stage
}

// schedulePatchFacts are the new values a typed edit carries, keyed by the
// update argument they bind.
func schedulePatchFacts(route app.RouteDecision) map[string]string {
	patch := map[string]string{}
	for _, binding := range schedulePatchBindings {
		if value, ok := route.Facts[binding.fact]; ok {
			patch[binding.argument] = value
		}
	}
	return patch
}

var schedulePatchBindings = []struct{ fact, argument string }{
	{"schedule_text", "text"}, {"schedule_due_time", "due_time"}, {"schedule_timezone", "timezone"}, {"schedule_recurrence", "recurrence"},
}

func (ManageProfile) TransitionInstruction(_ app.ToolOutcome, assessment app.NodeAssessment) string {
	if len(assessment.SelectedRefs) != 1 {
		return ""
	}
	ref := assessment.SelectedRefs[0]
	switch assessment.ReasonCode {
	case "schedule_target_resolved":
	case scheduleTargetChosen:
		return "workflow_stage: mutate_schedule. The owner chose schedule " + ref.Ref + " from the matching ones: " + scheduleChoiceFacts(ref) + ". Apply only the requested edit or cancellation to it; reminder_id and expected_updated_at are runtime-bound."
	default:
		return ""
	}
	return "workflow_stage: mutate_schedule. The uniquely resolved schedule is " + ref.Ref + " at version " + ref.Attributes["updated_at"] + ". Apply only the requested edit or cancellation; reminder_id and expected_updated_at are runtime-bound."
}

// selectScheduleTarget picks the pending schedule the request means. When
// several could be meant it returns them as choices for the owner: those the
// request names, or every pending one when it names none.
func selectScheduleTarget(route app.RouteDecision, refs []app.ResourceRef) (*app.ResourceRef, []app.ResourceRef, string) {
	candidates := make([]app.ResourceRef, 0, len(refs))
	for _, ref := range refs {
		if ref.Kind == "schedule" && ref.Attributes["status"] == "pending" {
			candidates = append(candidates, ref)
		}
	}
	targetID := strings.TrimSpace(route.Slots.TargetRef)
	if targetID != "" {
		for i := range candidates {
			if candidates[i].Ref == targetID {
				if expected := strings.TrimSpace(route.Facts["schedule_expected_updated_at"]); expected != "" && expected != candidates[i].Attributes["updated_at"] {
					return nil, nil, "schedule_target_changed"
				}
				return &candidates[i], nil, ""
			}
		}
		return nil, nil, "schedule_target_not_found"
	}
	query := strings.ToLower(strings.TrimSpace(route.Slots.Query))
	matches := []app.ResourceRef{}
	for _, candidate := range candidates {
		if strings.Contains(query, strings.ToLower(candidate.Ref)) {
			matches = append(matches, candidate)
			continue
		}
		for _, key := range []string{"text", "text_summary"} {
			value := strings.ToLower(strings.TrimSpace(candidate.Attributes[key]))
			if len([]rune(value)) >= 2 && strings.Contains(query, value) {
				matches = append(matches, candidate)
				break
			}
		}
	}
	if len(matches) == 1 {
		return &matches[0], nil, ""
	}
	if len(matches) > 1 {
		return nil, matches, scheduleTargetAmbiguous
	}
	if len(candidates) > 1 {
		return nil, candidates, scheduleTargetAmbiguous
	}
	if len(candidates) == 1 {
		return &candidates[0], nil, ""
	}
	return nil, nil, "schedule_target_not_found"
}
