package browser

import (
	"errors"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	toolbrowser "github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub/browser"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolspec"
)

// browser.interaction revision 5 is a step loop: after the target page is
// acquired, every model step reads the latest complete snapshot and picks
// one action (click, type, select), browser.finish, or browser.request_user.
// Each page action is followed by settle and a fresh snapshot, and the next
// step decides on it; there is no per-action model validation or
// assessment. A step that needs the owner (a sign-in, a sensitive field, an
// action that cannot be undone, or a choice the request does not settle)
// pauses the run in the approval box; the owner does it themselves and the
// box's decision resumes the run on a fresh snapshot or cancels it. Runtime
// keeps its structural checks and its guards: a guard hit becomes the same
// owner request instead of a failure.
const BrowserInteractionRevision5 = app.BrowserWorkflowRevision5

// BrowserActionTargetCorrectionLimit bounds how often one run may choose
// again after Runtime refused an action whose control does not accept it.
// Nothing reaches the page on a refusal, so a correction costs one model
// step and no browser action.
const BrowserActionTargetCorrectionLimit = 2

const BrowserActionTargetCorrectedTransition = "action_target_corrected"

// browserActionRecordedTransition meters page actions; its activation bound
// is the action cap frozen into the plan.
const browserActionRecordedTransition = "action_recorded"

// BrowserStageAct is the step loop's model stage.
const BrowserStageAct = "act"

// BrowserStageActAtLimit is the last step once the action cap is used up:
// the model may only finish or hand the rest to the owner.
const BrowserStageActAtLimit = "act_at_limit"

// BrowserStageActVisual is the act step on a snapshot that shows a page area
// or widget it cannot name (BrowserSnapshotVisualSurfaces): the act step plus
// browser.visual_locate. Every other snapshot leads to the plain act step, so
// ordinary pages keep the plain step's tools, prompt and cost.
const BrowserStageActVisual = "act_visual"

// BrowserStageActAfterLocate is the step after a browser.visual_locate whose
// screenshot did not show the target: the page offers it neither in the
// snapshot nor on screen, so the step may only finish or hand the target to
// the owner, never click something else in its place.
const BrowserStageActAfterLocate = "act_after_locate"

// The screenshot fallback (plans resolved for a Fast lane model with an
// image point space): a step that finds no control for its target in the
// snapshot calls browser.visual_locate; Runtime clicks the located point by
// the snapshot control that covers it, or by position when none does.
const (
	BrowserStageClickLocatedControl = "click_located_control"
	BrowserStageClickLocatedPoint   = "click_located_point"
)

// BrowserInteractionLoopProfile is browser.interaction revision 5.
type BrowserInteractionLoopProfile struct{ loginHandoff }

func (BrowserInteractionLoopProfile) ID() app.WorkflowID { return app.WorkflowBrowserInteraction }
func (BrowserInteractionLoopProfile) Revision() int      { return BrowserInteractionRevision5 }
func (BrowserInteractionLoopProfile) Capability() app.CapabilityID {
	return app.CapabilityBrowserInteraction
}
func (BrowserInteractionLoopProfile) Finalization() workflowFinalizationMode {
	return workflowFinalizationGrounded
}

// HandoffApproval asks the owner through the approval box
// (workflowprofile.ApprovalHandoffProfile).
func (BrowserInteractionLoopProfile) HandoffApproval(block app.BrowserLoginBlock) (string, string) {
	return BrowserHandoffApprovalSummary(block), BrowserHandoffApprovalReason(block)
}

func (BrowserInteractionLoopProfile) RoutingSemantics() workflowRoutingSemantics {
	return workflowRoutingSemantics{Variants: []workflowRoutingVariant{{
		Key: "interact", ClarifyLabel: workflowClarifyLabel{ZH: "在网页中点击或填写", EN: "Click or fill in on the page"}, Route: workflowRouteTemplate{Operation: app.RouteOperationInteract},
		EmbedTexts: []string{
			"点击当前页面的下一步", "打开QQ邮箱的草稿箱", "Click the Learn more button on https://example.com",
			"把页面上的“查看更多”展开", "Switch to the second tab on this page",
			"在当前网页的姓名栏填写张三", "把官网联系表单的主题选成技术支持", "Fill the visible message field with this text",
			"打开报名页面，填上我的名字然后点下一步", "在搜索框输入苹果并点击搜索",
		},
		TreeDescription: "Inspect one managed browser page and complete one bounded goal by clicking, typing into ordinary fields and selecting options, in any order and combination, including entering a section inside a site, searching and submitting an ordinary form. Sign-in, payment or irreversible steps met on the way go to the owner; a goal that is itself a login, purchase, upload or deletion is unsupported.",
		HardNegatives:   []string{"打开这个网址", "输入用户名并登录", "输入密码登录", "查询网站上的最新价格", "点击文档里的链接", "购买这个商品", "发送这封邮件", "编辑本地文档"},
	}}}
}

// RouteFacts implements workflowprofile.RouteFactsProfile.
func (BrowserInteractionLoopProfile) RouteFacts(content string) map[string]string {
	return screenshotRouteFacts(content)
}

func (p BrowserInteractionLoopProfile) Resolve(route app.RouteDecision, sourceTurnID string) (app.IntentEnvelope, app.WorkflowPlan, error) {
	return p.ResolveWithCapacity(route, sourceTurnID, workflowCapacity{})
}

func (p BrowserInteractionLoopProfile) ResolveWithCapacity(route app.RouteDecision, sourceTurnID string, capacity workflowCapacity) (app.IntentEnvelope, app.WorkflowPlan, error) {
	target := app.TargetRef{Kind: app.TargetKindBrowserCurrentTab, Ref: route.Slots.TargetRef}
	if route.Slots.TargetKind == "url" {
		target = app.TargetRef{Kind: app.TargetKindExplicitURL, Ref: route.Slots.TargetRef}
	} else if route.Slots.TargetKind == string(app.TargetKindPublicNamedTarget) {
		target = app.TargetRef{Kind: app.TargetKindPublicNamedTarget, Ref: route.Slots.TargetRef}
	}
	intent := singleObjectiveIntent(sourceTurnID, app.IntentDomainWeb, app.IntentOperationAutomate, target, app.DataScopePublic)
	plan := browserInteractionLoopPlan(BrowserInteractionActionCap(capacity), capacity.VisualPointing)
	if browserVisualReason(route) != "" {
		browserEnableVisualInspection(&plan)
	}
	return intent, plan, nil
}

