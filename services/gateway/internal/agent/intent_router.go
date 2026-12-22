package agent

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/semanticrouting"
)

type IntentRoutingOutput struct {
	Route               app.RouteDecision         `json:"route"`
	Delivery            DeliveryDirective         `json:"delivery"`
	Decision            *app.IntentDecision       `json:"intent_decision,omitempty"`
	Proposal            *clarificationProposal    `json:"-"`
	Publication         *app.MessageContent       `json:"-"`
	PublicationLocators []app.MessageMediaLocator `json:"-"`
	ExpectedEndpoint    string                    `json:"-"`
}

type semanticIntentRouter struct {
	graph       *semanticrouting.Graph
	calibration semanticrouting.Calibration
}

func newSemanticIntentRouter(catalogRevision string, graph *semanticrouting.Graph) *semanticIntentRouter {
	if graph == nil || graph.CatalogRevision() != catalogRevision {
		panic("semantic routing graph does not match the capability Catalog")
	}
	return &semanticIntentRouter{graph: graph, calibration: semanticrouting.DefaultCalibration()}
}

// errRequestSplitSkipped lets the whole request enter routing, as a failed
// split does.
var errRequestSplitSkipped = errors.New("the request is routed without a split")

func (r Runtime) routeIntent(ctx context.Context, sessionID, runID, content string) (IntentRoutingOutput, error) {
	return r.routeIntentWithRequest(ctx, sessionID, runID, content, nil, nil, "")
}

func (r Runtime) routeIntentWithRequest(ctx context.Context, sessionID, runID, ownerText string, resources []app.MessagePart, locators []app.MessageMediaLocator, sourceKind app.MessageSourceKind) (IntentRoutingOutput, error) {
	history, err := r.routingInvocationHistory(ctx, sessionID, runID)
	if err != nil {
		return IntentRoutingOutput{}, err
	}
	history.Selected.Messages = withoutCurrentOwnerMessage(history.Selected.Messages, ownerText)
	return r.routeIntentWithHistory(ctx, sessionID, runID, ownerText, resources, locators, sourceKind, history)
}

func (r Runtime) routingInvocationHistory(ctx context.Context, sessionID, runID string) (invocationHistory, error) {
	if strings.TrimSpace(sessionID) == "" {
		return invocationHistory{}, nil
	}
	run, ok, err := r.store.GetRun(ctx, runID)
	if err != nil {
		return invocationHistory{}, fmt.Errorf("load routing history boundary: %w", err)
	}
	if !ok {
		if strings.TrimSpace(runID) == "" {
			runID = "run_context_only"
		}
		run = app.AgentRun{ID: runID, SessionID: sessionID, StartedAt: time.Now().UTC()}
	}
	excludeMessageID := ""
	if run.Workflow != nil {
		excludeMessageID = run.Workflow.Intent.SourceTurnID
	}
	return r.buildInvocationHistory(ctx, run, excludeMessageID)
}

