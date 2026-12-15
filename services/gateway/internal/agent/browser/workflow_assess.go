package browser

import (
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

func assessBrowserAcquisition(state *app.WorkflowState, outcome app.ToolOutcome) app.NodeAssessment {
	assessment := baseNodeAssessment(outcome)
	if state == nil || state.Browser == nil {
		assessment.Status, assessment.ReasonCode = app.AssessmentBlocked, "browser_state_missing"
		return assessment
	}
	node := state.Nodes[outcome.NodeID]
	switch node.Stage {
	case browserStageDiscoverTarget:
		if containsOutcomeSignal(outcome.Signals, app.OutcomeSignalResultsAvailable) {
			return browserNeedsMore(assessment, app.OutcomeSignalResultsAvailable, browserStageIdentifyTarget, outcome.Refs)
		}
		assessment.Status, assessment.ReasonCode = app.AssessmentBlocked, "public_target_not_found"
	case browserStageIdentifyTarget:
		if containsOutcomeSignal(outcome.Signals, app.OutcomeSignalPublicTargetResolved) {
			if !recordBrowserPublicTarget(state, outcome.Refs) {
				assessment.Status, assessment.ReasonCode = app.AssessmentBlocked, "public_target_evidence_invalid"
				return assessment
			}
			return browserNeedsMore(assessment, app.OutcomeSignalPublicTargetResolved, browserStageHealthCheck, outcome.Refs)
		}
		assessment.Status, assessment.ReasonCode = app.AssessmentBlocked, "public_target_unavailable"
	case browserStageHealthCheck:
		if containsOutcomeSignal(outcome.Signals, app.OutcomeSignalBrowserHealthy) {
			return browserNeedsMore(assessment, app.OutcomeSignalBrowserHealthy, BrowserStageScanTabs, nil)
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
		return browserNeedsMore(assessment, signal, browserInteractionStageForTabSignal(signal), refs)
	case browserStageFocusExisting:
		return browserAcquired(assessment, outcome, app.OutcomeSignalFocusCompleted, "browser_focus_failed")
	case browserStageOpenNew:
		return browserAcquired(assessment, outcome, app.OutcomeSignalOpenCompleted, "browser_open_failed")
	case browserStageNavigateBlank:
		return browserAcquired(assessment, outcome, app.OutcomeSignalNavigateCompleted, "browser_navigate_failed")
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
			return browserNeedsMore(assessment, signal, next, outcome.Refs)
		}
		assessment.Status, assessment.ReasonCode = app.AssessmentBlocked, browserCommandFailureReason(outcome, "browser_settle_timeout")
	case BrowserStageSnapshotHidden:
		refs, reason := BrowserValidatedSnapshot(state, outcome, app.BrowserPresentationHidden)
		if reason == "browser_snapshot_route_changed" {
			return browserSnapshotRetry(state, assessment, "hidden_snapshot_drifted", app.OutcomeSignalHiddenSnapshotDrifted, browserStageSettleHidden)
		}
		if reason != "" {
			assessment.Status, assessment.ReasonCode = app.AssessmentBlocked, reason
			return assessment
		}
		recordBrowserHiddenResult(state, refs, outcome.ToolCallID, nil)
		return browserNeedsMore(assessment, app.OutcomeSignalTargetValidated, browserStagePresentVisible, BrowserPresentationRefs(state, refs))
	case BrowserStageVisualInspect:
		if containsOutcomeSignal(outcome.Signals, app.OutcomeSignalVisualEvidenceAvailable) && recordBrowserVisualEvidence(state, outcome.Refs) {
			return browserNeedsMore(assessment, app.OutcomeSignalVisualEvidenceAvailable, browserStagePresentVisible, BrowserPresentationRefs(state, nil))
		}
		assessment.Status, assessment.ReasonCode = app.AssessmentBlocked, "browser_visual_inspection_failed"
	case browserStagePresentVisible:
		if containsOutcomeSignal(outcome.Signals, app.OutcomeSignalOpenCompleted) {
			return browserNeedsMore(assessment, app.OutcomeSignalPresentationOpened, browserStageSettleVisible, outcome.Refs)
		}
		assessment.Status, assessment.ReasonCode = app.AssessmentBlocked, "browser_presentation_failed"
	case browserStageSnapshotVisible:
		refs, reason := BrowserValidatedSnapshot(state, outcome, app.BrowserPresentationVisible)
		if reason == "browser_snapshot_route_changed" {
			return browserSnapshotRetry(state, assessment, "visible_snapshot_drifted", app.OutcomeSignalVisibleSnapshotDrifted, browserStageSettleVisible)
		}
		if reason != "" {
			assessment.Status, assessment.ReasonCode = app.AssessmentBlocked, reason
			return assessment
		}
		recordBrowserVisibleResult(state, refs, outcome.ToolCallID)
		assessment.Status, assessment.ReasonCode = app.AssessmentComplete, "browser_visible_result_verified"
		assessment.SelectedRefs = refs
	default:
		assessment.Status, assessment.ReasonCode = app.AssessmentBlocked, "browser_stage_invalid"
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

func browserAcquired(assessment app.NodeAssessment, outcome app.ToolOutcome, signal app.OutcomeSignal, failure string) app.NodeAssessment {
	if containsOutcomeSignal(outcome.Signals, signal) {
		return browserNeedsMore(assessment, signal, browserStageSettleHidden, outcome.Refs)
	}
	assessment.Status, assessment.ReasonCode = app.AssessmentBlocked, browserCommandFailureReason(outcome, failure)
	return assessment
}

func browserNeedsMore(assessment app.NodeAssessment, signal app.OutcomeSignal, reason string, refs []app.ResourceRef) app.NodeAssessment {
	assessment.Status = app.AssessmentNeedsMoreEvidence
	assessment.Signals = []app.OutcomeSignal{signal}
	assessment.ReasonCode = reason
	if refs != nil {
		assessment.SelectedRefs = refs
	}
	return assessment
}

func browserSnapshotRetry(state *app.WorkflowState, assessment app.NodeAssessment, transitionID string, signal app.OutcomeSignal, stage string) app.NodeAssessment {
	node := state.Nodes[assessment.NodeID]
	if node.TransitionActivations[app.TransitionID(transitionID)] >= BrowserSnapshotSettleRetryLimit {
		assessment.Status, assessment.ReasonCode = app.AssessmentBlocked, "browser_snapshot_not_ready"
		return assessment
	}
	return browserNeedsMore(assessment, signal, stage, []app.ResourceRef{})
}

func browserTransitionInstruction(assessment app.NodeAssessment) string {
	if assessment.ReasonCode == "" {
		return ""
	}
	return "workflow_stage: " + assessment.ReasonCode
}

func BrowserValidatedSnapshot(state *app.WorkflowState, outcome app.ToolOutcome, presentation app.BrowserPresentation) ([]app.ResourceRef, string) {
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