// BrowserInteractionLoopBudget is the tool-call and stage budget of one
// run: three tool calls per action (act, settle, snapshot), the owner
// requests and target mismatches the model may correct, plus acquisition and
// presentation.
func BrowserInteractionLoopBudget(actionCap int) int {
	return min(maxWorkflowStageCap, 3*actionCap+BrowserActionTargetCorrectionLimit+20)
}

func (BrowserInteractionLoopProfile) Prepare(state *app.WorkflowState) (workflowPreparation, error) {
	ensureBrowserWorkflowState(state)
	return workflowPreparation{}, nil
}

func (BrowserInteractionLoopProfile) TransitionInstruction(_ app.ToolOutcome, assessment app.NodeAssessment) string {
	return browserTransitionInstruction(assessment)
}

func (BrowserInteractionLoopProfile) DirectStage(state *app.WorkflowState) bool {
	switch BrowserActiveStage(state) {
	case BrowserStageClickLocatedControl, BrowserStageClickLocatedPoint:
		return true
	}
	return browserDirectStage(state, true)
}

func (BrowserInteractionLoopProfile) DirectStageArguments(state *app.WorkflowState) map[string]any {
	args := browserDirectArguments(state)
	switch BrowserActiveStage(state) {
	case BrowserStageSettleAfterAction:
		// No visible change is a normal result of an action (a focused
		// field, a refreshed list); the next step decides on it.
		args["allow_no_change"] = true
	case BrowserStageSnapshotHidden, BrowserStageSnapshotAfterAction, browserStageSnapshotVisible:
		args["all_controls"] = true
		if browserLoopVisualPointing(state) {
			// Control boxes serve the screenshot fallback's hit test only;
			// the step's projection never shows them.
			args["boxes"] = true
		}
	case BrowserStageClickLocatedControl:
		if point, ok := browserLoopLocatedPoint(state); ok {
			args["uid"] = point.Attributes["hit_ref"]
		}
	case browserStagePresentVisible:
		// browser.focus takes the finished page alone. Name it here: a tab
		// the opening scan saw is still among the node's refs, so binding
		// browser_tab alone is ambiguous once another tab was open.
		delete(args, "reason")
		if state.Browser != nil && state.Browser.Result != nil && state.Browser.Result.HiddenPageID != "" {
			args["page_id"] = state.Browser.Result.HiddenPageID
		}
	case browserStageSettleHidden:
		if browserLoopResumedMidway(state) {
			// The owner handed back a page past the frozen start page.
			delete(args, "expected_url")
		}
	}
	return args
}

// browserLoopResumedMidway reports a loop that resumes after the owner did
// a step on a page its actions had reached.
func browserLoopResumedMidway(state *app.WorkflowState) bool {
	return state != nil && state.Browser != nil && len(state.Browser.Actions) > 0
}

// selectBrowserLoopResumeTab picks the page the owner handed back: the one
// selected tab on the run's route.
func selectBrowserLoopResumeTab(state *app.WorkflowState, refs []app.ResourceRef) *app.ResourceRef {
	var found *app.ResourceRef
	for index := range refs {
		ref := refs[index]
		if ref.Kind != "browser_tab" || ref.Attributes["selected"] != "true" || !BrowserPresentationURLMatchesRoute(state, ref.Attributes["url"]) {
			continue
		}
		if found != nil {
			return nil
		}
		found = &refs[index]
	}
	return found
}

func (BrowserInteractionLoopProfile) StageContext(state *app.WorkflowState) workflowStageContext {
	context := browserStageContext(state, true)
	stage := BrowserActiveStage(state)
	if stage != BrowserStageAct && stage != BrowserStageActVisual && stage != BrowserStageActAtLimit && stage != BrowserStageActAfterLocate {
		return context
	}
	// The latest complete snapshot, within the stage evidence budget.
	context.EvidenceRequirements = []workflowEvidenceRequirement{{
		ResourceKind: "browser_snapshot", Mode: workflowEvidenceStructured,
	}}
	// The loop ends only through browser.finish or browser.request_user.
	context.ActionsOnly = true
	if stage == BrowserStageActAtLimit {
		context.Reason = browserLoopAtLimitReason(state)
		return context
	}
	if stage == BrowserStageActAfterLocate {
		context.Reason = browserLoopAfterLocateReason(state)
		return context
	}
	context.Reason = browserLoopStageReason(state)
	context.DecodingEnums = browserLoopDecodingEnums(state)
	return context
}

// browserLoopObserved leads a fresh snapshot to the next step: the act step
// with browser.visual_locate when the plan has the screenshot fallback and
// the snapshot shows something it cannot name, the plain act step otherwise.
func browserLoopObserved(state *app.WorkflowState, assessment app.NodeAssessment, refs []app.ResourceRef) app.NodeAssessment {
	if browserLoopVisualPointing(state) {
		for _, ref := range refs {
			if ref.Kind == "browser_snapshot" && ref.Attributes["visual_surfaces"] != "" {
				return browserNeedsMore(assessment, app.OutcomeSignalVisualSurfaceObserved, BrowserStageActVisual, refs)
			}
		}
	}
	return browserNeedsMore(assessment, app.OutcomeSignalInteractionProgress, BrowserStageAct, refs)
}

// browserLoopVisualPointing reports a plan with the screenshot fallback.
func browserLoopVisualPointing(state *app.WorkflowState) bool {
	if state == nil {
		return false
	}
	for _, node := range state.Plan.Nodes {
		for _, rule := range node.StageCapabilities {
			if rule.Stage == BrowserStageClickLocatedPoint {
				return true
			}
		}
	}
	return false
}