func (r Runtime) routeIntentWithHistory(ctx context.Context, sessionID, runID, ownerText string, resources []app.MessagePart, locators []app.MessageMediaLocator, sourceKind app.MessageSourceKind, history invocationHistory) (IntentRoutingOutput, error) {
	if missing, _ := ctx.Value(sourceMessageFilesUnavailableKey{}).(bool); missing && strings.TrimSpace(ownerText) == "" {
		return r.terminalRouting(app.RouteClarify, "conversation_file_unavailable"), nil
	}
	if routing, mediaOnly, err := r.routeMediaOnlyMessage(ctx, sessionID, runID, ownerText, resources, locators, sourceKind); mediaOnly || err != nil {
		return routing, err
	}
	if r.semanticRouter == nil || r.semanticRouter.graph == nil {
		return IntentRoutingOutput{}, errors.New("semantic intent router is unavailable")
	}
	groundingContent := strings.TrimSpace(workflowprofile.SemanticRoutingContent(ownerText))
	content := groundingContent
	var delivery DeliveryDirective
	businessContent := content
	clientTimezone := ""
	run, hasRun, err := r.store.GetRun(ctx, runID)
	if err != nil {
		return IntentRoutingOutput{}, fmt.Errorf("load intent run: %w", err)
	}
	if hasRun && run.MessageContext != nil {
		clientTimezone = run.MessageContext.ClientTimezone
	}
	var documents workflowprofile.DocumentContextResolution
	if hasRun && run.MessageContext != nil && isExternalMCPInvocation(run.MessageContext.MCP) {
		documents = resolveExternalMCPDocumentContext(groundingContent, resources)
	} else {
		documents, err = r.resolveDocumentContextWithHistory(ctx, sessionID, groundingContent, resources, history)
		if err != nil {
			return IntentRoutingOutput{}, err
		}
	}
	missingCurrent, _ := ctx.Value(sourceMessageFilesUnavailableKey{}).(bool)
	if missingCurrent {
		documents = workflowprofile.DocumentContextResolution{Unavailable: true}
	}
	promptContext := newTreeRoutingPromptContext(resources, history.Selected, documents)
	provided := hasRun && providedTaskRun(run)
	promptContext.Provided = provided
	externalMCP := hasRun && run.MessageContext != nil && isExternalMCPInvocation(run.MessageContext.MCP)
	split, splitErr := requestSplit{}, errRequestSplitSkipped
	if !skipsRequestSplit(run, content) {
		split, splitErr = r.splitIntentRequest(ctx, sessionID, runID, content, sourceKind, promptContext, externalMCP, time.Duration(r.semanticRouter.calibration.SplitTimeoutMS)*time.Millisecond)
	}
	selected := selectedClarification(ctx)
	if provided && (errors.Is(splitErr, errExternalRequestIncomplete) || splitErr == nil && split.DeliveryMode == "explicit_external") {
		return r.terminalRouting(app.RouteBlocked, ReasonExternalDeliveryUnsupported), nil
	}
	if errors.Is(splitErr, errExternalRequestIncomplete) {
		return r.terminalRouting(app.RouteClarify, "delivery_split_unavailable"), nil
	}
	if splitErr == nil {
		// The split names the channel and recipient; Message Control resolves
		// them to one registered endpoint and the owner approves the exact send.
		if delivery, err = splitDeliveryDirective(split); err != nil {
			return r.terminalRouting(app.RouteClarify, "delivery_confirmation_required"), nil
		}
	}
	expectedEndpoint := ""
	if delivery.ExplicitExternal {
		if expectedEndpoint, err = r.deliveryEndpoint(ctx, run, delivery); err != nil {
			return r.terminalRouting(deliveryEndpointRouting(err)), nil
		}
	}
	if split.Deferred {
		if sourceKind == app.MessageSourceTimer {
			return r.terminalRouting(app.RouteBlocked, "deferred_request_requires_schedule"), nil
		}
		for _, d := range documents.References {
			if strings.HasPrefix(d.Ref, "conversation-files/") {
				return r.terminalRouting(app.RouteClarify, "deferred_file_unavailable"), nil
			}
		}
	}
	if splitErr == nil {
		businessContent = strings.TrimSpace(split.BusinessSpan)
		if businessContent == "" {
			return r.routePureDelivery(ctx, run, content, split, delivery, resources, locators, sourceKind, history, documents, selected, expectedEndpoint)
		}
		// Only the exact business span enters the routing decision and grounding.
		if externalMCP {
			documents = resolveExternalMCPDocumentContext(businessContent, resources)
		} else {
			documents, err = r.resolveDocumentContextWithHistory(ctx, sessionID, businessContent, resources, history)
			if err != nil {
				return IntentRoutingOutput{}, err
			}
		}
	}
	if missingCurrent {
		documents = workflowprofile.DocumentContextResolution{Unavailable: true}
	}
	if selected == nil && !split.Deferred && len(resources) == 0 && len(locators) == 0 && !missingCurrent {
		if !delivery.ExplicitExternal {
			if followup, ok, err := r.domainRouteFollowup(ctx, run, businessContent, history.MessageCandidates); ok || err != nil {
				if err != nil {
					return IntentRoutingOutput{}, err
				}
				return IntentRoutingOutput{Route: followup}, nil
			}
		}
		if route, ok := r.domainDirectRoute(businessContent); ok {
			return IntentRoutingOutput{Route: route, Delivery: delivery, ExpectedEndpoint: expectedEndpoint}, nil
		}
	}
	if selected != nil && selected.choice.Kind == "file" {
		var valid bool
		documents, valid = selectClarificationDocument(documents, selected.choice)
		if !valid {
			return r.terminalRouting(app.RouteClarify, "clarification_binding_changed"), nil
		}
	}
	grounding, err := r.projectIntentGrounding(ctx, sessionID, runID, businessContent, documents, history.ToolCandidates)
	if err != nil {
		return IntentRoutingOutput{}, err
	}
	grounding.HasUnsupportedMedia = len(resources) > 0 || len(locators) > 0
	treePromptContext := newTreeRoutingPromptContext(resources, history.Selected, documents)
	treePromptContext.Provided = provided
	treePromptContext.SplitSkipped = errors.Is(splitErr, errRequestSplitSkipped)
	if provided {
		treePromptContext.TaskContext = strings.TrimSpace(run.MessageContext.AuthorizedContextData)
	}
	if splitErr == nil {
		treePromptContext.DeliveryMode = split.DeliveryMode
		treePromptContext.DeliveryObjectKind = split.DeliveryObjectKind
		treePromptContext.Deferred = split.Deferred
	}
	eligible := r.semanticRouter.graph.EligibleCandidates(sourceKind)
	if grounding.ExternalMCP || !workflowprofile.ContainsEnglishSemanticTerm(content, "localmind") {
		eligible = withoutLocalMindCandidates(eligible)
	}
	eligible, ungranted := r.withoutUngrantedCandidates(run, eligible)
	if len(eligible) == 0 {
		return IntentRoutingOutput{}, errors.New("semantic routing graph has no source-eligible candidates")
	}
	routingCtx, cancel := context.WithTimeout(ctx, time.Duration(r.semanticRouter.calibration.RoutingTimeoutMS)*time.Millisecond)
	defer cancel()
	decided := r.decideIntent(routingCtx, sessionID, runID, strings.TrimSpace(businessContent), treePromptContext, sourceKind, eligible, len(ungranted) > 0)
	decision := decided.decision
	persisted := persistedIntentDecision(r.semanticRouter, decided)
	if selected != nil && selected.choice.Kind == "route" {
		var valid bool
		if decision, valid = r.applySelectedRoute(selected, decision, grounding, sourceKind); !valid {
			return r.terminalRouting(app.RouteClarify, "clarification_binding_changed"), nil
		}
	}
	if len(decision.Candidates) > 0 && isScheduleCreateCandidate(decision.Candidates[0]) {
		for _, d := range documents.References {
			if strings.HasPrefix(d.Ref, "conversation-files/") {
				return r.terminalRouting(app.RouteClarify, "deferred_file_unavailable"), nil
			}
		}
	}
	confirms := provided && len(decision.Candidates) == 1 && isConversationAnswerCandidate(decision.Candidates[0])
	if provided && split.Deferred && !confirms && decision.Verdict != semanticrouting.VerdictBlocked && !slices.ContainsFunc(eligible, isScheduleCreateCandidate) {
		// Nothing can run later in this task; doing it now would be wrong.
		decision, decided.need = semanticrouting.Decision{Verdict: semanticrouting.VerdictLow, ReasonCode: semanticrouting.ReasonModelNoRoute}, needSchedule
	}
	unserved := provided && decision.Verdict == semanticrouting.VerdictLow
	if split.Deferred && !unserved && !confirms && (len(decision.Candidates) == 0 || !isScheduleCreateCandidate(decision.Candidates[0])) {
		return r.terminalRouting(app.RouteClarify, "deferred_request_requires_schedule"), nil
	}
	route, err := r.routeFromIntentDecision(ctx, businessContent, grounding, decision, clientTimezone)
	if err != nil {
		return IntentRoutingOutput{}, err
	}
	if provided && route.Status == app.RouteUnmatched {
		if route, err = r.unservedRoute(businessContent, decided.need); err != nil {
			return IntentRoutingOutput{}, err
		}
	}
	r.fitRouteToGrant(run, &route)
	if err := r.capabilities.ValidateDecision(route); err != nil {
		return IntentRoutingOutput{}, err
	}
	routed := map[string]any{
		"graph_revision": persisted.GraphRevision, "calibration_revision": persisted.CalibrationRevision,
		"verdict": persisted.Verdict, "failure_code": persisted.FailureCode, "candidate_count": len(persisted.Candidates), "route_status": route.Status,
		"capability_path": route.CapabilityPath, "explicit_external": delivery.ExplicitExternal,
	}
	if len(ungranted) > 0 {
		routed["ungranted_candidates"] = ungranted
	}
	if unserved {
		routed["unserved_need"], routed["route_reason"] = decided.need, route.Reason
	}
	r.addAudit(ctx, app.AuditEvent{
		SessionID: sessionID, RunID: runID, Actor: "semantic-router", Type: "capability.routed",
		Summary: decision.ReasonCode, Fields: routed,
	})

	output := IntentRoutingOutput{Route: route, Delivery: delivery, Decision: &persisted, ExpectedEndpoint: expectedEndpoint}
	if route.Status != app.RouteMatched {
		output.Delivery = DeliveryDirective{}
		if selected == nil {
			output.Proposal = r.routingClarification(ownerText, sourceKind, decision, grounding, documents, route)
		}
	}
	return output, nil
}

