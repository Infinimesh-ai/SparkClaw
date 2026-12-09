package agent

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"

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
	groundingContent := strings.TrimSpace(semanticRoutingContent(ownerText))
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
	var documents documentContextResolution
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
		documents = documentContextResolution{Unavailable: true}
	}
	promptContext := newTreeRoutingPromptContext(resources, history.Selected, documents)
	externalMCP := hasRun && run.MessageContext != nil && isExternalMCPInvocation(run.MessageContext.MCP)
	split, splitErr := r.splitIntentRequest(ctx, sessionID, runID, content, sourceKind, promptContext, externalMCP, time.Duration(r.semanticRouter.calibration.SplitTimeoutMS)*time.Millisecond)
	selected, _ := ctx.Value(clarificationSelectionKey{}).(*clarificationSelection)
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
	if selected != nil && selected.endpoint != "" && selected.endpoint != expectedEndpoint {
		return r.terminalRouting(app.RouteClarify, "clarification_binding_changed"), nil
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
		// Delivery choices are no longer offered; an outstanding one is stale.
		if selected != nil && selected.option.Kind == "delivery" {
			return r.terminalRouting(app.RouteClarify, "clarification_binding_changed"), nil
		}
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
		documents = documentContextResolution{Unavailable: true}
	}
	if selected == nil && !split.Deferred && len(resources) == 0 && len(locators) == 0 && !missingCurrent {
		if !delivery.ExplicitExternal {
			if followup, ok, err := r.websiteURLFollowup(ctx, run, businessContent, history); ok || err != nil {
				return followup, err
			}
		}
		if isWebsiteURLQuestion(businessContent) {
			route := r.websiteURLAnswerRoute(businessContent)
			return IntentRoutingOutput{Route: route, Delivery: delivery, ExpectedEndpoint: expectedEndpoint}, nil
		}
	}
	if selected != nil && selected.option.Kind == "file" {
		var valid bool
		documents, valid = selectClarificationDocument(documents, selected.option)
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
	if splitErr == nil {
		treePromptContext.DeliveryMode = split.DeliveryMode
		treePromptContext.DeliveryObjectKind = split.DeliveryObjectKind
		treePromptContext.Deferred = split.Deferred
	}
	eligible := r.semanticRouter.graph.EligibleCandidates(sourceKind)
	if grounding.ExternalMCP || !containsEnglishSemanticTerm(content, "localmind") {
		eligible = withoutLocalMindCandidates(eligible)
	}
	if len(eligible) == 0 {
		return IntentRoutingOutput{}, errors.New("semantic routing graph has no source-eligible candidates")
	}
	routingCtx, cancel := context.WithTimeout(ctx, time.Duration(r.semanticRouter.calibration.RoutingTimeoutMS)*time.Millisecond)
	defer cancel()
	decided := r.decideIntent(routingCtx, sessionID, runID, strings.TrimSpace(businessContent), treePromptContext, sourceKind, eligible)
	decision := decided.decision
	persisted := persistedIntentDecision(r.semanticRouter, decided)
	if selected != nil && selected.option.Kind == "route" {
		decision, err = r.applySelectedRoute(ctx, selected, decision, grounding, sourceKind, delivery)
		if err != nil {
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
	if split.Deferred && (len(decision.Candidates) == 0 || !isScheduleCreateCandidate(decision.Candidates[0])) {
		return r.terminalRouting(app.RouteClarify, "deferred_request_requires_schedule"), nil
	}
	if selected != nil && selected.option.Kind == "file" && decision.Verdict == semanticrouting.VerdictClear {
		if err := r.claimClarification(selected); err != nil {
			return r.terminalRouting(app.RouteBlocked, "clarification_already_used"), nil
		}
	}
	route, err := r.routeFromIntentDecision(ctx, businessContent, grounding, decision, clientTimezone)
	if err != nil {
		return IntentRoutingOutput{}, err
	}
	if err := r.capabilities.ValidateDecision(route); err != nil {
		return IntentRoutingOutput{}, err
	}
	r.addAudit(ctx, app.AuditEvent{
		SessionID: sessionID, RunID: runID, Actor: "semantic-router", Type: "capability.routed",
		Summary: decision.ReasonCode,
		Fields: map[string]any{
			"graph_revision": persisted.GraphRevision, "calibration_revision": persisted.CalibrationRevision,
			"verdict": persisted.Verdict, "failure_code": persisted.FailureCode, "candidate_count": len(persisted.Candidates), "route_status": route.Status,
			"capability_path": route.CapabilityPath, "explicit_external": delivery.ExplicitExternal,
		},
	})

	if selected != nil && selected.endpoint != "" {
		expectedEndpoint = selected.endpoint
	}
	output := IntentRoutingOutput{Route: route, Delivery: delivery, Decision: &persisted, ExpectedEndpoint: expectedEndpoint}
	if route.Status != app.RouteMatched {
		output.Delivery = DeliveryDirective{}
		output.Proposal = r.routingClarification(ctx, ownerText, sourceKind, decision, grounding, documents, route, delivery)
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

func normalizedGroundingText(value string) string {
	var normalized strings.Builder
	space := true
	for _, char := range strings.ToLower(strings.TrimSpace(value)) {
		if unicode.IsLetter(char) || unicode.IsDigit(char) {
			normalized.WriteRune(char)
			space = false
			continue
		}
		if !space {
			normalized.WriteByte(' ')
			space = true
		}
	}
	return strings.TrimSpace(normalized.String())
}

// mockControlLine reports a mock-model control line of a test goal, which
// is never part of the request itself.
func mockControlLine(trimmed string) bool {
	return strings.HasPrefix(trimmed, "MOCK_") && (strings.Contains(trimmed, "_RESPONSE:") || strings.HasPrefix(trimmed, "MOCK_GATHER_SCRIPT:"))
}

func semanticRoutingContent(content string) string {
	lines := strings.Split(content, "\n")
	out := lines[:0]
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if mockControlLine(trimmed) {
			continue
		}
		out = append(out, line)
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}

func cloneFacts(value map[string]string) map[string]string {
	if len(value) == 0 {
		return nil
	}
	out := make(map[string]string, len(value))
	for key, item := range value {
		out[key] = item
	}
	return out
}

func routeLeaf(decision app.RouteDecision) (app.CapabilityID, error) {
	if decision.Status != app.RouteMatched || len(decision.CapabilityPath) == 0 {
		return "", fmt.Errorf("route status %q does not select a capability leaf", decision.Status)
	}
	return decision.CapabilityPath[len(decision.CapabilityPath)-1], nil
}

func containsEnglishSemanticTerm(content string, terms ...string) bool {
	lower := strings.ToLower(content)
	for _, term := range terms {
		term = strings.ToLower(strings.TrimSpace(term))
		for start := 0; term != "" && start < len(lower); {
			index := strings.Index(lower[start:], term)
			if index < 0 {
				break
			}
			index += start
			end := index + len(term)
			if (index == 0 || !isSemanticWordByte(lower[index-1])) && (end == len(lower) || !isSemanticWordByte(lower[end])) {
				return true
			}
			start = index + 1
		}
	}
	return false
}

func isSemanticWordByte(value byte) bool {
	return value >= 'a' && value <= 'z' || value >= '0' && value <= '9' || value == '_'
}

func modelCallStatus(err error) string {
	if err != nil {
		return app.ModelCallStatusFailed
	}
	return app.ModelCallStatusCompleted
}

func modelCallError(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
