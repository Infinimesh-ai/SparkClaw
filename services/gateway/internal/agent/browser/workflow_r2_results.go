package browser

import (
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

func cloneStringMap(in map[string]string) map[string]string {
	out := make(map[string]string, len(in))
	for key, value := range in {
		out[key] = value
	}
	return out
}

func BrowserSnapshotRefs(refs []app.ResourceRef) (app.ResourceRef, app.ResourceRef, bool) {
	var page, snapshot app.ResourceRef
	for _, ref := range refs {
		switch ref.Kind {
		case "browser_page":
			page = ref
		case "browser_snapshot":
			snapshot = ref
		}
	}
	return page, snapshot, page.Ref != "" && snapshot.Ref != ""
}

func BrowserRefGeneration(ref app.ResourceRef) uint64 {
	value, _ := strconv.ParseUint(strings.TrimSpace(ref.Attributes["session_generation"]), 10, 64)
	return value
}

func freezeBrowserGoalContract(state *app.WorkflowState, refs []app.ResourceRef) {
	if state.Browser.Goal != nil {
		return
	}
	_, snapshot, _ := BrowserSnapshotRefs(refs)
	state.Browser.Goal = &app.BrowserGoalContract{
		GoalID: "browser_goal_" + state.Intent.SourceTurnID, SchemaVersion: app.BrowserGoalContractSchemaVersion,
		OwnerGoal:        state.Route.Slots.Query,
		RequiredCriteria: []string{strings.TrimSpace(state.Route.Slots.Query)},
		ForbiddenEffects: []string{"typing", "form_submission", "credential_entry", "payment", "upload", "deletion", "external_send"},
		Target:           state.Browser.Target, MaxClicks: browserInteractionMaxClicks,
		CreatedFromSnapshotID: snapshot.Ref, CreatedAt: time.Now().UTC(),
	}
}

func recordBrowserHiddenResult(state *app.WorkflowState, refs []app.ResourceRef, callID string, citations []string) {
	page, snapshot, ok := BrowserSnapshotRefs(refs)
	if !ok {
		return
	}
	safeURL := BrowserSafeResultURL(state.Browser.Target, page.Attributes["url"])
	state.Browser.Result = &app.BrowserResultEvidence{
		ID: "browser_result_" + callID, SchemaVersion: 2, Target: state.Browser.Target,
		HiddenSession: app.BrowserSessionRef{
			OwnerID: page.Attributes["owner_id"], ProfileID: page.Attributes["profile_id"],
			Presentation: app.BrowserPresentationHidden, Generation: BrowserRefGeneration(snapshot),
			ProviderSessionRef: snapshot.Attributes["provider_session_ref"],
		},
		HiddenPageID: page.Ref, HiddenSnapshotID: snapshot.Ref, HiddenSnapshotDigest: snapshot.Attributes["digest"],
		HiddenContentDigest:  snapshot.Attributes["content_digest"],
		GoalAssessmentCallID: callID, GoalEvidenceRefs: citations,
		SourceToolCallIDs: []string{snapshot.Provenance, callID},
	}
	state.Browser.Result.Target.CanonicalURL = safeURL
	state.Browser.Result.Target.RedactedURL = safeURL
}

func recordBrowserVisibleResult(state *app.WorkflowState, refs []app.ResourceRef, callID string) {
	if state.Browser.Result == nil {
		return
	}
	page, snapshot, ok := BrowserSnapshotRefs(refs)
	if !ok {
		return
	}
	state.Browser.Result.VisibleSession = app.BrowserSessionRef{
		OwnerID: page.Attributes["owner_id"], ProfileID: page.Attributes["profile_id"],
		Presentation: app.BrowserPresentationVisible, Generation: BrowserRefGeneration(snapshot),
		ProviderSessionRef: snapshot.Attributes["provider_session_ref"],
	}
	state.Browser.Result.VisiblePageID = page.Ref
	state.Browser.Result.VisibleSnapshotID = snapshot.Ref
	state.Browser.Result.VisibleSnapshotDigest = snapshot.Attributes["digest"]
	state.Browser.Result.VisibleContentDigest = snapshot.Attributes["content_digest"]
	state.Browser.Result.SourceToolCallIDs = appendUniqueString(state.Browser.Result.SourceToolCallIDs, callID)
	state.Browser.Result.VerifiedAt = time.Now().UTC()
}

func browserPresentationEquivalent(state *app.WorkflowState, refs []app.ResourceRef) (app.ResourceRef, bool) {
	if state == nil || state.Browser == nil || state.Browser.Result == nil {
		return app.ResourceRef{}, false
	}
	result := state.Browser.Result
	page, snapshot, ok := BrowserSnapshotRefs(refs)
	if !ok || result.GoalAssessmentCallID == "" || result.HiddenContentDigest == "" ||
		result.HiddenContentDigest != snapshot.Attributes["content_digest"] ||
		result.HiddenSession.OwnerID == "" || result.HiddenSession.OwnerID != page.Attributes["owner_id"] ||
		result.HiddenSession.ProfileID == "" || result.HiddenSession.ProfileID != page.Attributes["profile_id"] {
		return app.ResourceRef{}, false
	}
	assertionID := app.NewID("browser_presentation_equivalence")
	result.PresentationEquivalent = true
	result.PresentationAssertionID = assertionID
	result.VerifiedAt = time.Now().UTC()
	return app.ResourceRef{
		Kind: "browser_presentation_equivalence", Ref: assertionID,
		Provenance: snapshot.Provenance,
		Attributes: map[string]string{
			"hidden_snapshot_id": result.HiddenSnapshotID, "visible_snapshot_id": snapshot.Ref,
			"content_equivalent": "true", "route_consistent": "true", "profile_equivalent": "true",
		},
	}, true
}

func BrowserPresentationRefs(state *app.WorkflowState, refs []app.ResourceRef) []app.ResourceRef {
	if state == nil || state.Browser == nil || state.Browser.Result == nil {
		return refs
	}
	targetURL := state.Browser.Result.Target.CanonicalURL
	presentation := app.ResourceRef{
		Kind: "browser_result_url", Ref: targetURL,
		Provenance: state.Browser.Result.HiddenSnapshotID,
		Attributes: map[string]string{"redacted_url": state.Browser.Result.Target.RedactedURL},
	}
	// An explicit screenshot inserts a visual stage before presentation. Keep
	// its current trusted identity until that stage binds its arguments; a URL
	// alone cannot authorize a generation-bound screenshot. The visual stage
	// calls this with nil refs afterward and returns to ordinary presentation.
	if browserVisualReason(state.Route) != "" {
		if page, snapshot, ok := BrowserSnapshotRefs(CurrentBrowserSnapshotRefs(refs)); ok {
			return []app.ResourceRef{page, snapshot, presentation}
		}
	}
	return []app.ResourceRef{presentation}
}

func BrowserPresentationURLMatchesRoute(state *app.WorkflowState, candidateURL string) bool {
	if state == nil || !browserLoginResumeURLUsable(candidateURL) {
		return false
	}
	interaction := state.Plan.ProfileID == app.WorkflowBrowserInteraction
	switch state.Route.Slots.TargetKind {
	case "url", string(app.TargetKindExplicitURL):
		targetURL := state.Route.Slots.TargetRef
		if BrowserTargetMatchesURL(targetURL, state.Route.Facts["browser_destination"], candidateURL) {
			return true
		}
		return interaction && (app.BrowserRouteStaysOnSite(targetURL, candidateURL) || browserValidatedActionRouteMatches(state, candidateURL))
	case string(app.TargetKindBrowserCurrentTab):
		return interaction
	case string(app.TargetKindPublicNamedTarget):
		if state.Browser == nil || state.Browser.Target.TargetKind != app.BrowserTargetInfoResolved {
			return false
		}
		targetURL := state.Browser.Target.CanonicalURL
		if NormalizeBrowserURL(targetURL) == NormalizeBrowserURL(candidateURL) {
			return true
		}
		return interaction && (app.BrowserRouteStaysOnSite(targetURL, candidateURL) || browserValidatedActionRouteMatches(state, candidateURL))
	default:
		return false
	}
}

// browserValidatedActionRouteMatches accepts the site that the newest
// validated owner-goal action reached. Following a link to another site or
// submitting a search is the action's verified effect, not a divergence;
// later snapshots and the handed-off page must stay on that site.
func browserValidatedActionRouteMatches(state *app.WorkflowState, candidateURL string) bool {
	if state == nil || state.Browser == nil {
		return false
	}
	for index := len(state.Browser.Actions) - 1; index >= 0; index-- {
		action := state.Browser.Actions[index]
		if !action.Validated || action.RouteOrigin == "" {
			continue
		}
		return app.BrowserRouteStaysOnSite(action.RouteOrigin, candidateURL)
	}
	return false
}

// browserActionSnapshotRouteAllowed decides the route rule for the fresh
// snapshot right after an action of the merged interaction. The action
// itself caused any navigation, so every http(s) page is accepted here and
// recorded on the action; browser.validate_transition and the goal
// assessment then decide whether that page is the owner's progress.
func browserActionSnapshotRouteAllowed(state *app.WorkflowState, nodeID app.WorkflowNodeID) bool {
	if !IsBrowserInteractionR4(state) || state.Browser == nil || len(state.Browser.Actions) == 0 {
		return false
	}
	node, ok := state.Nodes[nodeID]
	return ok && node.Stage == BrowserStageSnapshotAfterAction
}

func recordBrowserPublicTarget(state *app.WorkflowState, refs []app.ResourceRef) bool {
	if state == nil || state.Browser == nil {
		return false
	}
	var evidence *app.ResourceRef
	var targetURL string
	for index := range refs {
		switch refs[index].Kind {
		case "public_target_evidence":
			evidence = &refs[index]
		case "public_target_url":
			targetURL = NormalizeBrowserURL(refs[index].Ref)
		}
	}
	if evidence == nil || strings.TrimSpace(evidence.Ref) == "" || targetURL == "" ||
		NormalizeBrowserURL(evidence.Attributes["normalized_final_url"]) != targetURL ||
		evidence.Attributes["safety_gate_status"] != "passed" {
		return false
	}
	resultIndex, err := strconv.Atoi(evidence.Attributes["info_result_index"])
	if err != nil || resultIndex < 0 {
		return false
	}
	createdAt, err := time.Parse(time.RFC3339Nano, evidence.Attributes["created_at"])
	if err != nil {
		return false
	}
	state.Browser.PublicTarget = &app.BrowserPublicTargetEvidence{
		EvidenceID:         evidence.Ref,
		ResolutionSource:   evidence.Attributes["resolution_source"],
		OwnerTargetPhrase:  evidence.Attributes["owner_target_phrase"],
		RequestedSurface:   evidence.Attributes["requested_surface_kind"],
		InfoRequestID:      evidence.Attributes["info_request_id"],
		InfoResultIndex:    &resultIndex,
		SourceResultRef:    evidence.Attributes["source_result_ref"],
		CanonicalEntryURL:  NormalizeBrowserURL(evidence.Attributes["canonical_entry_url"]),
		NormalizedFinalURL: targetURL,
		SafetyGateStatus:   evidence.Attributes["safety_gate_status"],
		CreatedAt:          createdAt.UTC(),
	}
	state.Browser.Target.TargetKind = app.BrowserTargetInfoResolved
	state.Browser.Target.CanonicalURL = targetURL
	state.Browser.Target.RoutePath = ""
	state.Browser.Target.RouteFragment = ""
	if parsed, parseErr := url.Parse(targetURL); parseErr == nil {
		state.Browser.Target.RoutePath = parsed.EscapedPath()
		state.Browser.Target.RouteFragment = parsed.Fragment
	}
	state.Browser.Target.QueryProvenance = app.BrowserQueryProviderVolatile
	state.Browser.Target.RedactedURL = targetURL
	return true
}

func sameBrowserOrigin(left, right string) bool {
	leftURL, leftErr := url.Parse(strings.TrimSpace(left))
	rightURL, rightErr := url.Parse(strings.TrimSpace(right))
	if leftErr != nil || rightErr != nil || leftURL.Hostname() == "" || rightURL.Hostname() == "" {
		return false
	}
	return strings.EqualFold(leftURL.Scheme, rightURL.Scheme) &&
		strings.EqualFold(leftURL.Hostname(), rightURL.Hostname()) &&
		leftURL.Port() == rightURL.Port()
}

func BrowserTransitionRefs(existing, after []app.ResourceRef) []app.ResourceRef {
	refs := make([]app.ResourceRef, 0, len(existing)+len(after))
	actionRefs := map[string]bool{}
	for _, ref := range existing {
		if ref.Kind == "browser_click" || ref.Kind == "browser_draft" {
			actionRefs[ref.Ref] = true
		}
	}
	for _, ref := range existing {
		switch ref.Kind {
		case "browser_snapshot":
			ref.Kind = "browser_before_snapshot"
			refs = append(refs, ref)
		case "browser_click", "browser_draft":
			refs = append(refs, ref)
		case "browser_element":
			if actionRefs[ref.Ref] {
				refs = append(refs, ref)
			}
		}
	}
	for _, ref := range after {
		switch ref.Kind {
		case "browser_snapshot":
			beforeCopy := ref
			beforeCopy.Kind = "browser_after_snapshot"
			refs = append(refs, beforeCopy, ref)
		default:
			refs = append(refs, ref)
		}
	}
	return refs
}

func browserGoalEvidenceRefs(refs []app.ResourceRef) []string {
	out := []string{}
	for _, ref := range refs {
		if ref.Kind == "browser_goal_assessment" {
			for _, value := range strings.Split(ref.Attributes["evidence_refs"], ",") {
				if value = strings.TrimSpace(value); value != "" {
					out = appendUniqueString(out, value)
				}
			}
		}
	}
	return out
}