// browserLoopLocatedPoint is the point the active node's latest
// browser.visual_locate found.
func browserLoopLocatedPoint(state *app.WorkflowState) (app.ResourceRef, bool) {
	if state == nil || len(state.ActiveNodeIDs) != 1 {
		return app.ResourceRef{}, false
	}
	refs := state.Nodes[state.ActiveNodeIDs[0]].OutcomeRefs
	for index := len(refs) - 1; index >= 0; index-- {
		if refs[index].Kind == "browser_visual_point" {
			return refs[index], true
		}
	}
	return app.ResourceRef{}, false
}

// browserLoopVisualSummary tells the next step which targets a screenshot
// did not show, so it neither looks again nor clicks something else.
func browserLoopVisualSummary(state *app.WorkflowState) string {
	if state == nil || state.Browser == nil {
		return ""
	}
	missing := []string{}
	for _, locate := range state.Browser.VisualLocates {
		if locate.Status != "not_found" {
			continue
		}
		text := strconv.Quote(locate.Target)
		if seen := strings.TrimSpace(locate.Label); seen != "" {
			// The point the screenshot gave shows other text.
			text += " (the point found shows " + strconv.Quote(seen) + " instead)"
		}
		missing = append(missing, text)
	}
	if len(missing) == 0 {
		return ""
	}
	return "A screenshot of the page did not show these targets: " + strings.Join(missing, "; ") + "."
}

func browserLoopStageReason(state *app.WorkflowState) string {
	stage := BrowserStageAct
	if BrowserActiveStage(state) == BrowserStageActVisual {
		stage = BrowserStageActVisual
	}
	reason := "workflow_stage: " + stage + ". The latest complete snapshot of the page is provisioned below; it replaces every earlier snapshot, whose refs are no longer valid. " +
		"Each step, choose exactly one: an action on a control in the latest snapshot, browser.request_user, or browser.finish. " +
		"browser.click clicks a control; browser.type types into a text field, and submit=true presses Enter afterwards; browser.select picks an option of an option list. " +
		"Each control lists the actions it accepts; choose one it accepts and copy its ref exactly as uid. " +
		"After each action Runtime takes a fresh snapshot; no visible change is a normal result (for example a focused field or a refreshed list), so continue from the latest snapshot instead of repeating the action. " +
		"Call browser.request_user instead of acting when the next step needs the owner: a sign-in page, a captcha, a password, verification code or payment card field, an action that cannot be undone (send, delete, pay, purchase, publish, authorize), or a choice the request does not settle. " +
		"Type or select only exact values from the owner request. " +
		browserLoopVisualSentence(state) +
		"Call browser.finish when the latest snapshot shows the request is done; for a question about page content, call browser.finish once the snapshot holds the answer, with that answer in answer and the refs of the controls showing it in evidence_refs. " +
		"When the request only asks for actions (open, click, fill, select), leave answer and evidence_refs empty; answer never describes the steps taken."
	if actions := browserLoopActionSummaries(state); len(actions) > 0 {
		reason += " Actions so far in this run: " + strings.Join(actions, "; ") + "."
	}
	if steps := browserLoopOwnerSteps(state); steps != "" {
		reason += " " + steps
	}
	if rejection := browserActionRejectionSummary(state); rejection != "" {
		reason += " " + rejection
	}
	if visual := browserLoopVisualSummary(state); visual != "" {
		reason += " " + visual
	}
	return reason
}

// browserLoopVisualSentence offers browser.visual_locate in plans with the
// screenshot fallback; other plans read exactly as before.
func browserLoopVisualSentence(state *app.WorkflowState) string {
	if BrowserActiveStage(state) != BrowserStageActVisual {
		return ""
	}
	return "When the control the next step needs is not in the snapshot (for example a button drawn on a canvas, or a custom control without a name), call browser.visual_locate with target set to its text or what it looks like; never click an unrelated control instead. "
}

func browserLoopAfterLocateReason(state *app.WorkflowState) string {
	reason := "workflow_stage: " + BrowserStageActAfterLocate + ". The latest complete snapshot of the page is provisioned below. " +
		browserLoopVisualSummary(state) +
		" Call browser.finish only when the latest snapshot shows the request is done; otherwise call browser.request_user with reason owner_decision and a message naming the target that was not found, so the owner decides."
	if actions := browserLoopActionSummaries(state); len(actions) > 0 {
		reason += " Actions so far in this run: " + strings.Join(actions, "; ") + "."
	}
	return reason
}

func browserLoopAtLimitReason(state *app.WorkflowState) string {
	reason := "workflow_stage: " + BrowserStageActAtLimit + ". The latest complete snapshot of the page is provisioned below. This run has used all the page actions it may take. " +
		"Call browser.finish when the latest snapshot shows the request is done; otherwise call browser.request_user with reason owner_decision and a message naming what is left, so the owner does it."
	if actions := browserLoopActionSummaries(state); len(actions) > 0 {
		reason += " Actions so far in this run: " + strings.Join(actions, "; ") + "."
	}
	if steps := browserLoopOwnerSteps(state); steps != "" {
		reason += " " + steps
	}
	return reason
}

// browserLoopOwnerSteps tells the next step what the owner already did in
// the browser after a handoff, so it is not repeated.
func browserLoopOwnerSteps(state *app.WorkflowState) string {
	if state == nil || state.Browser == nil || len(state.Browser.OwnerSteps) == 0 {
		return ""
	}
	steps := make([]string, 0, len(state.Browser.OwnerSteps))
	for _, step := range state.Browser.OwnerSteps {
		text := step.Reason
		if detail := strings.TrimSpace(step.Detail); detail != "" {
			text += " on " + strconv.Quote(detail)
		}
		steps = append(steps, text)
	}
	return "The owner already did these steps in the browser and confirmed them: " + strings.Join(steps, "; ") + ". Do not repeat them; continue from the latest snapshot."
}