func withoutLocalMindCandidates(candidates []semanticrouting.Candidate) []semanticrouting.Candidate {
	filtered := make([]semanticrouting.Candidate, 0, len(candidates))
	for _, candidate := range candidates {
		if !isLocalMindCapability(candidate.Capability) {
			filtered = append(filtered, candidate)
		}
	}
	return filtered
}

func isLocalMindCapability(capability app.CapabilityID) bool {
	switch capability {
	case app.CapabilityLocalMindRead, app.CapabilityLocalMindWrite, app.CapabilityLocalMindQuery, app.CapabilityLocalMindCancel:
		return true
	default:
		return false
	}
}

func (r Runtime) routeMediaOnlyMessage(ctx context.Context, sessionID, runID, ownerText string, resources []app.MessagePart, locators []app.MessageMediaLocator, sourceKind app.MessageSourceKind) (IntentRoutingOutput, bool, error) {
	if strings.TrimSpace(ownerText) != "" || (len(resources) == 0 && len(locators) == 0) {
		return IntentRoutingOutput{}, false, nil
	}
	for _, resource := range resources {
		if !isMediaMessagePart(resource.Kind) {
			return IntentRoutingOutput{}, false, nil
		}
	}
	route, err := r.publicationRoute(sourceKind, "media_only_message")
	if err != nil {
		return IntentRoutingOutput{}, true, err
	}
	if err := r.capabilities.ValidateDecision(route); err != nil {
		return IntentRoutingOutput{}, true, err
	}
	r.addAudit(ctx, app.AuditEvent{
		SessionID: sessionID, RunID: runID, Actor: "message-router", Type: "capability.routed",
		Summary: "media_only_message",
		Fields: map[string]any{
			"catalog_revision": route.CatalogRevision, "candidate_id": conversationPublishCandidateID,
			"route_status": route.Status, "capability_path": route.CapabilityPath, "route_source": "message_content",
		},
	})

	content := app.MessageContent{Parts: publicationInputParts(resources)}
	return IntentRoutingOutput{Route: route, Publication: &content, PublicationLocators: append([]app.MessageMediaLocator(nil), locators...)}, true, nil
}

