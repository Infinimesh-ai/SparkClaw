package browser

import (
	"net/url"
	"strings"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

const browserWorkflowRevision3 = 3
const BrowserResultPresentationReason = "workflow_result_presentation"
const BrowserSnapshotSettleRetryLimit = 2

// Browser revision-2 stage names. The frozen plan table, the direct-stage
// dispatch, the direct-argument and assessment switches, the collaborative
// stage-context list, and the login-handoff reset all reference these
// constants; never restate a stage as a string literal.
const (
	browserStageHealthCheck           = "health_check"
	browserStageDiscoverTarget        = "discover_target"
	browserStageIdentifyTarget        = "identify_target"
	BrowserStageScanTabs              = "scan_tabs"
	browserStageFocusExisting         = "focus_existing"
	browserStageNavigateBlank         = "navigate_blank"
	browserStageOpenNew               = "open_new"
	browserStageSettleHidden          = "settle_hidden"
	BrowserStageSnapshotHidden        = "snapshot_hidden"
	browserStagePresentVisible        = "present_visible"
	browserStageSettleVisible         = "settle_visible"
	browserStageSnapshotVisible       = "snapshot_visible"
	BrowserStageAssessGoalInitial     = "assess_goal_initial"
	browserStageChooseAndClick        = "choose_and_click"
	BrowserStageSettleAfterAction     = "settle_after_action"
	BrowserStageSnapshotAfterAction   = "snapshot_after_action"
	BrowserStageValidateTransition    = "validate_transition"
	BrowserStageAssessGoalAfterAction = "assess_goal_after_action"
	BrowserStageVisualInspect         = "visual_inspect_hidden"
	BrowserStageAssessGoalVisible     = "assess_goal_visible"
)

type BrowserAutomationProfile struct{ loginHandoff }

func (BrowserAutomationProfile) ID() app.WorkflowID           { return app.WorkflowBrowserAutomation }
func (BrowserAutomationProfile) Revision() int                { return browserWorkflowRevision3 }
func (BrowserAutomationProfile) Capability() app.CapabilityID { return app.CapabilityBrowserAutomation }
func (BrowserAutomationProfile) RoutingSemantics() workflowRoutingSemantics {
	return workflowRoutingSemantics{Variants: []workflowRoutingVariant{{
		Key: "open", ClarifyLabel: workflowClarifyLabel{ZH: "打开并展示网页", EN: "Open and show a web page"}, Route: workflowRouteTemplate{Operation: app.RouteOperationOpen},
		EmbedTexts: []string{
			"打开 https://example.com", "访问苹果官网", "Open this URL in the browser", "切换到已打开的项目页面",
			"帮我打开 B 站首页", "在浏览器里打开知乎", "Bring up the docs site I opened earlier",
		},
		TreeDescription: "Open, or bring to the front, exactly one explicit URL, registered destination, or named public website in the managed browser and show it. It does not read, click, type, or log in.",
		HardNegatives:   []string{"点击网页按钮", "打开QQ邮箱的草稿箱", "打开邮箱收件箱", "在网站里搜索商品", "查询官网价格", "登录这个网站", "打开本地文档", "总结这个网页的内容"},
	}}}
}
func (BrowserAutomationProfile) Finalization() workflowFinalizationMode {
	return workflowFinalizationGrounded
}
func (p BrowserAutomationProfile) Resolve(route app.RouteDecision, sourceTurnID string) (app.IntentEnvelope, app.WorkflowPlan, error) {
	intent := singleObjectiveIntent(sourceTurnID, app.IntentDomainWeb, app.IntentOperationAutomate,
		browserRouteIntentTarget(route), app.DataScopePublic)
	plan := BrowserRevision2Plan(p.ID(), p.Revision(), false)
	if browserVisualReason(route) != "" {
		browserRevision2EnableVisualInspection(&plan)
	}
	return intent, plan, nil
}
func (BrowserAutomationProfile) Prepare(state *app.WorkflowState) (workflowPreparation, error) {
	ensureBrowserWorkflowState(state)
	return workflowPreparation{}, nil
}
func (BrowserAutomationProfile) Assess(state *app.WorkflowState, outcome app.ToolOutcome) app.NodeAssessment {
	return assessBrowserRevision2(state, outcome, false)
}
func (BrowserAutomationProfile) StageContext(state *app.WorkflowState) workflowStageContext {
	return browserRevision2StageContext(state, false)
}
func (BrowserAutomationProfile) TransitionInstruction(_ app.ToolOutcome, assessment app.NodeAssessment) string {
	return browserRevision2TransitionInstruction(assessment)
}
func (BrowserAutomationProfile) DirectStage(state *app.WorkflowState) bool {
	return browserRevision2DirectStage(state, false)
}
func (BrowserAutomationProfile) DirectStageArguments(state *app.WorkflowState) map[string]any {
	return browserRevision2DirectArguments(state)
}

func browserRouteIntentTarget(route app.RouteDecision) app.TargetRef {
	switch route.Slots.TargetKind {
	case string(app.TargetKindPublicNamedTarget):
		return app.TargetRef{Kind: app.TargetKindPublicNamedTarget, Ref: route.Slots.TargetRef}
	case string(app.TargetKindBrowserCurrentTab):
		return app.TargetRef{Kind: app.TargetKindBrowserCurrentTab, Ref: route.Slots.TargetRef}
	default:
		return app.TargetRef{Kind: app.TargetKindExplicitURL, Ref: route.Slots.TargetRef}
	}
}
func BrowserRevision2Plan(id app.WorkflowID, revision int, interaction bool) app.WorkflowPlan {
	nodeID := app.WorkflowNodeID("browser_result")
	scope := BrowserRevision2Scope(interaction)
	transitions := []app.ScopeTransition{
		browserRevision2Transition("health_ready", BrowserStageScanTabs, app.OutcomeSignalBrowserHealthy, 1, scope),
		browserRevision2Transition("reuse_existing", browserStageFocusExisting, app.OutcomeSignalTargetTabExists, 1, scope),
		browserRevision2Transition("reuse_blank", browserStageNavigateBlank, app.OutcomeSignalTargetTabBlank, 1, scope),
		browserRevision2Transition("open_missing", browserStageOpenNew, app.OutcomeSignalTargetTabMissing, 1, scope),
		// Presentation also uses browser.open, so its assessment-specific signal
		// must be considered before the generic open outcome.
		browserRevision2Transition("visible_opened", browserStageSettleVisible, app.OutcomeSignalPresentationOpened, 2, scope),
		browserRevision2Transition("focus_acquired", browserStageSettleHidden, app.OutcomeSignalFocusCompleted, 1, scope),
		browserRevision2Transition("open_acquired", browserStageSettleHidden, app.OutcomeSignalOpenCompleted, 2, scope),
		browserRevision2Transition("navigate_acquired", browserStageSettleHidden, app.OutcomeSignalNavigateCompleted, 1, scope),
		browserRevision2Transition("hidden_settled", BrowserStageSnapshotHidden, app.OutcomeSignalHiddenTargetSettled, 4, scope),
		browserRevision2Transition("visible_settled", browserStageSnapshotVisible, app.OutcomeSignalVisibleTargetSettled, 2, scope),
		browserRevision2Transition("hidden_snapshot_drifted", browserStageSettleHidden, app.OutcomeSignalHiddenSnapshotDrifted, BrowserSnapshotSettleRetryLimit, scope),
		browserRevision2Transition("visible_snapshot_drifted", browserStageSettleVisible, app.OutcomeSignalVisibleSnapshotDrifted, BrowserSnapshotSettleRetryLimit, scope),
	}
	if !interaction {
		transitions = append(transitions,
			browserRevision2Transition("hidden_validated", browserStagePresentVisible, app.OutcomeSignalTargetValidated, 1, scope),
		)
	}
	stageCapabilities := []app.StageCapabilityRule{
		{Stage: browserStageHealthCheck, Capabilities: []string{app.ToolCapabilityBrowserHealth}},
		{Stage: BrowserStageScanTabs, Capabilities: []string{app.ToolCapabilityBrowserListTabs}},
		{Stage: browserStageFocusExisting, Capabilities: []string{app.ToolCapabilityBrowserFocus}},
		{Stage: browserStageNavigateBlank, Capabilities: []string{app.ToolCapabilityBrowserNavigate}},
		{Stage: browserStageOpenNew, Capabilities: []string{app.ToolCapabilityBrowserOpen}},
		{Stage: browserStageSettleHidden, Capabilities: []string{app.ToolCapabilityBrowserWait}},
		{Stage: BrowserStageSnapshotHidden, Capabilities: []string{app.ToolCapabilityBrowserSnapshot}},
		{Stage: browserStagePresentVisible, Capabilities: []string{app.ToolCapabilityBrowserOpen}},
		{Stage: browserStageSettleVisible, Capabilities: []string{app.ToolCapabilityBrowserWait}},
		{Stage: browserStageSnapshotVisible, Capabilities: []string{app.ToolCapabilityBrowserSnapshot}},
	}
	bindings := []app.ArgumentBinding{
		{Capability: app.ToolCapabilityBrowserFocus, Argument: "page_id", ResourceKind: "browser_tab", Source: app.ArgumentBindingOutcomeRef},
		{Capability: app.ToolCapabilityBrowserOpen, Argument: "url", ResourceKind: "url", Source: app.ArgumentBindingIntentTarget, TargetKinds: []app.TargetKind{app.TargetKindExplicitURL}},
		{Capability: app.ToolCapabilityBrowserOpen, Argument: "url", ResourceKind: "browser_result_url", Source: app.ArgumentBindingOutcomeRef},
		{Capability: app.ToolCapabilityBrowserNavigate, Argument: "url", ResourceKind: "url", Source: app.ArgumentBindingIntentTarget, TargetKinds: []app.TargetKind{app.TargetKindExplicitURL}},
		{Capability: app.ToolCapabilityBrowserNavigate, Argument: "page_id", ResourceKind: "browser_tab", Source: app.ArgumentBindingOutcomeRef},
		{Capability: app.ToolCapabilityBrowserWait, Argument: "page_id", ResourceKind: "browser_page", Source: app.ArgumentBindingOutcomeRef},
		{Capability: app.ToolCapabilityBrowserSnapshot, Argument: "page_id", ResourceKind: "browser_page", Source: app.ArgumentBindingOutcomeRef},
	}
	if interaction {
		transitions = append(transitions,
			browserRevision2Transition("assess_initial", BrowserStageAssessGoalInitial, app.OutcomeSignalTargetValidated, 1, scope),
			browserRevision2Transition("initial_needs_action", browserStageChooseAndClick, app.OutcomeSignalInteractionProgress, 1, scope),
			browserRevision2Transition("click_recorded", BrowserStageSettleAfterAction, app.OutcomeSignalClickCompleted, browserInteractionMaxClicks, scope),
			browserRevision2Transition("action_settled", BrowserStageSnapshotAfterAction, app.OutcomeSignalActionTargetSettled, browserInteractionMaxClicks, scope),
			browserRevision2Transition("action_snapshot_drifted", BrowserStageSettleAfterAction, app.OutcomeSignalActionSnapshotDrifted, BrowserSnapshotSettleRetryLimit, scope),
			browserRevision2Transition("validate_transition", BrowserStageValidateTransition, app.OutcomeSignalInteractionVerificationRequired, browserInteractionMaxClicks, scope),
			browserRevision2Transition("assess_after_action", BrowserStageAssessGoalAfterAction, app.OutcomeSignalTargetValidated, browserInteractionMaxClicks, scope),
			browserRevision2Transition("continue_interaction", browserStageChooseAndClick, app.OutcomeSignalInteractionProgress, browserInteractionMaxClicks-1, scope),
			browserRevision2Transition("goal_satisfied", browserStagePresentVisible, app.OutcomeSignalInteractionGoalSatisfied, 2, scope),
			browserRevision2Transition("assess_visible", BrowserStageAssessGoalVisible, app.OutcomeSignalPresentationValidated, 1, scope),
		)
		stageCapabilities = append(stageCapabilities,
			app.StageCapabilityRule{Stage: BrowserStageAssessGoalInitial, Capabilities: []string{app.ToolCapabilityBrowserGoalAssess}},
			app.StageCapabilityRule{Stage: browserStageChooseAndClick, Capabilities: []string{app.ToolCapabilityBrowserClick}},
			app.StageCapabilityRule{Stage: BrowserStageSettleAfterAction, Capabilities: []string{app.ToolCapabilityBrowserWait}},
			app.StageCapabilityRule{Stage: BrowserStageSnapshotAfterAction, Capabilities: []string{app.ToolCapabilityBrowserSnapshot}},
			app.StageCapabilityRule{Stage: BrowserStageValidateTransition, Capabilities: []string{app.ToolCapabilityBrowserTransitionValidate}},
			app.StageCapabilityRule{Stage: BrowserStageAssessGoalAfterAction, Capabilities: []string{app.ToolCapabilityBrowserGoalAssess}},
			app.StageCapabilityRule{Stage: BrowserStageAssessGoalVisible, Capabilities: []string{app.ToolCapabilityBrowserGoalAssess}},
		)
		bindings = append(bindings,
			app.ArgumentBinding{Capability: app.ToolCapabilityBrowserClick, Argument: "page_id", ResourceKind: "browser_page", Source: app.ArgumentBindingOutcomeRef},
			app.ArgumentBinding{Capability: app.ToolCapabilityBrowserClick, Argument: "snapshot_id", ResourceKind: "browser_snapshot", Source: app.ArgumentBindingOutcomeRef},
			app.ArgumentBinding{Capability: app.ToolCapabilityBrowserClick, Argument: "uid", ResourceKind: "browser_element", Source: app.ArgumentBindingOutcomeRef},
			app.ArgumentBinding{Capability: app.ToolCapabilityBrowserTransitionValidate, Argument: "before_snapshot_id", ResourceKind: "browser_before_snapshot", Source: app.ArgumentBindingOutcomeRef},
			app.ArgumentBinding{Capability: app.ToolCapabilityBrowserTransitionValidate, Argument: "after_snapshot_id", ResourceKind: "browser_after_snapshot", Source: app.ArgumentBindingOutcomeRef},
			app.ArgumentBinding{Capability: app.ToolCapabilityBrowserTransitionValidate, Argument: "element_ref", ResourceKind: "browser_click", Source: app.ArgumentBindingOutcomeRef},
			app.ArgumentBinding{Capability: app.ToolCapabilityBrowserGoalAssess, Argument: "snapshot_id", ResourceKind: "browser_snapshot", Source: app.ArgumentBindingOutcomeRef},
		)
	}
	return app.WorkflowPlan{
		SchemaVersion: 1, ProfileID: id, ProfileRevision: revision,
		InitialNodeIDs: []app.WorkflowNodeID{nodeID}, Completion: app.CompletionEvidence,
		Nodes: []app.WorkflowNode{{
			ID: nodeID, InitialStage: browserStageHealthCheck,
			Goal:         app.NodeGoal{ObjectiveIDs: []string{"objective_1"}, Summary: "Produce one settled and verified visible browser result", Completion: app.CompletionEvidence},
			InitialScope: scope, Transitions: transitions, ArgumentBindings: bindings,
			StageCapabilities: stageCapabilities,
			AllowedRisks:      []app.RiskLevel{app.RiskRead, app.RiskDraft}, MaxAttempts: 32,
		}},
	}
}

func browserRevision2EnableVisualInspection(plan *app.WorkflowPlan) {
	if plan == nil || len(plan.Nodes) != 1 {
		return
	}
	node := &plan.Nodes[0]
	addRequirement := func(scope *app.CapabilityScope) {
		if scope == nil {
			return
		}
		for _, requirement := range scope.Requirements {
			if requirement.Name == app.ToolCapabilityBrowserVisualInspect {
				return
			}
		}
		scope.Requirements = append(scope.Requirements, app.CapabilityRequirement{Name: app.ToolCapabilityBrowserVisualInspect})
	}
	addRequirement(&node.InitialScope)
	for index := range node.Transitions {
		transition := &node.Transitions[index]
		if transition.Replace != nil {
			addRequirement(transition.Replace)
		}
		if transition.NextStage == browserStagePresentVisible {
			transition.NextStage = BrowserStageVisualInspect
		}
	}
	visualScope := node.InitialScope
	node.Transitions = append(node.Transitions,
		browserRevision2Transition("visual_inspected", browserStagePresentVisible, app.OutcomeSignalVisualEvidenceAvailable, 1, visualScope),
	)
	node.StageCapabilities = append(node.StageCapabilities,
		app.StageCapabilityRule{Stage: BrowserStageVisualInspect, Capabilities: []string{app.ToolCapabilityBrowserVisualInspect}},
	)
	node.ArgumentBindings = append(node.ArgumentBindings,
		app.ArgumentBinding{Capability: app.ToolCapabilityBrowserVisualInspect, Argument: "page_id", ResourceKind: "browser_page", Source: app.ArgumentBindingOutcomeRef},
		app.ArgumentBinding{Capability: app.ToolCapabilityBrowserVisualInspect, Argument: "snapshot_id", ResourceKind: "browser_snapshot", Source: app.ArgumentBindingOutcomeRef},
		app.ArgumentBinding{Capability: app.ToolCapabilityBrowserVisualInspect, Argument: "session_generation", ResourceKind: "browser_snapshot", Source: app.ArgumentBindingOutcomeRef, SourceKey: "session_generation"},
		app.ArgumentBinding{Capability: app.ToolCapabilityBrowserVisualInspect, Argument: "page_generation", ResourceKind: "browser_snapshot", Source: app.ArgumentBindingOutcomeRef, SourceKey: "page_generation"},
		app.ArgumentBinding{Capability: app.ToolCapabilityBrowserVisualInspect, Argument: "snapshot_digest", ResourceKind: "browser_snapshot", Source: app.ArgumentBindingOutcomeRef, SourceKey: "digest"},
	)
}

func browserVisualReason(route app.RouteDecision) string {
	if route.Facts == nil {
		return ""
	}
	switch reason := strings.TrimSpace(route.Facts["browser_visual_reason"]); reason {
	case "owner_requested":
		return reason
	default:
		return ""
	}
}

func BrowserRevision2Scope(interaction bool) app.CapabilityScope {
	requirements := []app.CapabilityRequirement{
		{Name: app.ToolCapabilityBrowserHealth},
		{Name: app.ToolCapabilityBrowserListTabs},
		{Name: app.ToolCapabilityBrowserFocus},
		{Name: app.ToolCapabilityBrowserOpen},
		{Name: app.ToolCapabilityBrowserNavigate},
		{Name: app.ToolCapabilityBrowserWait},
		{Name: app.ToolCapabilityBrowserSnapshot},
	}
	if interaction {
		requirements = append(requirements,
			app.CapabilityRequirement{Name: app.ToolCapabilityBrowserClick},
			app.CapabilityRequirement{Name: app.ToolCapabilityBrowserTransitionValidate},
			app.CapabilityRequirement{Name: app.ToolCapabilityBrowserGoalAssess},
		)
	}
	return app.CapabilityScope{MaterializeAll: true, Requirements: requirements}
}

// BrowserHandoffPreservedTransitions names the plan-table transitions that
// meter the bounded click budget. A login handoff resets the node for a fresh
// hidden acquisition and re-arms every other transition budget so the replay
// can repeat settling, snapshots, and presentation — but consumed click
// accounting must survive the reset or a handoff would widen the interaction
// budget.
var BrowserHandoffPreservedTransitions = map[app.TransitionID]bool{
	"click_recorded":            true,
	"action_settled":            true,
	"validate_transition":       true,
	"assess_after_action":       true,
	"continue_interaction":      true,
	"draft_action_recorded":     true,
	"draft_action_settled":      true,
	"draft_assess_after_action": true,
	"draft_continue":            true,
	// browser.interaction r4 meters clicks and fills together.
	"action_recorded": true,
	"validate_action": true,
	"continue_action": true,
}

func browserRevision2Transition(id, stage string, signal app.OutcomeSignal, max int, scope app.CapabilityScope) app.ScopeTransition {
	return app.ScopeTransition{
		ID: app.TransitionID(id), NextStage: stage,
		On: app.TransitionPredicate{
			OutcomeSignals: []app.OutcomeSignal{signal},
			Assessments:    []app.AssessmentStatus{app.AssessmentNeedsMoreEvidence},
		},
		Replace: &scope, MaxActivations: max,
	}
}

func ensureBrowserWorkflowState(state *app.WorkflowState) {
	if state == nil || state.Browser != nil {
		return
	}
	state.Browser = &app.BrowserWorkflowState{
		SchemaVersion: app.BrowserWorkflowStateSchemaVersion,
		Target:        browserTargetDescriptor(state.Route),
	}
}

func browserTargetDescriptor(route app.RouteDecision) app.BrowserTargetDescriptor {
	if route.Slots.TargetKind == string(app.TargetKindBrowserCurrentTab) {
		return app.BrowserTargetDescriptor{TargetKind: app.BrowserTargetCurrentTab}
	}
	if route.Slots.TargetKind == string(app.TargetKindPublicNamedTarget) {
		return app.BrowserTargetDescriptor{
			TargetKind: app.BrowserTargetInfoSearch, TargetPhrase: strings.TrimSpace(route.Slots.TargetRef),
			QueryProvenance: app.BrowserQueryOwnerSupplied,
		}
	}
	target := NormalizeBrowserURL(route.Slots.TargetRef)
	parsed, _ := url.Parse(target)
	descriptor := app.BrowserTargetDescriptor{
		TargetKind:      app.BrowserTargetExplicitURL,
		CanonicalURL:    target,
		RoutePath:       parsed.EscapedPath(),
		RouteFragment:   parsed.Fragment,
		QueryProvenance: app.BrowserQueryOwnerSupplied,
		RedactedURL:     target,
	}
	if destination := strings.TrimSpace(route.Facts["browser_destination"]); destination != "" {
		descriptor.TargetKind = app.BrowserTargetRegisteredDestination
		descriptor.DestinationID = destination
		descriptor.QueryProvenance = app.BrowserQueryDestinationStatic
	}
	if route.Facts[WebsiteURLSourceFact] == "model" {
		descriptor.QueryProvenance = app.BrowserQueryProviderVolatile
	}
	return descriptor
}

func browserRevision2DirectStage(state *app.WorkflowState, interaction bool) bool {
	stage := BrowserActiveStage(state)
	switch stage {
	case browserStageDiscoverTarget, browserStageIdentifyTarget, browserStageHealthCheck, BrowserStageScanTabs, browserStageFocusExisting, browserStageNavigateBlank, browserStageOpenNew,
		browserStageSettleHidden, BrowserStageSnapshotHidden, BrowserStageVisualInspect, browserStagePresentVisible, browserStageSettleVisible, browserStageSnapshotVisible:
		return true
	case BrowserStageSettleAfterAction, BrowserStageSnapshotAfterAction, BrowserStageValidateTransition:
		return interaction
	default:
		return false
	}
}

func browserRevision2DirectArguments(state *app.WorkflowState) map[string]any {
	stage := BrowserActiveStage(state)
	args := map[string]any{}
	switch stage {
	case browserStageDiscoverTarget:
		if state != nil {
			args["query"] = state.Route.Slots.TargetRef
			args["max_results"] = 5
		}
	case browserStageSettleHidden, browserStageSettleVisible, BrowserStageSettleAfterAction:
		args["mode"] = "stable_state"
		args["require_url_stable"] = true
		args["require_ready_state"] = true
		args["allow_no_change"] = stage != BrowserStageSettleAfterAction
		if state != nil && state.Browser != nil {
			expectedURL := state.Browser.Target.CanonicalURL
			if stage == browserStageSettleVisible && state.Browser.Result != nil &&
				state.Browser.Result.Target.CanonicalURL != "" {
				expectedURL = state.Browser.Result.Target.CanonicalURL
			}
			if expectedURL != "" && stage != BrowserStageSettleAfterAction {
				args["expected_url"] = expectedURL
			}
			if state.Browser.Target.TargetKind != "" {
				args["target_kind"] = string(state.Browser.Target.TargetKind)
			}
		}
		if stage == BrowserStageSettleAfterAction && state != nil && len(state.ActiveNodeIDs) == 1 {
			node := state.Nodes[state.ActiveNodeIDs[0]]
			for _, ref := range CurrentBrowserSnapshotRefs(node.OutcomeRefs) {
				if ref.Kind == "browser_snapshot" {
					args["before_digest"] = ref.Attributes["content_digest"]
					args["session_generation"] = BrowserRefGeneration(ref)
				}
			}
		}
	case BrowserStageSnapshotHidden, BrowserStageSnapshotAfterAction, browserStageSnapshotVisible:
		if state != nil && state.Route.Slots.Query != "" {
			args["interaction_goal"] = state.Route.Slots.Query
		}
	case browserStagePresentVisible:
		args["reason"] = BrowserResultPresentationReason
	case BrowserStageVisualInspect:
		args["reason"] = browserVisualReason(state.Route)
		args["question"] = state.Route.Slots.Query
	case BrowserStageValidateTransition:
		args["schema_version"] = 2
	}
	return args
}

func browserRevision2StageContext(state *app.WorkflowState, interaction bool) workflowStageContext {
	stage := BrowserActiveStage(state)
	mode := "autonomous"
	if stage == browserStagePresentVisible || stage == browserStageSettleVisible || stage == browserStageSnapshotVisible || stage == BrowserStageAssessGoalVisible {
		mode = "collaborative"
	}
	reason := "workflow_stage: " + stage + ". Structural browser stages are Runtime-owned and every page action is followed by stable settle and a fresh snapshot."
	if interaction && strings.HasPrefix(stage, BrowserStageAssessGoalPrefix) {
		reason += " Assess the frozen owner goal independently and cite only refs from the bound current snapshot."
		switch stage {
		case BrowserStageAssessGoalInitial:
			reason += " A matching clickable control proves only that a next action is available, not that its destination or effect is already active. Return progress when the evidence only offers that control. Return success only when explicit current or selected state or destination-specific rendered content proves the requested effect already holds, with any current route consistent with that evidence; a route alone is insufficient."
		case BrowserStageAssessGoalAfterAction:
			reason += " Runtime has already validated that the cited click produced a new rendered-content digest. Decide whether that verified transition and the current route/snapshot evidence semantically satisfy the goal; return progress only when another distinct action is still required, and never retry the same semantic control merely because it remains in navigation. Do not require raw body text or an explicit selected marker when the bounded projection and verified transition otherwise prove the requested destination."
		case BrowserStageAssessGoalVisible:
			reason += " Runtime has already verified the hidden result, transferred its profile, settled the visible rendered content, and revalidated the result route. Confirm that the current visible snapshot remains semantically consistent with that verified result and preserve the verified result unless the visible snapshot contradicts it; do not demote it merely because the bounded projection exposes the matching destination as a control."
		}
	}
	stageContext := workflowStageContextForState(state, "browse", "web", "public", mode, reason)
	switch stage {
	case BrowserStageAssessGoalInitial, browserStageChooseAndClick, BrowserStageAssessGoalAfterAction, BrowserStageAssessGoalVisible:
		stageContext.EvidenceRequirements = []workflowEvidenceRequirement{{
			ResourceKind: "browser_snapshot", Mode: workflowEvidenceStructured, MaxBytes: 8000,
		}}
	}
	if interaction {
		stageContext.EstimatedRisk = app.RiskDraft
	}
	return stageContext
}