// browserLoopActionSummaries describes each action by kind, control and the
// effect its fresh snapshot showed, never by a filled value.
func browserLoopActionSummaries(state *app.WorkflowState) []string {
	if state == nil || state.Browser == nil {
		return nil
	}
	out := []string{}
	for _, action := range state.Browser.Actions {
		text := strings.TrimSpace(action.Operation + " on " + strings.TrimSpace(action.Role+" "+strconv.Quote(action.AccessibleName)))
		switch action.Effect {
		case "changed":
			text += " (page changed)"
		case "unchanged":
			text += " (no visible change)"
		}
		out = append(out, text)
	}
	return out
}

// browserLoopDecodingEnums constrains uid to the latest snapshot at decoding
// time only: every control for browser.click, fitting controls for
// browser.type and browser.select. The prompt keeps the plain schema, so a
// large page does not print its refs twice.
func browserLoopDecodingEnums(state *app.WorkflowState) map[string]map[string][]string {
	if state == nil || len(state.ActiveNodeIDs) != 1 {
		return nil
	}
	node, ok := state.Nodes[state.ActiveNodeIDs[0]]
	if !ok {
		return nil
	}
	enums := map[string]map[string][]string{}
	for _, tool := range []string{toolspec.BrowserClick, toolspec.BrowserType, toolspec.BrowserSelect} {
		values := []string{}
		seen := map[string]bool{}
		for _, ref := range CurrentBrowserSnapshotRefs(node.OutcomeRefs) {
			if ref.Kind != "browser_element" || tool != toolspec.BrowserClick && !browserElementAcceptsAction(ref, tool) {
				continue
			}
			value := strings.TrimSpace(firstNonEmptyString(ref.Attributes["short_ref"], ref.Ref))
			if value != "" && !seen[value] {
				seen[value] = true
				values = append(values, value)
			}
		}
		if len(values) > 0 {
			sort.Strings(values)
			enums[tool] = map[string][]string{"uid": values}
		}
	}
	return enums
}

// ValidateToolPlan checks a planned page action against the frozen action
// cap, the latest snapshot generation and the control's accepted actions
// (workflowprofile.ToolPlanProfile). Sensitive controls, actions that cannot
// be undone and values the request does not give reach the tool, which
// hands them to the owner without touching the page.
func (BrowserInteractionLoopProfile) ValidateToolPlan(state *app.WorkflowState, plan workflowprofile.ToolPlan) error {
	switch plan.Capability {
	case app.ToolCapabilityBrowserClick, app.ToolCapabilityBrowserFormType, app.ToolCapabilityBrowserFormSelect, app.ToolCapabilityBrowserClickPoint:
	case app.ToolCapabilityBrowserVisualLocate:
		return validateBrowserVisualLocatePlan(state)
	default:
		return nil
	}
	if state == nil || state.Browser == nil {
		return errors.New("browser action is outside a browser workflow")
	}
	if BrowserInteractionActionCount(state) >= BrowserInteractionLoopActionCap(state) {
		return errors.New("browser interaction action limit reached")
	}
	if plan.Capability == app.ToolCapabilityBrowserClick || plan.Capability == app.ToolCapabilityBrowserClickPoint {
		return nil
	}
	node, ok := state.Nodes[plan.WorkflowNodeID]
	if !ok || node.Status != app.WorkflowNodeActive {
		return errors.New("browser form action has no active workflow node")
	}
	snapshotID := strings.TrimSpace(stringValue(plan.Args["snapshot_id"]))
	elementRef := strings.TrimSpace(stringValue(plan.Args["uid"]))
	var snapshot, element app.ResourceRef
	for _, ref := range CurrentBrowserSnapshotRefs(node.OutcomeRefs) {
		if ref.Kind == "browser_snapshot" && ref.Ref == snapshotID {
			snapshot = ref
		}
		if ref.Kind == "browser_element" && ref.Ref == elementRef {
			element = ref
		}
	}
	if snapshot.Ref == "" || element.Ref == "" ||
		intLikeValue(plan.Args["session_generation"]) != intLikeValue(snapshot.Attributes["session_generation"]) ||
		intLikeValue(plan.Args["page_generation"]) != intLikeValue(snapshot.Attributes["page_generation"]) {
		return errors.New("browser form action is not bound to the latest snapshot generation")
	}
	if !browserElementAcceptsAction(element, plan.Name) {
		optionCount, _ := strconv.Atoi(element.Attributes["option_count"])
		return toolbrowser.BrowserActionTargetMismatchError(plan.Name, element.Attributes["short_ref"], element.Attributes["role"], element.Attributes["name"], optionCount)
	}
	return nil
}

// validateBrowserVisualLocatePlan allows one screenshot lookup per snapshot
// while an action is still left.
func validateBrowserVisualLocatePlan(state *app.WorkflowState) error {
	if state == nil || state.Browser == nil || !browserLoopVisualPointing(state) {
		return errors.New("the screenshot fallback is outside this browser workflow")
	}
	if BrowserInteractionActionCount(state) >= BrowserInteractionLoopActionCap(state) {
		return errors.New("browser interaction action limit reached")
	}
	if len(state.ActiveNodeIDs) == 1 {
		_, snapshot, _ := BrowserSnapshotRefs(CurrentBrowserSnapshotRefs(state.Nodes[state.ActiveNodeIDs[0]].OutcomeRefs))
		for _, locate := range state.Browser.VisualLocates {
			if locate.SnapshotID == snapshot.Ref {
				return errors.New("the screenshot of this snapshot was already searched; act on the snapshot, finish, or ask the owner")
			}
		}
	}
	return nil
}

func (BrowserInteractionLoopProfile) Assess(state *app.WorkflowState, outcome app.ToolOutcome) app.NodeAssessment {
	assessment := assessBrowserInteractionLoop(state, outcome)
	if assessment.Status == app.AssessmentNeedsMoreEvidence && assessment.ReasonCode == browserStagePresentVisible {
		assessment.SelectedRefs = browserLoopWithResultTab(state, assessment.SelectedRefs)
	}
	return assessment
}

