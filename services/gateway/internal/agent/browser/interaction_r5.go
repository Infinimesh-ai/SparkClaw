package browser

import (
	"errors"
	"sort"
	"strconv"
	"strings"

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
// owner request instead of a failure. Revision 4 stays registered so its
// paused runs can resume.
const BrowserInteractionRevision5 = app.BrowserWorkflowRevision5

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
	semantics := BrowserInteractionProfile{}.RoutingSemantics()
	semantics.Variants[0].TreeDescription = "Inspect one managed browser page and complete one bounded goal by clicking, typing into ordinary fields and selecting options, in any order and combination, including entering a section inside a site, searching and submitting an ordinary form. Sign-in, payment or irreversible steps met on the way go to the owner; a goal that is itself a login, purchase, upload or deletion is unsupported."
	return semantics
}

// RouteFacts implements workflowprofile.RouteFactsProfile.
func (BrowserInteractionLoopProfile) RouteFacts(content string) map[string]string {
	return screenshotRouteFacts(content)
}

func (p BrowserInteractionLoopProfile) Resolve(route app.RouteDecision, sourceTurnID string) (app.IntentEnvelope, app.WorkflowPlan, error) {
	return p.ResolveWithCapacity(route, sourceTurnID, workflowCapacity{})
}

func (p BrowserInteractionLoopProfile) ResolveWithCapacity(route app.RouteDecision, sourceTurnID string, capacity workflowCapacity) (app.IntentEnvelope, app.WorkflowPlan, error) {
	intent, _, err := BrowserInteractionProfile{}.ResolveWithCapacity(route, sourceTurnID, capacity)
	if err != nil {
		return intent, app.WorkflowPlan{}, err
	}
	plan := browserInteractionLoopPlan(BrowserInteractionActionCap(capacity), capacity.VisualPointing)
	if browserVisualReason(route) != "" {
		browserRevision2EnableVisualInspection(&plan)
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
	return browserRevision2TransitionInstruction(assessment)
}

func (BrowserInteractionLoopProfile) DirectStage(state *app.WorkflowState) bool {
	switch BrowserActiveStage(state) {
	case BrowserStageClickLocatedControl, BrowserStageClickLocatedPoint:
		return true
	}
	return browserRevision2DirectStage(state, true)
}

func (BrowserInteractionLoopProfile) DirectStageArguments(state *app.WorkflowState) map[string]any {
	args := browserRevision2DirectArguments(state)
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
	context := browserRevision2StageContext(state, true)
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
				return browserRevision2NeedsMore(assessment, app.OutcomeSignalVisualSurfaceObserved, BrowserStageActVisual, refs)
			}
		}
	}
	return browserRevision2NeedsMore(assessment, app.OutcomeSignalInteractionProgress, BrowserStageAct, refs)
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
		"Call browser.finish when the latest snapshot shows the request is done; for a question about page content, call browser.finish once the snapshot holds the answer."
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
	return assessBrowserInteractionLoop(state, outcome)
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
				return browserRevision2NeedsMore(assessment, app.OutcomeSignalTargetTabExists, browserStageFocusExisting, []app.ResourceRef{*selected})
			}
		}
		return assessBrowserInteractionR4(state, outcome)
	case BrowserStageSnapshotHidden:
		refs, reason := BrowserRevision2ValidatedSnapshot(state, outcome, app.BrowserPresentationHidden)
		if reason == "browser_snapshot_route_changed" {
			return browserRevision2SnapshotRetry(state, assessment, "hidden_snapshot_drifted", app.OutcomeSignalHiddenSnapshotDrifted, browserStageSettleHidden)
		}
		if reason != "" {
			assessment.Status, assessment.ReasonCode = app.AssessmentBlocked, reason
			return assessment
		}
		freezeBrowserInteractionR4Goal(state, refs)
		return browserLoopObserved(state, assessment, refs)
	case BrowserStageAct, BrowserStageActVisual, BrowserStageActAtLimit, BrowserStageActAfterLocate, BrowserStageClickLocatedControl, BrowserStageClickLocatedPoint:
		return assessBrowserLoopStep(state, node, outcome, assessment)
	case BrowserStageSnapshotAfterAction:
		refs, reason := BrowserRevision2ValidatedSnapshot(state, outcome, app.BrowserPresentationHidden)
		if reason == "browser_snapshot_route_changed" {
			return browserRevision2SnapshotRetry(state, assessment, "action_snapshot_drifted", app.OutcomeSignalActionSnapshotDrifted, BrowserStageSettleAfterAction)
		}
		if reason != "" {
			assessment.Status, assessment.ReasonCode = app.AssessmentBlocked, reason
			return assessment
		}
		recordBrowserLoopActionEffect(state, refs)
		if BrowserInteractionActionCount(state) >= BrowserInteractionLoopActionCap(state) {
			// The last step may only finish or hand the rest to the owner.
			return browserRevision2NeedsMore(assessment, app.OutcomeSignalInteractionAttemptLimit, BrowserStageActAtLimit, refs)
		}
		return browserLoopObserved(state, assessment, refs)
	default:
		return assessBrowserInteractionR4(state, outcome)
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
		return browserRevision2NeedsMore(assessment, app.OutcomeSignalInteractionGoalSatisfied, browserStagePresentVisible, BrowserPresentationRefs(state, refs))
	case containsOutcomeSignal(outcome.Signals, app.OutcomeSignalActionTargetMismatch):
		if node.TransitionActivations[BrowserActionTargetCorrectedTransition] >= BrowserActionTargetCorrectionLimit {
			assessment.Status, assessment.ReasonCode = app.AssessmentBlocked, "interaction_target_mismatch"
			return assessment
		}
		recordBrowserActionRejection(state, node, outcome)
		return browserRevision2NeedsMore(assessment, app.OutcomeSignalActionTargetMismatch, BrowserStageAct, CurrentBrowserSnapshotRefs(node.OutcomeRefs))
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
		return browserRevision2NeedsMore(assessment, app.OutcomeSignalClickCompleted, BrowserStageSettleAfterAction, outcome.Refs)
	case containsOutcomeSignal(outcome.Signals, app.OutcomeSignalDraftActionCompleted):
		state.Browser.LastRejection = nil
		recordBrowserDraftAction(state, outcome.Refs)
		recordBrowserInteractionAction(state, node, outcome)
		return browserRevision2NeedsMore(assessment, app.OutcomeSignalDraftActionCompleted, BrowserStageSettleAfterAction, outcome.Refs)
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
		return browserRevision2NeedsMore(assessment, app.OutcomeSignalVisualTargetOnControl, BrowserStageClickLocatedControl, append(refs, point))
	case containsOutcomeSignal(outcome.Signals, app.OutcomeSignalVisualTargetLocated):
		return browserRevision2NeedsMore(assessment, app.OutcomeSignalVisualTargetLocated, BrowserStageClickLocatedPoint, append(refs, point))
	default:
		return browserRevision2NeedsMore(assessment, app.OutcomeSignalVisualTargetMissing, BrowserStageActAfterLocate, refs)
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
	plan := browserInteractionR4Plan(actionCap)
	plan.ProfileRevision = BrowserInteractionRevision5
	budget := BrowserInteractionLoopBudget(actionCap)
	plan.Budget = &app.WorkflowBudget{MaxToolCalls: budget, MaxStages: budget}
	node := &plan.Nodes[0]
	node.MaxAttempts = budget
	scope := browserInteractionLoopScope()
	node.InitialScope = scope
	transitions := []app.ScopeTransition{}
	for _, transition := range node.Transitions {
		switch transition.ID {
		case "assess_initial", "initial_needs_action", "validate_action", "assess_after_action", "continue_action",
			"assess_visible", BrowserActionTargetCorrectedTransition, "goal_satisfied", "action_limit_reached":
			continue
		}
		transition.Replace = &scope
		transitions = append(transitions, transition)
	}
	transitions = append(transitions,
		// Every snapshot of the loop (the first one and one per action)
		// leads to the next step.
		browserRevision2Transition("observe", BrowserStageAct, app.OutcomeSignalInteractionProgress, actionCap+1, scope),
		browserRevision2Transition(BrowserActionTargetCorrectedTransition, BrowserStageAct, app.OutcomeSignalActionTargetMismatch, BrowserActionTargetCorrectionLimit, scope),
		browserRevision2Transition("action_limit_reached", BrowserStageActAtLimit, app.OutcomeSignalInteractionAttemptLimit, 1, scope),
		browserRevision2Transition("goal_satisfied", browserStagePresentVisible, app.OutcomeSignalInteractionGoalSatisfied, 2, scope),
		browserRevision2Transition("assess_visible", BrowserStageAssessGoalVisible, app.OutcomeSignalPresentationValidated, 1, scope),
	)
	node.Transitions = transitions
	capabilities := []app.StageCapabilityRule{}
	for _, rule := range node.StageCapabilities {
		switch rule.Stage {
		case BrowserStageAssessGoalInitial, BrowserStageChooseAndAct, BrowserStageValidateTransition, BrowserStageAssessGoalAfterAction:
			continue
		}
		capabilities = append(capabilities, rule)
	}
	capabilities = append(capabilities, app.StageCapabilityRule{Stage: BrowserStageAct, Capabilities: []string{
		app.ToolCapabilityBrowserClick, app.ToolCapabilityBrowserFormType, app.ToolCapabilityBrowserFormSelect,
		app.ToolCapabilityBrowserInteractionFinish, app.ToolCapabilityBrowserRequestUser,
	}}, app.StageCapabilityRule{Stage: BrowserStageActAtLimit, Capabilities: []string{
		app.ToolCapabilityBrowserInteractionFinish, app.ToolCapabilityBrowserRequestUser,
	}})
	node.StageCapabilities = capabilities
	for _, capability := range []string{app.ToolCapabilityBrowserInteractionFinish, app.ToolCapabilityBrowserRequestUser} {
		node.ArgumentBindings = append(node.ArgumentBindings,
			app.ArgumentBinding{Capability: capability, Argument: "snapshot_id", ResourceKind: "browser_snapshot", Source: app.ArgumentBindingOutcomeRef})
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
		browserRevision2Transition("observe_visual", BrowserStageActVisual, app.OutcomeSignalVisualSurfaceObserved, actionCap+1, scope),
		browserRevision2Transition("visual_on_control", BrowserStageClickLocatedControl, app.OutcomeSignalVisualTargetOnControl, actionCap, scope),
		browserRevision2Transition("visual_located", BrowserStageClickLocatedPoint, app.OutcomeSignalVisualTargetLocated, actionCap, scope),
		browserRevision2Transition("visual_missing", BrowserStageActAfterLocate, app.OutcomeSignalVisualTargetMissing, actionCap, scope),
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
		{Name: app.ToolCapabilityBrowserGoalAssess},
	}}
}

// BrowserInteractionLoopActionCap reads the cap frozen into the plan, so a
// resumed run keeps the value it started with.
func BrowserInteractionLoopActionCap(state *app.WorkflowState) int {
	return BrowserInteractionR4ActionCap(state)
}
