package browser

import (
	"strconv"
	"strings"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

// browser.interaction revision 4 merges the click workflow and the retired
// browser.form_draft workflow: one action stage exposes click, type and
// select, every action is followed by settle, a fresh snapshot, validation
// and a goal assessment, and one action cap derived from the model context
// capacity bounds them together. No action needs approval.
const BrowserInteractionRevision4 = app.BrowserWorkflowRevision4

const BrowserStageChooseAndAct = "choose_and_act"

// BrowserActionTargetCorrectionLimit bounds how often one run may choose
// again after Runtime refused an action whose control does not accept it.
// Nothing reaches the page on a refusal, so a correction costs one model
// step and no browser action.
const BrowserActionTargetCorrectionLimit = 2

const BrowserActionTargetCorrectedTransition = "action_target_corrected"

type BrowserInteractionProfile struct{ loginHandoff }

func (BrowserInteractionProfile) ID() app.WorkflowID { return app.WorkflowBrowserInteraction }
func (BrowserInteractionProfile) Revision() int      { return BrowserInteractionRevision4 }
func (BrowserInteractionProfile) Capability() app.CapabilityID {
	return app.CapabilityBrowserInteraction
}
func (BrowserInteractionProfile) Finalization() workflowFinalizationMode {
	return workflowFinalizationGrounded
}
func (BrowserInteractionProfile) RoutingSemantics() workflowRoutingSemantics {
	return workflowRoutingSemantics{Variants: []workflowRoutingVariant{{
		Key: "interact", ClarifyLabel: workflowClarifyLabel{ZH: "在网页中点击或填写", EN: "Click or fill in on the page"}, Route: workflowRouteTemplate{Operation: app.RouteOperationInteract},
		EmbedTexts: []string{
			"点击当前页面的下一步", "打开QQ邮箱的草稿箱", "Click the Learn more button on https://example.com",
			"把页面上的“查看更多”展开", "Switch to the second tab on this page",
			"在当前网页的姓名栏填写张三", "把官网联系表单的主题选成技术支持", "Fill the visible message field with this text",
			"打开报名页面，填上我的名字然后点下一步", "在搜索框输入苹果并点击搜索",
		},
		TreeDescription: "Inspect one managed browser page and complete one bounded goal by clicking, typing into ordinary fields and selecting options, in any order and combination, including entering a section inside a site and submitting an ordinary form. Every action is verified on a fresh snapshot. Login, credentials, payment, purchase, upload, and deletion are unsupported.",
		HardNegatives:   []string{"打开这个网址", "输入用户名并登录", "输入密码登录", "查询网站上的最新价格", "点击文档里的链接", "购买这个商品", "发送这封邮件", "编辑本地文档"},
	}}}
}

func (p BrowserInteractionProfile) Resolve(route app.RouteDecision, sourceTurnID string) (app.IntentEnvelope, app.WorkflowPlan, error) {
	return p.ResolveWithCapacity(route, sourceTurnID, workflowCapacity{})
}

func (p BrowserInteractionProfile) ResolveWithCapacity(route app.RouteDecision, sourceTurnID string, capacity workflowCapacity) (app.IntentEnvelope, app.WorkflowPlan, error) {
	target := app.TargetRef{Kind: app.TargetKindBrowserCurrentTab, Ref: route.Slots.TargetRef}
	if route.Slots.TargetKind == "url" {
		target = app.TargetRef{Kind: app.TargetKindExplicitURL, Ref: route.Slots.TargetRef}
	} else if route.Slots.TargetKind == string(app.TargetKindPublicNamedTarget) {
		target = app.TargetRef{Kind: app.TargetKindPublicNamedTarget, Ref: route.Slots.TargetRef}
	}
	intent := singleObjectiveIntent(sourceTurnID, app.IntentDomainWeb, app.IntentOperationAutomate, target, app.DataScopePublic)
	plan := browserInteractionR4Plan(BrowserInteractionActionCap(capacity))
	if browserVisualReason(route) != "" {
		browserRevision2EnableVisualInspection(&plan)
	}
	return intent, plan, nil
}

// BrowserInteractionActionCap derives the action cap from the compaction
// threshold and the declared observation size of one action.
func BrowserInteractionActionCap(capacity workflowCapacity) int {
	return capacity.FixedResultCap(app.BrowserInteractionActionBytes, app.BrowserInteractionActionCeiling)
}

// BrowserInteractionR4Budget is the tool-call and stage budget of one run:
// five tool calls per action (act, settle, snapshot, validate, assess) plus
// acquisition and presentation.
func BrowserInteractionR4Budget(actionCap int) int {
	return min(maxWorkflowStageCap, 5*actionCap+20)
}

func (BrowserInteractionProfile) Prepare(state *app.WorkflowState) (workflowPreparation, error) {
	ensureBrowserWorkflowState(state)
	return workflowPreparation{}, nil
}

func (BrowserInteractionProfile) TransitionInstruction(_ app.ToolOutcome, assessment app.NodeAssessment) string {
	return browserRevision2TransitionInstruction(assessment)
}

func (BrowserInteractionProfile) DirectStage(state *app.WorkflowState) bool {
	return browserRevision2DirectStage(state, true)
}

func (BrowserInteractionProfile) DirectStageArguments(state *app.WorkflowState) map[string]any {
	args := browserRevision2DirectArguments(state)
	action, ok := lastBrowserAction(state)
	switch BrowserActiveStage(state) {
	case BrowserStageSettleAfterAction:
		if ok && action.Operation != "click" {
			// Filled values are omitted from the rendered-content digest;
			// the fresh snapshot lineage and the value check verify them.
			args["allow_no_change"] = true
		}
	case BrowserStageValidateTransition:
		// Bind the transition to the newest action explicitly: earlier
		// actions leave their own refs on the node.
		if ok {
			args["before_snapshot_id"] = action.SnapshotID
			args["element_ref"] = action.ElementRef
			if snapshot, found := CurrentBrowserSnapshot(state.Nodes[state.ActiveNodeIDs[0]].OutcomeRefs); found {
				args["after_snapshot_id"] = snapshot.Ref
			}
		}
	}
	return args
}

func (BrowserInteractionProfile) StageContext(state *app.WorkflowState) workflowStageContext {
	stage := BrowserActiveStage(state)
	context := browserRevision2StageContext(state, true)
	switch stage {
	case BrowserStageChooseAndAct:
		context.EvidenceRequirements = []workflowEvidenceRequirement{{
			ResourceKind: "browser_snapshot", Mode: workflowEvidenceStructured, MaxBytes: 8000,
		}}
		context.Reason += " Choose exactly one next action: browser.click for a control, browser.type for an ordinary text field, or browser.select for an option list. Each snapshot control lists the actions it accepts; choose an action the chosen control accepts. Copy uid exactly from the current tool schema; never invent an alias or reuse an older snapshot ref. Type or select only exact values from the frozen owner request; never enter credentials, codes or payment data."
		if completed := completedBrowserDraftControlNames(state); len(completed) > 0 {
			context.Reason += " Already filled controls: " + strings.Join(completed, ", ") + ". Never fill a completed control again."
		}
		if done := validatedBrowserActionSummaries(state); len(done) > 0 {
			context.Reason += " Actions already completed and validated in this run: " + strings.Join(done, "; ") + ". Their effects already hold; redo one only when the current snapshot shows it is needed again. A validated click on a text field means the field is focused; its next step is browser.type, not another click."
		}
		if rejection := browserActionRejectionSummary(state); rejection != "" {
			context.Reason += " " + rejection
		}
	case BrowserStageAssessGoalAfterAction:
		context.Reason += " A filled field is verified when the fresh snapshot shows the requested value."
	}
	return context
}

func (BrowserInteractionProfile) Assess(state *app.WorkflowState, outcome app.ToolOutcome) app.NodeAssessment {
	return assessBrowserInteractionR4(state, outcome)
}

func assessBrowserInteractionR4(state *app.WorkflowState, outcome app.ToolOutcome) app.NodeAssessment {
	assessment := baseNodeAssessment(outcome)
	if state == nil || state.Browser == nil {
		assessment.Status, assessment.ReasonCode = app.AssessmentBlocked, "browser_state_missing"
		return assessment
	}
	node := state.Nodes[outcome.NodeID]
	switch node.Stage {
	case BrowserStageSnapshotHidden:
		refs, reason := BrowserRevision2ValidatedSnapshot(state, outcome, app.BrowserPresentationHidden)
		if reason == "" && !browserSnapshotHasInteractionEvidence(refs) {
			reason = "browser_snapshot_not_ready"
		}
		if reason == "browser_snapshot_route_changed" || reason == "browser_snapshot_not_ready" {
			return browserRevision2SnapshotRetry(state, assessment, "hidden_snapshot_drifted", app.OutcomeSignalHiddenSnapshotDrifted, browserStageSettleHidden)
		}
		if reason != "" {
			assessment.Status, assessment.ReasonCode = app.AssessmentBlocked, reason
			return assessment
		}
		freezeBrowserInteractionR4Goal(state, refs)
		return browserRevision2NeedsMore(assessment, app.OutcomeSignalTargetValidated, BrowserStageAssessGoalInitial, refs)
	case BrowserStageChooseAndAct:
		if BrowserInteractionActionCount(state) >= BrowserInteractionR4ActionCap(state) {
			assessment.Status, assessment.ReasonCode = app.AssessmentBlocked, "interaction_action_limit"
			return assessment
		}
		switch {
		case containsOutcomeSignal(outcome.Signals, app.OutcomeSignalActionTargetMismatch):
			if node.TransitionActivations[BrowserActionTargetCorrectedTransition] >= BrowserActionTargetCorrectionLimit ||
				!browserInteractionR4HasTransition(state, BrowserActionTargetCorrectedTransition) {
				assessment.Status, assessment.ReasonCode = app.AssessmentBlocked, "interaction_target_mismatch"
				return assessment
			}
			recordBrowserActionRejection(state, node, outcome)
			return browserRevision2NeedsMore(assessment, app.OutcomeSignalActionTargetMismatch, BrowserStageChooseAndAct, CurrentBrowserSnapshotRefs(node.OutcomeRefs))
		case containsOutcomeSignal(outcome.Signals, app.OutcomeSignalInteractionLoopDetected):
			assessment.Status, assessment.ReasonCode = app.AssessmentBlocked, "interaction_loop_detected"
		case containsOutcomeSignal(outcome.Signals, app.OutcomeSignalUnsafeClickTarget):
			assessment.Status, assessment.ReasonCode = app.AssessmentBlocked, "unsafe_click_target"
		case containsOutcomeSignal(outcome.Signals, app.OutcomeSignalDraftActionForbidden):
			assessment.Status, assessment.ReasonCode = app.AssessmentBlocked, "draft_action_forbidden"
		case containsOutcomeSignal(outcome.Signals, app.OutcomeSignalSnapshotStale):
			assessment.Status, assessment.ReasonCode = app.AssessmentBlocked, "snapshot_stale"
		case containsOutcomeSignal(outcome.Signals, app.OutcomeSignalClickCompleted):
			state.Browser.CompletedClicks++
			state.Browser.LastRejection = nil
			recordBrowserInteractionAction(state, node, outcome)
			return browserRevision2NeedsMore(assessment, app.OutcomeSignalClickCompleted, BrowserStageSettleAfterAction, outcome.Refs)
		case containsOutcomeSignal(outcome.Signals, app.OutcomeSignalDraftActionCompleted):
			state.Browser.LastRejection = nil
			recordBrowserDraftAction(state, outcome.Refs)
			recordBrowserInteractionAction(state, node, outcome)
			return browserRevision2NeedsMore(assessment, app.OutcomeSignalDraftActionCompleted, BrowserStageSettleAfterAction, outcome.Refs)
		default:
			assessment.Status, assessment.ReasonCode = app.AssessmentBlocked, "browser_action_failed"
		}
	case BrowserStageSnapshotAfterAction:
		refs, reason := BrowserRevision2ValidatedSnapshot(state, outcome, app.BrowserPresentationHidden)
		action, _ := lastBrowserAction(state)
		// Filled values are not part of the rendered-content digest, so a
		// fill cannot prove a loop by an unchanged digest; any other action
		// can.
		fill := action.Operation == "type" || action.Operation == "select"
		if reason == "" && !fill && browserSnapshotOutcomeRepeated(refs) {
			assessment.Status, assessment.ReasonCode = app.AssessmentBlocked, "interaction_loop_detected"
			return assessment
		}
		if reason == "" && !browserSnapshotHasInteractionEvidence(refs) {
			reason = "browser_snapshot_not_ready"
		}
		if reason == "browser_snapshot_route_changed" || reason == "browser_snapshot_not_ready" {
			return browserRevision2SnapshotRetry(state, assessment, "action_snapshot_drifted", app.OutcomeSignalActionSnapshotDrifted, BrowserStageSettleAfterAction)
		}
		if reason != "" {
			assessment.Status, assessment.ReasonCode = app.AssessmentBlocked, reason
			return assessment
		}
		if page, _, ok := BrowserSnapshotRefs(outcome.Refs); ok {
			recordLastBrowserActionRoute(state, page.Attributes["url"])
		}
		refs = BrowserTransitionRefs(node.OutcomeRefs, refs)
		return browserRevision2NeedsMore(assessment, app.OutcomeSignalInteractionVerificationRequired, BrowserStageValidateTransition, refs)
	case BrowserStageValidateTransition:
		if containsOutcomeSignal(outcome.Signals, app.OutcomeSignalTargetValidated) {
			MarkLastBrowserActionValidated(state)
			return browserRevision2NeedsMore(assessment, app.OutcomeSignalTargetValidated, BrowserStageAssessGoalAfterAction, append(node.OutcomeRefs, outcome.Refs...))
		}
		assessment.Status, assessment.ReasonCode = app.AssessmentBlocked, "interaction_transition_invalid"
	case BrowserStageAssessGoalInitial, BrowserStageAssessGoalAfterAction:
		refs := CurrentBrowserSnapshotRefs(node.OutcomeRefs)
		satisfied := containsOutcomeSignal(outcome.Signals, app.OutcomeSignalInteractionGoalSatisfied)
		progress := containsOutcomeSignal(outcome.Signals, app.OutcomeSignalInteractionProgress)
		if satisfied && browserInteractionR4HasUnfilledRequestedControl(state, refs) {
			// The owner named a field that is still unfilled.
			satisfied, progress = false, true
		}
		switch {
		case satisfied:
			recordBrowserHiddenResult(state, refs, outcome.ToolCallID, browserGoalEvidenceRefs(outcome.Refs))
			return browserRevision2NeedsMore(assessment, app.OutcomeSignalInteractionGoalSatisfied, browserStagePresentVisible, BrowserPresentationRefs(state, refs))
		case progress:
			if BrowserInteractionActionCount(state) >= BrowserInteractionR4ActionCap(state) {
				// The cap finalizes with the last validated state instead of
				// discarding it.
				recordBrowserHiddenResult(state, refs, outcome.ToolCallID, browserGoalEvidenceRefs(outcome.Refs))
				if state.Browser.Result != nil {
					state.Browser.Result.ActionLimitReached = true
				}
				return browserRevision2NeedsMore(assessment, app.OutcomeSignalInteractionAttemptLimit, browserStagePresentVisible, BrowserPresentationRefs(state, refs))
			}
			return browserRevision2NeedsMore(assessment, app.OutcomeSignalInteractionProgress, BrowserStageChooseAndAct, refs)
		default:
			assessment.Status, assessment.ReasonCode = app.AssessmentBlocked, "interaction_goal_not_satisfied"
		}
	case browserStageSnapshotVisible:
		refs, reason := BrowserRevision2ValidatedSnapshot(state, outcome, app.BrowserPresentationVisible)
		if reason == "" && !browserSnapshotHasInteractionEvidence(refs) {
			reason = "browser_snapshot_not_ready"
		}
		if reason == "browser_snapshot_route_changed" || reason == "browser_snapshot_not_ready" {
			return browserRevision2SnapshotRetry(state, assessment, "visible_snapshot_drifted", app.OutcomeSignalVisibleSnapshotDrifted, browserStageSettleVisible)
		}
		if reason != "" {
			assessment.Status, assessment.ReasonCode = app.AssessmentBlocked, reason
			return assessment
		}
		recordBrowserVisibleResult(state, refs, outcome.ToolCallID)
		if state.Browser.Result != nil && state.Browser.Result.ActionLimitReached {
			assessment.Status, assessment.ReasonCode = app.AssessmentComplete, "browser_action_limit_presented"
			assessment.SelectedRefs = refs
			return assessment
		}
		if assertion, equivalent := browserPresentationEquivalent(state, refs); equivalent {
			assessment.Status, assessment.ReasonCode = app.AssessmentComplete, "browser_visible_presentation_equivalent"
			assessment.SelectedRefs = append(refs, assertion)
			return assessment
		}
		return browserRevision2NeedsMore(assessment, app.OutcomeSignalPresentationValidated, BrowserStageAssessGoalVisible, refs)
	default:
		return assessBrowserRevision2(state, outcome, true)
	}
	return assessment
}

func browserInteractionR4Plan(actionCap int) app.WorkflowPlan {
	nodeID := app.WorkflowNodeID("browser_result")
	scope := browserInteractionR4Scope()
	budget := BrowserInteractionR4Budget(actionCap)
	transitions := []app.ScopeTransition{
		browserRevision2Transition("health_ready", BrowserStageScanTabs, app.OutcomeSignalBrowserHealthy, 1, scope),
		browserRevision2Transition("reuse_existing", browserStageFocusExisting, app.OutcomeSignalTargetTabExists, 1, scope),
		browserRevision2Transition("reuse_blank", browserStageNavigateBlank, app.OutcomeSignalTargetTabBlank, 1, scope),
		browserRevision2Transition("open_missing", browserStageOpenNew, app.OutcomeSignalTargetTabMissing, 1, scope),
		// Presentation also uses browser.open; its signal goes first.
		browserRevision2Transition("visible_opened", browserStageSettleVisible, app.OutcomeSignalPresentationOpened, 2, scope),
		browserRevision2Transition("focus_acquired", browserStageSettleHidden, app.OutcomeSignalFocusCompleted, 1, scope),
		browserRevision2Transition("open_acquired", browserStageSettleHidden, app.OutcomeSignalOpenCompleted, 2, scope),
		browserRevision2Transition("navigate_acquired", browserStageSettleHidden, app.OutcomeSignalNavigateCompleted, 1, scope),
		browserRevision2Transition("hidden_settled", BrowserStageSnapshotHidden, app.OutcomeSignalHiddenTargetSettled, 4, scope),
		browserRevision2Transition("visible_settled", browserStageSnapshotVisible, app.OutcomeSignalVisibleTargetSettled, 2, scope),
		browserRevision2Transition("hidden_snapshot_drifted", browserStageSettleHidden, app.OutcomeSignalHiddenSnapshotDrifted, BrowserSnapshotSettleRetryLimit, scope),
		browserRevision2Transition("visible_snapshot_drifted", browserStageSettleVisible, app.OutcomeSignalVisibleSnapshotDrifted, BrowserSnapshotSettleRetryLimit, scope),
		browserRevision2Transition("assess_initial", BrowserStageAssessGoalInitial, app.OutcomeSignalTargetValidated, 1, scope),
		browserRevision2Transition("initial_needs_action", BrowserStageChooseAndAct, app.OutcomeSignalInteractionProgress, 1, scope),
		{
			ID: "action_recorded", NextStage: BrowserStageSettleAfterAction,
			On: app.TransitionPredicate{
				OutcomeSignals: []app.OutcomeSignal{app.OutcomeSignalClickCompleted, app.OutcomeSignalDraftActionCompleted},
				Assessments:    []app.AssessmentStatus{app.AssessmentNeedsMoreEvidence},
			},
			Replace: &scope, MaxActivations: actionCap,
		},
		browserRevision2Transition("action_settled", BrowserStageSnapshotAfterAction, app.OutcomeSignalActionTargetSettled, actionCap, scope),
		browserRevision2Transition("action_snapshot_drifted", BrowserStageSettleAfterAction, app.OutcomeSignalActionSnapshotDrifted, BrowserSnapshotSettleRetryLimit, scope),
		browserRevision2Transition(BrowserActionTargetCorrectedTransition, BrowserStageChooseAndAct, app.OutcomeSignalActionTargetMismatch, BrowserActionTargetCorrectionLimit, scope),
		browserRevision2Transition("validate_action", BrowserStageValidateTransition, app.OutcomeSignalInteractionVerificationRequired, actionCap, scope),
		browserRevision2Transition("assess_after_action", BrowserStageAssessGoalAfterAction, app.OutcomeSignalTargetValidated, actionCap, scope),
		browserRevision2Transition("goal_satisfied", browserStagePresentVisible, app.OutcomeSignalInteractionGoalSatisfied, 2, scope),
		browserRevision2Transition("action_limit_reached", browserStagePresentVisible, app.OutcomeSignalInteractionAttemptLimit, 1, scope),
		browserRevision2Transition("assess_visible", BrowserStageAssessGoalVisible, app.OutcomeSignalPresentationValidated, 1, scope),
	}
	if actionCap > 1 {
		transitions = append(transitions,
			browserRevision2Transition("continue_action", BrowserStageChooseAndAct, app.OutcomeSignalInteractionProgress, actionCap-1, scope))
	}
	stageCapabilities := []app.StageCapabilityRule{
		{Stage: browserStageHealthCheck, Capabilities: []string{app.ToolCapabilityBrowserHealth}},
		{Stage: BrowserStageScanTabs, Capabilities: []string{app.ToolCapabilityBrowserListTabs}},
		{Stage: browserStageFocusExisting, Capabilities: []string{app.ToolCapabilityBrowserFocus}},
		{Stage: browserStageNavigateBlank, Capabilities: []string{app.ToolCapabilityBrowserNavigate}},
		{Stage: browserStageOpenNew, Capabilities: []string{app.ToolCapabilityBrowserOpen}},
		{Stage: browserStageSettleHidden, Capabilities: []string{app.ToolCapabilityBrowserWait}},
		{Stage: BrowserStageSnapshotHidden, Capabilities: []string{app.ToolCapabilityBrowserSnapshot}},
		{Stage: BrowserStageAssessGoalInitial, Capabilities: []string{app.ToolCapabilityBrowserGoalAssess}},
		{Stage: BrowserStageChooseAndAct, Capabilities: []string{app.ToolCapabilityBrowserClick, app.ToolCapabilityBrowserFormType, app.ToolCapabilityBrowserFormSelect}},
		{Stage: BrowserStageSettleAfterAction, Capabilities: []string{app.ToolCapabilityBrowserWait}},
		{Stage: BrowserStageSnapshotAfterAction, Capabilities: []string{app.ToolCapabilityBrowserSnapshot}},
		{Stage: BrowserStageValidateTransition, Capabilities: []string{app.ToolCapabilityBrowserTransitionValidate}},
		{Stage: BrowserStageAssessGoalAfterAction, Capabilities: []string{app.ToolCapabilityBrowserGoalAssess}},
		{Stage: browserStagePresentVisible, Capabilities: []string{app.ToolCapabilityBrowserOpen}},
		{Stage: browserStageSettleVisible, Capabilities: []string{app.ToolCapabilityBrowserWait}},
		{Stage: browserStageSnapshotVisible, Capabilities: []string{app.ToolCapabilityBrowserSnapshot}},
		{Stage: BrowserStageAssessGoalVisible, Capabilities: []string{app.ToolCapabilityBrowserGoalAssess}},
	}
	bindings := []app.ArgumentBinding{
		{Capability: app.ToolCapabilityBrowserFocus, Argument: "page_id", ResourceKind: "browser_tab", Source: app.ArgumentBindingOutcomeRef},
		{Capability: app.ToolCapabilityBrowserOpen, Argument: "url", ResourceKind: "url", Source: app.ArgumentBindingIntentTarget, TargetKinds: []app.TargetKind{app.TargetKindExplicitURL}},
		{Capability: app.ToolCapabilityBrowserOpen, Argument: "url", ResourceKind: "browser_result_url", Source: app.ArgumentBindingOutcomeRef},
		{Capability: app.ToolCapabilityBrowserNavigate, Argument: "url", ResourceKind: "url", Source: app.ArgumentBindingIntentTarget, TargetKinds: []app.TargetKind{app.TargetKindExplicitURL}},
		{Capability: app.ToolCapabilityBrowserNavigate, Argument: "page_id", ResourceKind: "browser_tab", Source: app.ArgumentBindingOutcomeRef},
		{Capability: app.ToolCapabilityBrowserWait, Argument: "page_id", ResourceKind: "browser_page", Source: app.ArgumentBindingOutcomeRef},
		{Capability: app.ToolCapabilityBrowserSnapshot, Argument: "page_id", ResourceKind: "browser_page", Source: app.ArgumentBindingOutcomeRef},
		{Capability: app.ToolCapabilityBrowserClick, Argument: "page_id", ResourceKind: "browser_page", Source: app.ArgumentBindingOutcomeRef},
		{Capability: app.ToolCapabilityBrowserClick, Argument: "snapshot_id", ResourceKind: "browser_snapshot", Source: app.ArgumentBindingOutcomeRef},
		{Capability: app.ToolCapabilityBrowserClick, Argument: "uid", ResourceKind: "browser_element", Source: app.ArgumentBindingOutcomeRef},
		// validate_transition has no outcome bindings: after several actions
		// the node carries several action refs, so DirectStageArguments
		// passes the last action's snapshots and element explicitly.
		{Capability: app.ToolCapabilityBrowserGoalAssess, Argument: "snapshot_id", ResourceKind: "browser_snapshot", Source: app.ArgumentBindingOutcomeRef},
	}
	for _, capability := range []string{app.ToolCapabilityBrowserFormType, app.ToolCapabilityBrowserFormSelect} {
		bindings = append(bindings,
			app.ArgumentBinding{Capability: capability, Argument: "page_id", ResourceKind: "browser_page", Source: app.ArgumentBindingOutcomeRef},
			app.ArgumentBinding{Capability: capability, Argument: "snapshot_id", ResourceKind: "browser_snapshot", Source: app.ArgumentBindingOutcomeRef},
			app.ArgumentBinding{Capability: capability, Argument: "session_generation", ResourceKind: "browser_snapshot", Source: app.ArgumentBindingOutcomeRef, SourceKey: "session_generation"},
			app.ArgumentBinding{Capability: capability, Argument: "page_generation", ResourceKind: "browser_snapshot", Source: app.ArgumentBindingOutcomeRef, SourceKey: "page_generation"},
			app.ArgumentBinding{Capability: capability, Argument: "uid", ResourceKind: "browser_element", Source: app.ArgumentBindingOutcomeRef},
		)
	}
	return app.WorkflowPlan{
		SchemaVersion: 1, ProfileID: app.WorkflowBrowserInteraction, ProfileRevision: BrowserInteractionRevision4,
		InitialNodeIDs: []app.WorkflowNodeID{nodeID}, Completion: app.CompletionEvidence,
		Budget: &app.WorkflowBudget{MaxToolCalls: budget, MaxStages: budget},
		Nodes: []app.WorkflowNode{{
			ID: nodeID, InitialStage: browserStageHealthCheck,
			Goal:         app.NodeGoal{ObjectiveIDs: []string{"objective_1"}, Summary: "Produce one settled and verified visible browser result", Completion: app.CompletionEvidence},
			InitialScope: scope, Transitions: transitions, ArgumentBindings: bindings,
			StageCapabilities: stageCapabilities,
			AllowedRisks:      []app.RiskLevel{app.RiskRead, app.RiskDraft}, MaxAttempts: budget,
		}},
	}
}

func browserInteractionR4Scope() app.CapabilityScope {
	return app.CapabilityScope{MaterializeAll: true, Requirements: []app.CapabilityRequirement{
		{Name: app.ToolCapabilityBrowserHealth}, {Name: app.ToolCapabilityBrowserListTabs},
		{Name: app.ToolCapabilityBrowserFocus}, {Name: app.ToolCapabilityBrowserOpen},
		{Name: app.ToolCapabilityBrowserNavigate}, {Name: app.ToolCapabilityBrowserWait},
		{Name: app.ToolCapabilityBrowserSnapshot}, {Name: app.ToolCapabilityBrowserClick},
		{Name: app.ToolCapabilityBrowserFormType}, {Name: app.ToolCapabilityBrowserFormSelect},
		{Name: app.ToolCapabilityBrowserTransitionValidate}, {Name: app.ToolCapabilityBrowserGoalAssess},
	}}
}

// BrowserInteractionR4ActionCap reads the cap frozen into the plan, so a
// resumed run keeps the value it started with.
func BrowserInteractionR4ActionCap(state *app.WorkflowState) int {
	if state == nil {
		return 1
	}
	for _, node := range state.Plan.Nodes {
		for _, transition := range node.Transitions {
			if transition.ID == "action_recorded" {
				return transition.MaxActivations
			}
		}
	}
	return 1
}

func BrowserInteractionActionCount(state *app.WorkflowState) int {
	if state == nil || state.Browser == nil {
		return 0
	}
	return len(state.Browser.Actions)
}

func freezeBrowserInteractionR4Goal(state *app.WorkflowState, refs []app.ResourceRef) {
	if state.Browser.Goal != nil {
		return
	}
	_, snapshot, _ := BrowserSnapshotRefs(refs)
	actionCap := BrowserInteractionR4ActionCap(state)
	state.Browser.Goal = &app.BrowserGoalContract{
		GoalID: "browser_goal_" + state.Intent.SourceTurnID, SchemaVersion: app.BrowserGoalContractSchemaVersion,
		OwnerGoal:        state.Route.Slots.Query,
		RequiredCriteria: []string{strings.TrimSpace(state.Route.Slots.Query)},
		ForbiddenEffects: []string{"credential_entry", "captcha", "payment", "purchase", "upload", "download", "deletion", "external_send", "publish", "logout", "authorization"},
		Target:           state.Browser.Target, MaxClicks: actionCap, MaxActions: actionCap,
		CreatedFromSnapshotID: snapshot.Ref, CreatedAt: time.Now().UTC(),
	}
}

func recordBrowserInteractionAction(state *app.WorkflowState, node app.WorkflowNodeState, outcome app.ToolOutcome) {
	record := app.BrowserActionRecord{ToolCallID: outcome.ToolCallID, Operation: strings.TrimPrefix(outcome.Tool, "browser.")}
	for _, ref := range outcome.Refs {
		switch ref.Kind {
		case "browser_click":
			record.Operation = firstNonEmptyString(ref.Attributes["operation"], "click")
			record.ElementRef = ref.Ref
			record.SnapshotID = ref.Attributes["snapshot_id"]
			record.PageID = ref.Attributes["page_id"]
		case "browser_draft":
			record.Operation = firstNonEmptyString(ref.Attributes["operation"], record.Operation)
			record.ElementRef = ref.Ref
			record.SnapshotID = ref.Attributes["snapshot_id"]
			record.PageID = ref.Attributes["page_id"]
			record.Role = ref.Attributes["role"]
			record.AccessibleName = ref.Attributes["name"]
			record.FormContext = ref.Attributes["container"]
			record.ValueDigest = ref.Attributes["value_digest"]
		}
	}
	if record.Operation == "click_point" {
		// A position click is named by what the screenshot showed there.
		for _, ref := range node.OutcomeRefs {
			if ref.Kind == "browser_visual_point" {
				record.Role = "visual point"
				record.AccessibleName = firstNonEmptyString(ref.Attributes["label"], ref.Attributes["target"])
			}
		}
	}
	if record.Operation == "click" {
		for _, ref := range CurrentBrowserSnapshotRefs(node.OutcomeRefs) {
			if ref.Kind == "browser_element" && ref.Ref == record.ElementRef {
				record.Role = ref.Attributes["role"]
				record.AccessibleName = ref.Attributes["name"]
				record.FormContext = ref.Attributes["container"]
			}
		}
	}
	state.Browser.Actions = append(state.Browser.Actions, record)
}

func lastBrowserAction(state *app.WorkflowState) (app.BrowserActionRecord, bool) {
	if state == nil || state.Browser == nil || len(state.Browser.Actions) == 0 {
		return app.BrowserActionRecord{}, false
	}
	return state.Browser.Actions[len(state.Browser.Actions)-1], true
}

// recordBrowserActionRejection keeps the refused action for the next action
// step, described by the control's role, name and accepted actions in the
// snapshot the action named.
func recordBrowserActionRejection(state *app.WorkflowState, node app.WorkflowNodeState, outcome app.ToolOutcome) {
	rejection := app.BrowserActionRejection{Operation: strings.TrimPrefix(outcome.Tool, "browser."), Reason: string(app.ToolErrorBrowserActionTargetMismatch)}
	for _, ref := range outcome.Refs {
		if ref.Kind == "browser_action_rejection" {
			rejection.ElementRef = ref.Ref
			rejection.Operation = firstNonEmptyString(ref.Attributes["operation"], rejection.Operation)
		}
	}
	for _, ref := range CurrentBrowserSnapshotRefs(node.OutcomeRefs) {
		if ref.Kind == "browser_element" && ref.Ref == rejection.ElementRef {
			rejection.Role = ref.Attributes["role"]
			rejection.AccessibleName = ref.Attributes["name"]
			rejection.Accepts = ref.Attributes["accepts"]
		}
	}
	state.Browser.LastRejection = &rejection
}

func browserActionRejectionSummary(state *app.WorkflowState) string {
	if state == nil || state.Browser == nil || state.Browser.LastRejection == nil {
		return ""
	}
	rejection := state.Browser.LastRejection
	control := strings.TrimSpace(rejection.Role + " " + strconv.Quote(rejection.AccessibleName))
	text := "Runtime refused the previous choice before it reached the page: browser." + rejection.Operation + " on " + control
	if rejection.Accepts != "" {
		text += ", which accepts only " + rejection.Accepts
	}
	return text + ". Choose again from the current snapshot: pick a control whose accepts list contains the action you need."
}

// validatedBrowserActionSummaries describes each validated action by kind
// and control, never by a filled value.
func validatedBrowserActionSummaries(state *app.WorkflowState) []string {
	if state == nil || state.Browser == nil {
		return nil
	}
	out := []string{}
	for _, action := range state.Browser.Actions {
		if !action.Validated {
			continue
		}
		out = append(out, strings.TrimSpace(action.Operation+" on "+strings.TrimSpace(action.Role+" "+strconv.Quote(action.AccessibleName))))
	}
	return out
}

func browserInteractionR4HasTransition(state *app.WorkflowState, id app.TransitionID) bool {
	for _, node := range state.Plan.Nodes {
		for _, transition := range node.Transitions {
			if transition.ID == id {
				return true
			}
		}
	}
	return false
}

// recordLastBrowserActionRoute keeps the origin of the page the newest
// action reached; it becomes the run's route once the action is validated.
func recordLastBrowserActionRoute(state *app.WorkflowState, liveURL string) {
	if state == nil || state.Browser == nil || len(state.Browser.Actions) == 0 {
		return
	}
	state.Browser.Actions[len(state.Browser.Actions)-1].RouteOrigin = app.BrowserURLOrigin(liveURL)
}

func MarkLastBrowserActionValidated(state *app.WorkflowState) {
	if state == nil || state.Browser == nil || len(state.Browser.Actions) == 0 {
		return
	}
	state.Browser.Actions[len(state.Browser.Actions)-1].Validated = true
}

// browserInteractionR4HasUnfilledRequestedControl keeps a satisfied verdict
// from finishing while a fillable control the owner named has no recorded
// fill. A run without an owner request has nothing to compare and trusts the
// verdict, which the visible re-assessment still checks.
func browserInteractionR4HasUnfilledRequestedControl(state *app.WorkflowState, refs []app.ResourceRef) bool {
	if state == nil || state.Browser == nil || strings.TrimSpace(state.Route.Slots.Query) == "" {
		return false
	}
	return browserFormDraftHasRequestedIncompleteControl(state, refs)
}