// browserLoopWithResultTab adds the finished page as the tab presentation
// focuses, for a path (such as an owner-requested screenshot) that reaches
// presentation without the page refs.
func browserLoopWithResultTab(state *app.WorkflowState, refs []app.ResourceRef) []app.ResourceRef {
	if state == nil || state.Browser == nil || state.Browser.Result == nil || state.Browser.Result.HiddenPageID == "" {
		return refs
	}
	for _, ref := range refs {
		if ref.Kind == "browser_tab" {
			return refs
		}
	}
	return append(refs, app.ResourceRef{Kind: "browser_tab", Ref: state.Browser.Result.HiddenPageID, Provenance: state.Browser.Result.HiddenSnapshotID})
}

func assessBrowserInteractionLoop(state *app.WorkflowState, outcome app.ToolOutcome) app.NodeAssessment {
	assessment := baseNodeAssessment(outcome)
	if state == nil || state.Browser == nil {
		assessment.Status, assessment.ReasonCode = app.AssessmentBlocked, "browser_state_missing"
		return assessment
	}
	node := state.Nodes[outcome.NodeID]
	switch node.Stage {
	case BrowserStageScanTabs:
		if browserLoopResumedMidway(state) {
			if selected := selectBrowserLoopResumeTab(state, outcome.Refs); selected != nil {
				return browserNeedsMore(assessment, app.OutcomeSignalTargetTabExists, browserStageFocusExisting, []app.ResourceRef{*selected})
			}
		}
		return assessBrowserAcquisition(state, outcome)
	case BrowserStageSnapshotHidden:
		refs, reason := BrowserValidatedSnapshot(state, outcome, app.BrowserPresentationHidden)
		if reason == "browser_snapshot_route_changed" {
			return browserSnapshotRetry(state, assessment, "hidden_snapshot_drifted", app.OutcomeSignalHiddenSnapshotDrifted, browserStageSettleHidden)
		}
		if reason != "" {
			assessment.Status, assessment.ReasonCode = app.AssessmentBlocked, reason
			return assessment
		}
		freezeBrowserInteractionGoal(state, refs)
		return browserLoopObserved(state, assessment, refs)
	case BrowserStageAct, BrowserStageActVisual, BrowserStageActAtLimit, BrowserStageActAfterLocate, BrowserStageClickLocatedControl, BrowserStageClickLocatedPoint:
		return assessBrowserLoopStep(state, node, outcome, assessment)
	case browserStagePresentVisible:
		// The result page is handed to the owner as it is: focusing it
		// neither navigates nor reloads, so its last state stays.
		// A run frozen before this change still presents with browser.open.
		if containsOutcomeSignal(outcome.Signals, app.OutcomeSignalFocusCompleted) ||
			containsOutcomeSignal(outcome.Signals, app.OutcomeSignalOpenCompleted) {
			return browserNeedsMore(assessment, app.OutcomeSignalPresentationOpened, browserStageSettleVisible, outcome.Refs)
		}
		assessment.Status, assessment.ReasonCode = app.AssessmentBlocked, "browser_presentation_failed"
		return assessment
	case browserStageSnapshotVisible:
		return assessBrowserLoopHandedBack(state, outcome, assessment)
	case BrowserStageSnapshotAfterAction:
		refs, reason := BrowserValidatedSnapshot(state, outcome, app.BrowserPresentationHidden)
		if reason == "browser_snapshot_route_changed" {
			return browserSnapshotRetry(state, assessment, "action_snapshot_drifted", app.OutcomeSignalActionSnapshotDrifted, BrowserStageSettleAfterAction)
		}
		if reason != "" {
			assessment.Status, assessment.ReasonCode = app.AssessmentBlocked, reason
			return assessment
		}
		recordBrowserLoopActionEffect(state, refs)
		if BrowserInteractionActionCount(state) >= BrowserInteractionLoopActionCap(state) {
			// The last step may only finish or hand the rest to the owner.
			return browserNeedsMore(assessment, app.OutcomeSignalInteractionAttemptLimit, BrowserStageActAtLimit, refs)
		}
		return browserLoopObserved(state, assessment, refs)
	default:
		return assessBrowserAcquisition(state, outcome)
	}
}

func assessBrowserLoopStep(state *app.WorkflowState, node app.WorkflowNodeState, outcome app.ToolOutcome, assessment app.NodeAssessment) app.NodeAssessment {
	switch {
	case containsOutcomeSignal(outcome.Signals, app.OutcomeSignalInteractionNeedsOwner):
		// The core pauses the run for the owner before assessing; a
		// request that reaches here had no page to hand over.
		assessment.Status, assessment.ReasonCode = app.AssessmentBlocked, "browser_owner_step_required"
	case containsOutcomeSignal(outcome.Signals, app.OutcomeSignalInteractionGoalSatisfied):
		refs := CurrentBrowserSnapshotRefs(node.OutcomeRefs)
		recordBrowserHiddenResult(state, refs, outcome.ToolCallID, nil)
		return browserNeedsMore(assessment, app.OutcomeSignalInteractionGoalSatisfied, browserStagePresentVisible, BrowserPresentationRefs(state, refs))
	case containsOutcomeSignal(outcome.Signals, app.OutcomeSignalActionTargetMismatch):
		if node.TransitionActivations[BrowserActionTargetCorrectedTransition] >= BrowserActionTargetCorrectionLimit {
			assessment.Status, assessment.ReasonCode = app.AssessmentBlocked, "interaction_target_mismatch"
			return assessment
		}
		recordBrowserActionRejection(state, node, outcome)
		return browserNeedsMore(assessment, app.OutcomeSignalActionTargetMismatch, BrowserStageAct, CurrentBrowserSnapshotRefs(node.OutcomeRefs))
	case containsOutcomeSignal(outcome.Signals, app.OutcomeSignalVisualTargetLocated),
		containsOutcomeSignal(outcome.Signals, app.OutcomeSignalVisualTargetOnControl),
		containsOutcomeSignal(outcome.Signals, app.OutcomeSignalVisualTargetMissing):
		return assessBrowserLoopVisualLocate(state, node, outcome, assessment)
	case containsOutcomeSignal(outcome.Signals, app.OutcomeSignalSnapshotStale):
		assessment.Status, assessment.ReasonCode = app.AssessmentBlocked, "snapshot_stale"
	case containsOutcomeSignal(outcome.Signals, app.OutcomeSignalClickCompleted):
		state.Browser.CompletedClicks++
		state.Browser.LastRejection = nil
		recordBrowserInteractionAction(state, node, outcome)
		return browserNeedsMore(assessment, app.OutcomeSignalClickCompleted, BrowserStageSettleAfterAction, outcome.Refs)
	case containsOutcomeSignal(outcome.Signals, app.OutcomeSignalDraftActionCompleted):
		state.Browser.LastRejection = nil
		recordBrowserDraftAction(state, outcome.Refs)
		recordBrowserInteractionAction(state, node, outcome)
		return browserNeedsMore(assessment, app.OutcomeSignalDraftActionCompleted, BrowserStageSettleAfterAction, outcome.Refs)
	case containsOutcomeSignal(outcome.Signals, app.OutcomeSignalUnsafeClickTarget),
		containsOutcomeSignal(outcome.Signals, app.OutcomeSignalDraftActionForbidden):
		// The step loop's tools return an owner request for these; a
		// coded refusal here is outside the loop's contract.
		assessment.Status, assessment.ReasonCode = app.AssessmentBlocked, "browser_owner_step_required"
	default:
		assessment.Status, assessment.ReasonCode = app.AssessmentBlocked, "browser_action_failed"
	}
	return assessment
}