// treeBoundaryProjection is one request class a candidate must not take and
// the neighbouring candidate that owns it.
type treeBoundaryProjection struct {
	Requests   string `json:"requests"`
	UseInstead string `json:"use_instead"`
}

func treeGraphProjection(candidates []semanticrouting.Candidate) []map[string]any {
	out := make([]map[string]any, 0, len(candidates))
	present := make(map[string]bool, len(candidates))
	for _, candidate := range candidates {
		present[candidate.ID] = true
	}
	for _, candidate := range candidates {
		projected := map[string]any{
			"candidate_id": candidate.ID, "capability_path": candidate.CapabilityPath,
			"operation": candidate.Route.Operation, "fact_scope": candidate.Route.FactScope,
			"leaf_description": candidate.LeafDescription, "semantic_boundary": candidate.TreeDescription,
			"positive_semantics": candidate.EmbedTexts, "hard_negatives": candidate.HardNegatives,
		}
		// Boundaries are projected as explicit exclusions. A real-model run
		// with neutral {to, rule} fields read each rule as the holder's own
		// scope, so the projection names the direction in every entry. Only
		// boundaries toward candidates in this projection are shown: a rule
		// pointing at a source-ineligible neighbour cannot be scored.
		notFor := make([]treeBoundaryProjection, 0, len(candidate.Boundaries))
		for _, boundary := range candidate.Boundaries {
			if present[boundary.To] {
				notFor = append(notFor, treeBoundaryProjection{Requests: boundary.Rule, UseInstead: boundary.To})
			}
		}
		if len(notFor) > 0 {
			projected["not_for"] = notFor
		}
		out = append(out, projected)
	}
	return out
}

func withoutCurrentOwnerMessage(messages []app.Message, currentOwnerText string) []app.Message {
	currentOwnerText = strings.TrimSpace(currentOwnerText)
	if currentOwnerText == "" || len(messages) == 0 {
		return append([]app.Message(nil), messages...)
	}
	out := append([]app.Message(nil), messages...)
	for index := len(out) - 1; index >= 0; index-- {
		if out[index].Role == "user" && strings.TrimSpace(out[index].Content) == currentOwnerText {
			return append(out[:index:index], out[index+1:]...)
		}
	}
	return out
}

func (r Runtime) routeCapability(ctx context.Context, sessionID, runID, content string) (app.RouteDecision, error) {
	decision, err := r.routeIntent(ctx, sessionID, runID, content)
	return decision.Route, err
}

func routeLeaf(decision app.RouteDecision) (app.CapabilityID, error) {
	if decision.Status != app.RouteMatched || len(decision.CapabilityPath) == 0 {
		return "", fmt.Errorf("route status %q does not select a capability leaf", decision.Status)
	}
	return decision.CapabilityPath[len(decision.CapabilityPath)-1], nil
}
