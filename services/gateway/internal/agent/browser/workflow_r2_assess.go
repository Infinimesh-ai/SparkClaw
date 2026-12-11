package browser

import (
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

func assessBrowserRevision2(state *app.WorkflowState, outcome app.ToolOutcome, interaction bool) app.NodeAssessment {
	assessment := baseNodeAssessment(outcome)
	if state == nil || state.Browser == nil {
		assessment.Status, assessment.ReasonCode = app.AssessmentBlocked, "browser_state_missing"
		return assessment
	}
	node := state.Nodes[outcome.NodeID]
	switch node.Stage {
	case browserStageDiscoverTarget:
		if containsOutcomeSignal(outcome.Signals, app.OutcomeSignalResultsAvailable) {
			return browserRevision2NeedsMore(assessment, app.OutcomeSignalResultsAvailable, browserStageIdentifyTarget, outcome.Refs)
		}
		assessment.Status, assessment.ReasonCode = app.AssessmentBlocked, "public_target_not_found"
	case browserStageIdentifyTarget:
		if containsOutcomeSignal(outcome.Signals, app.OutcomeSignalPublicTargetResolved) {
			if !recordBrowserPublicTarget(state, outcome.Refs) {
				assessment.Status, assessment.ReasonCode = app.AssessmentBlocked, "public_target_evidence_invalid"
				return assessment
			}
			return browserRevision2NeedsMore(assessment, app.OutcomeSignalPublicTargetResolved, browserStageHealthCheck, outcome.Refs)
		}
		assessment.Status, assessment.ReasonCode = app.AssessmentBlocked, "public_target_unavailable"
	case browserStageHealthCheck:
		if containsOutcomeSignal(outcome.Signals, app.OutcomeSignalBrowserHealthy) {
			return browserRevision2NeedsMore(assessment, app.OutcomeSignalBrowserHealthy, BrowserStageScanTabs, nil)
		}
		assessment.Status, assessment.ReasonCode = app.AssessmentBlocked, "browser_environment_unavailable"
	case BrowserStageScanTabs:
		route := state.Route
		if route.Slots.TargetKind == string(app.TargetKindPublicNamedTarget) && state.Browser.Target.CanonicalURL != "" {
			route.Slots.TargetKind = "url"
			route.Slots.TargetRef = state.Browser.Target.CanonicalURL
		}
		selected, signal, reason := SelectBrowserInteractionTab(route, outcome.Refs)
		if reason != "" {
			assessment.Status, assessment.ReasonCode = app.AssessmentBlocked, reason
			return assessment
		}
		var refs []app.ResourceRef
		if selected != nil {
			refs = []app.ResourceRef{*selected}
		}
		return browserRevision2NeedsMore(assessment, signal, browserInteractionStageForTabSignal(signal), refs)
	case browserStageFocusExisting:
		return browserRevision2Acquired(assessment, outcome, app.OutcomeSignalFocusCompleted, "browser_focus_failed")
	case browserStageOpenNew:
		return browserRevision2Acquired(assessment, outcome, app.OutcomeSignalOpenCompleted, "browser_open_failed")
	case browserStageNavigateBlank:
		return browserRevision2Acquired(assessment, outcome, app.OutcomeSignalNavigateCompleted, "browser_navigate_failed")
	case browserStageSettleHidden, BrowserStageSettleAfterAction, browserStageSettleVisible:
		if containsOutcomeSignal(outcome.Signals, app.OutcomeSignalTargetSettled) {
			next := BrowserStageSnapshotHidden
			signal := app.OutcomeSignalHiddenTargetSettled
			if node.Stage == BrowserStageSettleAfterAction {
				next = BrowserStageSnapshotAfterAction
				signal = app.OutcomeSignalActionTargetSettled
			} else if node.Stage == browserStageSettleVisible {
				next = browserStageSnapshotVisible
				signal = app.OutcomeSignalVisibleTargetSettled
			}
			return browserRevision2NeedsMore(assessment, signal, next, outcome.Refs)
		}
		assessment.Status, assessment.ReasonCode = app.AssessmentBlocked, browserCommandFailureReason(outcome, "browser_settle_timeout")
	case BrowserStageSnapshotHidden:
		refs, reason := BrowserRevision2ValidatedSnapshot(state, outcome, app.BrowserPresentationHidden)
		if reason == "" && interaction && !browserSnapshotHasInteractionEvidence(refs) {
			reason = "browser_snapshot_not_ready"
		}
		if reason == "browser_snapshot_route_changed" || reason == "browser_snapshot_not_ready" {
			return browserRevision2SnapshotRetry(state, assessment, "hidden_snapshot_drifted", app.OutcomeSignalHiddenSnapshotDrifted, browserStageSettleHidden)
		}
		if reason != "" {
			assessment.Status, assessment.ReasonCode = app.AssessmentBlocked, reason
			return assessment
		}
		if interaction {
			freezeBrowserGoalContract(state, refs)
			return browserRevision2NeedsMore(assessment, app.OutcomeSignalTargetValidated, BrowserStageAssessGoalInitial, refs)
		}
		recordBrowserHiddenResult(state, refs, outcome.ToolCallID, nil)
		return browserRevision2NeedsMore(assessment, app.OutcomeSignalTargetValidated, browserStagePresentVisible, BrowserPresentationRefs(state, refs))
	case browserStageChooseAndClick:
		switch {
		case containsOutcomeSignal(outcome.Signals, app.OutcomeSignalInteractionLoopDetected):
			assessment.Status, assessment.ReasonCode = app.AssessmentBlocked, "interaction_loop_detected"
		case containsOutcomeSignal(outcome.Signals, app.OutcomeSignalUnsafeClickTarget):
			assessment.Status, assessment.ReasonCode = app.AssessmentBlocked, "unsafe_click_target"
		case containsOutcomeSignal(outcome.Signals, app.OutcomeSignalSnapshotStale):
			assessment.Status, assessment.ReasonCode = app.AssessmentBlocked, "snapshot_stale"
		case containsOutcomeSignal(outcome.Signals, app.OutcomeSignalClickCompleted):
			state.Browser.CompletedClicks++
			return browserRevision2NeedsMore(assessment, app.OutcomeSignalClickCompleted, BrowserStageSettleAfterAction, outcome.Refs)
		default:
			assessment.Status, assessment.ReasonCode = app.AssessmentBlocked, "browser_click_failed"
		}
	case BrowserStageSnapshotAfterAction:
		refs, reason := BrowserRevision2ValidatedSnapshot(state, outcome, app.BrowserPresentationHidden)
		if reason == "" && browserSnapshotOutcomeRepeated(refs) {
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
		refs = BrowserTransitionRefs(node.OutcomeRefs, refs)
		return browserRevision2NeedsMore(assessment, app.OutcomeSignalInteractionVerificationRequired, BrowserStageValidateTransition, refs)
	case BrowserStageValidateTransition:
		if containsOutcomeSignal(outcome.Signals, app.OutcomeSignalTargetValidated) {
			return browserRevision2NeedsMore(assessment, app.OutcomeSignalTargetValidated, BrowserStageAssessGoalAfterAction, append(node.OutcomeRefs, outcome.Refs...))
		}
		assessment.Status, assessment.ReasonCode = app.AssessmentBlocked, "interaction_transition_invalid"
	case BrowserStageAssessGoalInitial, BrowserStageAssessGoalAfterAction:
		switch {
		case containsOutcomeSignal(outcome.Signals, app.OutcomeSignalInteractionGoalSatisfied):
			refs := CurrentBrowserSnapshotRefs(node.OutcomeRefs)
			recordBrowserHiddenResult(state, refs, outcome.ToolCallID, browserGoalEvidenceRefs(outcome.Refs))
			return browserRevision2NeedsMore(assessment, app.OutcomeSignalInteractionGoalSatisfied, browserStagePresentVisible, BrowserPresentationRefs(state, refs))
		case containsOutcomeSignal(outcome.Signals, app.OutcomeSignalInteractionProgress):
			if state.Browser.CompletedClicks >= browserInteractionMaxClicks {
				assessment.Status, assessment.ReasonCode = app.AssessmentBlocked, "interaction_attempt_limit"
				return assessment
			}
			refs := CurrentBrowserSnapshotRefs(node.OutcomeRefs)
			return browserRevision2NeedsMore(assessment, app.OutcomeSignalInteractionProgress, browserStageChooseAndClick, refs)
		default:
			assessment.Status, assessment.ReasonCode = app.AssessmentBlocked, "interaction_goal_not_satisfied"
		}
	case BrowserStageVisualInspect:
		if containsOutcomeSignal(outcome.Signals, app.OutcomeSignalVisualEvidenceAvailable) && recordBrowserVisualEvidence(state, outcome.Refs) {
			return browserRevision2NeedsMore(assessment, app.OutcomeSignalVisualEvidenceAvailable, browserStagePresentVisible, BrowserPresentationRefs(state, nil))
		}
		assessment.Status, assessment.ReasonCode = app.AssessmentBlocked, "browser_visual_inspection_failed"
	case browserStagePresentVisible:
		if containsOutcomeSignal(outcome.Signals, app.OutcomeSignalOpenCompleted) {
			return browserRevision2NeedsMore(assessment, app.OutcomeSignalPresentationOpened, browserStageSettleVisible, outcome.Refs)
		}
		assessment.Status, assessment.ReasonCode = app.AssessmentBlocked, "browser_presentation_failed"
	case browserStageSnapshotVisible:
		refs, reason := BrowserRevision2ValidatedSnapshot(state, outcome, app.BrowserPresentationVisible)
		if reason == "" && interaction && !browserSnapshotHasInteractionEvidence(refs) {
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
		if interaction {
			if assertion, equivalent := browserPresentationEquivalent(state, refs); equivalent {
				assessment.Status, assessment.ReasonCode = app.AssessmentComplete, "browser_visible_presentation_equivalent"
				assessment.SelectedRefs = append(refs, assertion)
				return assessment
			}
			return browserRevision2NeedsMore(assessment, app.OutcomeSignalPresentationValidated, BrowserStageAssessGoalVisible, refs)
		}
		assessment.Status, assessment.ReasonCode = app.AssessmentComplete, "browser_visible_result_verified"
		assessment.SelectedRefs = refs
	case BrowserStageAssessGoalVisible:
		if containsOutcomeSignal(outcome.Signals, app.OutcomeSignalInteractionGoalSatisfied) {
			assessment.Status, assessment.ReasonCode = app.AssessmentComplete, "browser_visible_goal_verified"
			assessment.SelectedRefs = append(CurrentBrowserSnapshotRefs(node.OutcomeRefs), outcome.Refs...)
			if state.Browser.Result != nil {
				state.Browser.Result.GoalEvidenceRefs = browserGoalEvidenceRefs(outcome.Refs)
				state.Browser.Result.GoalAssessmentCallID = outcome.ToolCallID
				state.Browser.Result.VerifiedAt = time.Now().UTC()
			}
		} else {
			assessment.Status, assessment.ReasonCode = app.AssessmentBlocked, "browser_visible_goal_not_satisfied"
		}
	default:
		assessment.Status, assessment.ReasonCode = app.AssessmentBlocked, "browser_revision2_stage_invalid"
	}
	return assessment
}

func recordBrowserVisualEvidence(state *app.WorkflowState, refs []app.ResourceRef) bool {
	if state == nil || state.Browser == nil {
		return false
	}
	for _, ref := range refs {
		if ref.Kind != "browser_visual_evidence" || strings.TrimSpace(ref.Ref) == "" {
			continue
		}
		sessionGeneration, sessionErr := strconv.ParseUint(ref.Attributes["session_generation"], 10, 64)
		pageGeneration, pageErr := strconv.ParseUint(ref.Attributes["page_generation"], 10, 64)
		createdAt, timeErr := time.Parse(time.RFC3339Nano, ref.Attributes["created_at"])
		if sessionErr != nil || pageErr != nil || timeErr != nil || sessionGeneration == 0 || pageGeneration == 0 ||
			ref.Attributes["page_id"] == "" || ref.Attributes["snapshot_id"] == "" || ref.Attributes["snapshot_digest"] == "" ||
			ref.Attributes["screenshot_ref"] == "" || ref.Attributes["screenshot_digest"] == "" {
			return false
		}
		state.Browser.VisualEvidence = append(state.Browser.VisualEvidence, app.BrowserVisualEvidence{
			EvidenceID: ref.Ref, Reason: ref.Attributes["reason"], SessionGeneration: sessionGeneration,
			PageGeneration: pageGeneration, PageID: ref.Attributes["page_id"], SnapshotID: ref.Attributes["snapshot_id"],
			SnapshotDigest: ref.Attributes["snapshot_digest"], ScreenshotRef: ref.Attributes["screenshot_ref"],
			ScreenshotDigest: ref.Attributes["screenshot_digest"], NormalizedURL: ref.Attributes["normalized_url"],
			Summary: ref.Attributes["summary"], Model: ref.Attributes["model"], Stale: false, CreatedAt: createdAt.UTC(),
		})
		return true
	}
	return false
}

func browserRevision2Acquired(assessment app.NodeAssessment, outcome app.ToolOutcome, signal app.OutcomeSignal, failure string) app.NodeAssessment {
	if containsOutcomeSignal(outcome.Signals, signal) {
		return browserRevision2NeedsMore(assessment, signal, browserStageSettleHidden, outcome.Refs)
	}
	assessment.Status, assessment.ReasonCode = app.AssessmentBlocked, browserCommandFailureReason(outcome, failure)
	return assessment
}

func browserRevision2NeedsMore(assessment app.NodeAssessment, signal app.OutcomeSignal, reason string, refs []app.ResourceRef) app.NodeAssessment {
	assessment.Status = app.AssessmentNeedsMoreEvidence
	assessment.Signals = []app.OutcomeSignal{signal}
	assessment.ReasonCode = reason
	if refs != nil {
		assessment.SelectedRefs = refs
	}
	return assessment
}

func browserRevision2SnapshotRetry(state *app.WorkflowState, assessment app.NodeAssessment, transitionID string, signal app.OutcomeSignal, stage string) app.NodeAssessment {
	node := state.Nodes[assessment.NodeID]
	if node.TransitionActivations[app.TransitionID(transitionID)] >= BrowserSnapshotSettleRetryLimit {
		assessment.Status, assessment.ReasonCode = app.AssessmentBlocked, "browser_snapshot_not_ready"
		return assessment
	}
	return browserRevision2NeedsMore(assessment, signal, stage, []app.ResourceRef{})
}

func browserRevision2TransitionInstruction(assessment app.NodeAssessment) string {
	if assessment.ReasonCode == "" {
		return ""
	}
	return "workflow_stage: " + assessment.ReasonCode
}

func BrowserRevision2ValidatedSnapshot(state *app.WorkflowState, outcome app.ToolOutcome, presentation app.BrowserPresentation) ([]app.ResourceRef, string) {
	if !containsOutcomeSignal(outcome.Signals, app.OutcomeSignalSnapshotAvailable) {
		return nil, "browser_snapshot_unavailable"
	}
	page, snapshot, ok := BrowserSnapshotRefs(outcome.Refs)
	if !ok {
		return nil, "browser_snapshot_identity_missing"
	}
	liveURL := page.Attributes["url"]
	if !browserLoginResumeURLUsable(liveURL) ||
		!browserActionSnapshotRouteAllowed(state, outcome.NodeID) && !BrowserPresentationURLMatchesRoute(state, liveURL) {
		return nil, "browser_route_diverged"
	}
	if browserSnapshotRouteChangedAfterSettle(state, outcome.NodeID, liveURL) {
		return nil, "browser_snapshot_route_changed"
	}
	if strings.TrimSpace(snapshot.Attributes["digest"]) == "" || strings.TrimSpace(snapshot.Attributes["content_digest"]) == "" {
		return nil, "browser_snapshot_empty"
	}
	generation := BrowserRefGeneration(snapshot)
	if generation == 0 {
		return nil, "browser_session_generation_missing"
	}
	expectedPresentation := string(presentation)
	if got := snapshot.Attributes["presentation"]; got != "" && got != expectedPresentation {
		return nil, "browser_snapshot_presentation_mismatch"
	}
	validated := append([]app.ResourceRef(nil), outcome.Refs...)
	for index := range validated {
		validated[index].Attributes = cloneStringMap(validated[index].Attributes)
		if validated[index].Kind == "browser_page" {
			validated[index].Attributes["url"] = BrowserSafeResultURL(state.Browser.Target, liveURL)
		}
	}
	return validated, ""
}

func browserSnapshotRouteChangedAfterSettle(state *app.WorkflowState, nodeID app.WorkflowNodeID, liveURL string) bool {
	if state == nil {
		return false
	}
	node, ok := state.Nodes[nodeID]
	if !ok {
		return false
	}
	for index := len(node.OutcomeRefs) - 1; index >= 0; index-- {
		ref := node.OutcomeRefs[index]
		if ref.Kind != "browser_page" ||
			strings.TrimSpace(ref.Attributes["state_digest"]) == "" ||
			strings.TrimSpace(ref.Attributes["url"]) == "" {
			continue
		}
		return !sameBrowserDocumentRoute(ref.Attributes["url"], liveURL)
	}
	return false
}

func sameBrowserDocumentRoute(leftRaw, rightRaw string) bool {
	left, leftErr := url.Parse(strings.TrimSpace(leftRaw))
	right, rightErr := url.Parse(strings.TrimSpace(rightRaw))
	if leftErr != nil || rightErr != nil || !sameBrowserOrigin(leftRaw, rightRaw) {
		return false
	}
	leftPath := left.EscapedPath()
	if leftPath == "" {
		leftPath = "/"
	}
	rightPath := right.EscapedPath()
	if rightPath == "" {
		rightPath = "/"
	}
	return leftPath == rightPath && left.EscapedFragment() == right.EscapedFragment()
}

func browserSnapshotHasInteractionEvidence(refs []app.ResourceRef) bool {
	for _, ref := range refs {
		if ref.Kind == "browser_element" && strings.TrimSpace(ref.Ref) != "" {
			return true
		}
	}
	return false
}