// assessBrowserLoopHandedBack checks the page the owner now sees. The goal
// was decided on this page's last snapshot and nothing acted on it since, so
// the run ends here; a page that changed by itself is still the owner's
// result and is not judged a second time.
func assessBrowserLoopHandedBack(state *app.WorkflowState, outcome app.ToolOutcome, assessment app.NodeAssessment) app.NodeAssessment {
	refs, reason := BrowserValidatedSnapshot(state, outcome, app.BrowserPresentationVisible)
	if reason == "browser_snapshot_route_changed" {
		return browserSnapshotRetry(state, assessment, "visible_snapshot_drifted", app.OutcomeSignalVisibleSnapshotDrifted, browserStageSettleVisible)
	}
	if reason != "" {
		assessment.Status, assessment.ReasonCode = app.AssessmentBlocked, reason
		return assessment
	}
	page, _, _ := BrowserSnapshotRefs(refs)
	if state.Browser.Result == nil || page.Ref != state.Browser.Result.HiddenPageID {
		assessment.Status, assessment.ReasonCode = app.AssessmentBlocked, "browser_presentation_target_changed"
		return assessment
	}
	recordBrowserVisibleResult(state, refs, outcome.ToolCallID)
	if assertion, equivalent := browserPresentationEquivalent(state, refs); equivalent {
		refs = append(refs, assertion)
	}
	assessment.Status, assessment.ReasonCode = app.AssessmentComplete, "browser_result_handed_back"
	assessment.SelectedRefs = refs
	return assessment
}

// assessBrowserLoopVisualLocate records a screenshot lookup and leads to
// the click of its point (by the covering control's ref, or by position),
// or back to the step with the missed target named.
func assessBrowserLoopVisualLocate(state *app.WorkflowState, node app.WorkflowNodeState, outcome app.ToolOutcome, assessment app.NodeAssessment) app.NodeAssessment {
	refs := CurrentBrowserSnapshotRefs(node.OutcomeRefs)
	var point app.ResourceRef
	for _, ref := range outcome.Refs {
		if ref.Kind == "browser_visual_point" {
			point = ref
		}
	}
	state.Browser.VisualLocates = append(state.Browser.VisualLocates, app.BrowserVisualLocate{
		ToolCallID: outcome.ToolCallID, SnapshotID: point.Attributes["snapshot_id"], Target: point.Attributes["target"],
		Status: point.Attributes["status"], Label: point.Attributes["label"], HitRef: point.Attributes["hit_ref"],
	})
	state.Browser.LastRejection = nil
	switch {
	case containsOutcomeSignal(outcome.Signals, app.OutcomeSignalVisualTargetOnControl):
		return browserNeedsMore(assessment, app.OutcomeSignalVisualTargetOnControl, BrowserStageClickLocatedControl, append(refs, point))
	case containsOutcomeSignal(outcome.Signals, app.OutcomeSignalVisualTargetLocated):
		return browserNeedsMore(assessment, app.OutcomeSignalVisualTargetLocated, BrowserStageClickLocatedPoint, append(refs, point))
	default:
		return browserNeedsMore(assessment, app.OutcomeSignalVisualTargetMissing, BrowserStageActAfterLocate, refs)
	}
}

// recordBrowserLoopActionEffect keeps what the fresh snapshot after the
// newest action showed: the newest action reached the page and was observed,
// so its route counts as the run's route.
func recordBrowserLoopActionEffect(state *app.WorkflowState, refs []app.ResourceRef) {
	if state == nil || state.Browser == nil || len(state.Browser.Actions) == 0 {
		return
	}
	last := &state.Browser.Actions[len(state.Browser.Actions)-1]
	last.Effect = "changed"
	if browserSnapshotOutcomeRepeated(refs) {
		last.Effect = "unchanged"
	}
	if page, _, ok := BrowserSnapshotRefs(refs); ok {
		last.RouteOrigin = app.BrowserURLOrigin(page.Attributes["url"])
	}
	last.Validated = true
}

func browserInteractionLoopPlan(actionCap int, visualPointing bool) app.WorkflowPlan {
	nodeID := app.WorkflowNodeID("browser_result")
	scope := browserInteractionLoopScope()
	budget := BrowserInteractionLoopBudget(actionCap)
	transitions := []app.ScopeTransition{
		browserTransition("health_ready", BrowserStageScanTabs, app.OutcomeSignalBrowserHealthy, 1, scope),
		browserTransition("reuse_existing", browserStageFocusExisting, app.OutcomeSignalTargetTabExists, 1, scope),
		browserTransition("reuse_blank", browserStageNavigateBlank, app.OutcomeSignalTargetTabBlank, 1, scope),
		browserTransition("open_missing", browserStageOpenNew, app.OutcomeSignalTargetTabMissing, 1, scope),
		// Presentation's assessment-specific signal goes before the
		// acquisition signals of the same tools.
		browserTransition("visible_opened", browserStageSettleVisible, app.OutcomeSignalPresentationOpened, 2, scope),
		browserTransition("focus_acquired", browserStageSettleHidden, app.OutcomeSignalFocusCompleted, 1, scope),
		browserTransition("open_acquired", browserStageSettleHidden, app.OutcomeSignalOpenCompleted, 2, scope),
		browserTransition("navigate_acquired", browserStageSettleHidden, app.OutcomeSignalNavigateCompleted, 1, scope),
		browserTransition("hidden_settled", BrowserStageSnapshotHidden, app.OutcomeSignalHiddenTargetSettled, 4, scope),
		browserTransition("visible_settled", browserStageSnapshotVisible, app.OutcomeSignalVisibleTargetSettled, 2, scope),
		browserTransition("hidden_snapshot_drifted", browserStageSettleHidden, app.OutcomeSignalHiddenSnapshotDrifted, BrowserSnapshotSettleRetryLimit, scope),
		browserTransition("visible_snapshot_drifted", browserStageSettleVisible, app.OutcomeSignalVisibleSnapshotDrifted, BrowserSnapshotSettleRetryLimit, scope),
		{
			ID: browserActionRecordedTransition, NextStage: BrowserStageSettleAfterAction,
			On: app.TransitionPredicate{
				OutcomeSignals: []app.OutcomeSignal{app.OutcomeSignalClickCompleted, app.OutcomeSignalDraftActionCompleted},
				Assessments:    []app.AssessmentStatus{app.AssessmentNeedsMoreEvidence},
			},
			Replace: &scope, MaxActivations: actionCap,
		},
		browserTransition("action_settled", BrowserStageSnapshotAfterAction, app.OutcomeSignalActionTargetSettled, actionCap, scope),
		browserTransition("action_snapshot_drifted", BrowserStageSettleAfterAction, app.OutcomeSignalActionSnapshotDrifted, BrowserSnapshotSettleRetryLimit, scope),
		// Every snapshot of the loop (the first one and one per action)
		// leads to the next step.
		browserTransition("observe", BrowserStageAct, app.OutcomeSignalInteractionProgress, actionCap+1, scope),
		browserTransition(BrowserActionTargetCorrectedTransition, BrowserStageAct, app.OutcomeSignalActionTargetMismatch, BrowserActionTargetCorrectionLimit, scope),
		browserTransition("action_limit_reached", BrowserStageActAtLimit, app.OutcomeSignalInteractionAttemptLimit, 1, scope),
		browserTransition("goal_satisfied", browserStagePresentVisible, app.OutcomeSignalInteractionGoalSatisfied, 2, scope),
	}
	stageCapabilities := []app.StageCapabilityRule{
		{Stage: browserStageHealthCheck, Capabilities: []string{app.ToolCapabilityBrowserHealth}},
		{Stage: BrowserStageScanTabs, Capabilities: []string{app.ToolCapabilityBrowserListTabs}},
		{Stage: browserStageFocusExisting, Capabilities: []string{app.ToolCapabilityBrowserFocus}},
		{Stage: browserStageNavigateBlank, Capabilities: []string{app.ToolCapabilityBrowserNavigate}},
		{Stage: browserStageOpenNew, Capabilities: []string{app.ToolCapabilityBrowserOpen}},
		{Stage: browserStageSettleHidden, Capabilities: []string{app.ToolCapabilityBrowserWait}},
		{Stage: BrowserStageSnapshotHidden, Capabilities: []string{app.ToolCapabilityBrowserSnapshot}},
		{Stage: BrowserStageSettleAfterAction, Capabilities: []string{app.ToolCapabilityBrowserWait}},
		{Stage: BrowserStageSnapshotAfterAction, Capabilities: []string{app.ToolCapabilityBrowserSnapshot}},
		// Presentation focuses the finished page; it never opens the URL
		// again, which would discard the page's state.
		{Stage: browserStagePresentVisible, Capabilities: []string{app.ToolCapabilityBrowserFocus}},
		{Stage: browserStageSettleVisible, Capabilities: []string{app.ToolCapabilityBrowserWait}},
		{Stage: browserStageSnapshotVisible, Capabilities: []string{app.ToolCapabilityBrowserSnapshot}},
		{Stage: BrowserStageAct, Capabilities: []string{
			app.ToolCapabilityBrowserClick, app.ToolCapabilityBrowserFormType, app.ToolCapabilityBrowserFormSelect,
			app.ToolCapabilityBrowserInteractionFinish, app.ToolCapabilityBrowserRequestUser,
		}},
		{Stage: BrowserStageActAtLimit, Capabilities: []string{
			app.ToolCapabilityBrowserInteractionFinish, app.ToolCapabilityBrowserRequestUser,
		}},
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
	for _, capability := range []string{app.ToolCapabilityBrowserInteractionFinish, app.ToolCapabilityBrowserRequestUser} {
		bindings = append(bindings,
			app.ArgumentBinding{Capability: capability, Argument: "snapshot_id", ResourceKind: "browser_snapshot", Source: app.ArgumentBindingOutcomeRef})
	}
	plan := app.WorkflowPlan{
		SchemaVersion: 1, ProfileID: app.WorkflowBrowserInteraction, ProfileRevision: BrowserInteractionRevision5,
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
	if visualPointing {
		browserInteractionLoopEnableVisualFallback(&plan, actionCap)
	}
	return plan
}

// browserInteractionLoopEnableVisualFallback adds the screenshot fallback:
// browser.visual_locate in the step, and the two Runtime-owned click stages
// of a located point. Plans without it are unchanged.
func browserInteractionLoopEnableVisualFallback(plan *app.WorkflowPlan, actionCap int) {
	node := &plan.Nodes[0]
	addRequirements := func(scope *app.CapabilityScope) {
		scope.Requirements = append(scope.Requirements,
			app.CapabilityRequirement{Name: app.ToolCapabilityBrowserVisualLocate}, app.CapabilityRequirement{Name: app.ToolCapabilityBrowserClickPoint})
	}
	addRequirements(&node.InitialScope)
	scope := node.InitialScope
	for index := range node.Transitions {
		if node.Transitions[index].Replace != nil {
			node.Transitions[index].Replace = &scope
		}
	}
	node.Transitions = append(node.Transitions,
		browserTransition("observe_visual", BrowserStageActVisual, app.OutcomeSignalVisualSurfaceObserved, actionCap+1, scope),
		browserTransition("visual_on_control", BrowserStageClickLocatedControl, app.OutcomeSignalVisualTargetOnControl, actionCap, scope),
		browserTransition("visual_located", BrowserStageClickLocatedPoint, app.OutcomeSignalVisualTargetLocated, actionCap, scope),
		browserTransition("visual_missing", BrowserStageActAfterLocate, app.OutcomeSignalVisualTargetMissing, actionCap, scope),
	)
	for _, rule := range node.StageCapabilities {
		if rule.Stage == BrowserStageAct {
			node.StageCapabilities = append(node.StageCapabilities, app.StageCapabilityRule{Stage: BrowserStageActVisual,
				Capabilities: append(append([]string{}, rule.Capabilities...), app.ToolCapabilityBrowserVisualLocate)})
			break
		}
	}
	node.StageCapabilities = append(node.StageCapabilities,
		app.StageCapabilityRule{Stage: BrowserStageActAfterLocate, Capabilities: []string{
			app.ToolCapabilityBrowserInteractionFinish, app.ToolCapabilityBrowserRequestUser,
		}},
		app.StageCapabilityRule{Stage: BrowserStageClickLocatedControl, Capabilities: []string{app.ToolCapabilityBrowserClick}},
		app.StageCapabilityRule{Stage: BrowserStageClickLocatedPoint, Capabilities: []string{app.ToolCapabilityBrowserClickPoint}},
	)
	node.ArgumentBindings = append(node.ArgumentBindings,
		app.ArgumentBinding{Capability: app.ToolCapabilityBrowserVisualLocate, Argument: "snapshot_id", ResourceKind: "browser_snapshot", Source: app.ArgumentBindingOutcomeRef},
		app.ArgumentBinding{Capability: app.ToolCapabilityBrowserClickPoint, Argument: "page_id", ResourceKind: "browser_page", Source: app.ArgumentBindingOutcomeRef},
		app.ArgumentBinding{Capability: app.ToolCapabilityBrowserClickPoint, Argument: "snapshot_id", ResourceKind: "browser_snapshot", Source: app.ArgumentBindingOutcomeRef},
		app.ArgumentBinding{Capability: app.ToolCapabilityBrowserClickPoint, Argument: "session_generation", ResourceKind: "browser_snapshot", Source: app.ArgumentBindingOutcomeRef, SourceKey: "session_generation"},
		app.ArgumentBinding{Capability: app.ToolCapabilityBrowserClickPoint, Argument: "page_generation", ResourceKind: "browser_snapshot", Source: app.ArgumentBindingOutcomeRef, SourceKey: "page_generation"},
	)
	// A lookup is a model call and a tool call that takes no page action.
	budget := min(maxWorkflowStageCap, BrowserInteractionLoopBudget(actionCap)+actionCap)
	plan.Budget = &app.WorkflowBudget{MaxToolCalls: budget, MaxStages: budget}
	node.MaxAttempts = budget
}

func browserInteractionLoopScope() app.CapabilityScope {
	return app.CapabilityScope{MaterializeAll: true, Requirements: []app.CapabilityRequirement{
		{Name: app.ToolCapabilityBrowserHealth}, {Name: app.ToolCapabilityBrowserListTabs},
		{Name: app.ToolCapabilityBrowserFocus}, {Name: app.ToolCapabilityBrowserOpen},
		{Name: app.ToolCapabilityBrowserNavigate}, {Name: app.ToolCapabilityBrowserWait},
		{Name: app.ToolCapabilityBrowserSnapshot}, {Name: app.ToolCapabilityBrowserClick},
		{Name: app.ToolCapabilityBrowserFormType}, {Name: app.ToolCapabilityBrowserFormSelect},
		{Name: app.ToolCapabilityBrowserInteractionFinish}, {Name: app.ToolCapabilityBrowserRequestUser},
	}}
}

// BrowserInteractionLoopActionCap reads the cap frozen into the plan, so a
// resumed run keeps the value it started with.
func BrowserInteractionLoopActionCap(state *app.WorkflowState) int {
	if state == nil {
		return 1
	}
	for _, node := range state.Plan.Nodes {
		for _, transition := range node.Transitions {
			if transition.ID == browserActionRecordedTransition {
				return transition.MaxActivations
			}
		}
	}
	return 1
}

// BrowserInteractionActionCap derives the action cap from the compaction
// threshold and the declared observation size of one action.
func BrowserInteractionActionCap(capacity workflowCapacity) int {
	return capacity.FixedResultCap(app.BrowserInteractionActionBytes, app.BrowserInteractionActionCeiling)
}

func BrowserInteractionActionCount(state *app.WorkflowState) int {
	if state == nil || state.Browser == nil {
		return 0
	}
	return len(state.Browser.Actions)
}

// freezeBrowserInteractionGoal freezes the owner goal on the first snapshot
// of the target page.
func freezeBrowserInteractionGoal(state *app.WorkflowState, refs []app.ResourceRef) {
	if state.Browser.Goal != nil {
		return
	}
	_, snapshot, _ := BrowserSnapshotRefs(refs)
	actionCap := BrowserInteractionLoopActionCap(state)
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

// recordBrowserActionRejection keeps the refused action for the next step,
// described by the control's role, name and accepted actions in the snapshot
// the action named.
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
