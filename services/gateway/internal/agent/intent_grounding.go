package agent

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	browserworkflow "github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/browser"
	documentworkflow "github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/documents"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/document"

	weatherworkflow "github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/weather"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/jingsiscope"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/semanticrouting"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub"
)

type groundedTarget struct {
	Kind     string
	Ref      string
	Facts    map[string]string
	Document documentworkflow.DocumentContextReference
}

type intentGroundingProjection struct {
	Targets                 []groundedTarget
	WorkspaceRoot           string
	SessionID               string
	RunID                   string
	Run                     app.AgentRun
	ExternalMCP             bool
	HasUnsupportedMedia     bool
	HasUnavailableDocuments bool
}

func (r Runtime) projectIntentGrounding(ctx context.Context, sessionID, runID, content string, documents documentworkflow.DocumentContextResolution, recentToolCalls []app.ToolCall) (intentGroundingProjection, error) {
	projection := intentGroundingProjection{SessionID: sessionID, RunID: runID, HasUnavailableDocuments: documents.Unavailable}
	if r.store != nil {
		session, ok, err := r.store.GetSession(ctx, sessionID)
		if err != nil {
			return intentGroundingProjection{}, fmt.Errorf("resolve intent session: %w", err)
		}
		if ok {
			projection.WorkspaceRoot = session.WorkspaceRoot
		}
		if run, ok, err := r.store.GetRun(ctx, runID); err != nil {
			return intentGroundingProjection{}, fmt.Errorf("resolve intent run: %w", err)
		} else if ok {
			projection.Run = run
			if run.MessageContext != nil {
				projection.ExternalMCP = isExternalMCPInvocation(run.MessageContext.MCP)
			}
		}
	}
	if strings.TrimSpace(projection.WorkspaceRoot) == "" && r.tools != nil {
		projection.WorkspaceRoot = r.tools.Config().Workspaces.DefaultRoot
	}
	urls := extractURLs(content)
	if len(urls) == 0 {
		urls = extractBrowserBareURLs(content)
	}
	for _, rawURL := range urls {
		url := browserworkflow.NormalizeBrowserURL(rawURL)
		projection.Targets = append(projection.Targets, groundedTarget{Kind: "url", Ref: url, Facts: map[string]string{"url": url}})
	}
	if destination, ok := browserworkflow.MatchRegisteredBrowserDestination(content); ok {
		url := browserworkflow.NormalizeBrowserURL(destination.Destination.URL)
		projection.Targets = append(projection.Targets, groundedTarget{Kind: "url", Ref: url, Facts: map[string]string{
			"url": url, "browser_destination": destination.Destination.ID,
		}})
	}
	if browserworkflow.ExplicitCurrentBrowserTab(strings.ToLower(content)) {
		projection.Targets = append(projection.Targets, groundedTarget{Kind: string(app.TargetKindBrowserCurrentTab), Ref: "selected"})
	}
	if location := weatherworkflow.LocationFromRequest(content); location != "" {
		projection.Targets = append(projection.Targets, groundedTarget{Kind: string(app.TargetKindLocation), Ref: location, Facts: map[string]string{"location_source": weatherworkflow.LocationSourceRule}})
	}
	for _, document := range documents.References {
		facts := map[string]string{
			"target_provenance":  document.Provenance,
			"document_id":        document.DocumentID,
			"document_parent_id": document.ParentDocumentID,
			"document_format":    document.Format,
			"document_source":    document.Source,
			"document_source_id": document.SourceID,
			"document_activity":  document.Activity,
		}
		projection.Targets = append(projection.Targets, groundedTarget{
			Kind: "workspace_path", Ref: document.Ref, Facts: facts, Document: document,
		})
	}
	localMindTargets, err := r.resolveLocalMindTaskTargets(ctx, sessionID, content, recentToolCalls)
	if err != nil {
		return intentGroundingProjection{}, err
	}
	projection.Targets = append(projection.Targets, localMindTargets...)
	projection.Targets = dedupeGroundedTargets(projection.Targets)
	return projection, nil
}

func dedupeGroundedTargets(targets []groundedTarget) []groundedTarget {
	seen := make(map[string]bool, len(targets))
	out := make([]groundedTarget, 0, len(targets))
	for _, target := range targets {
		key := target.Kind + "\x00" + target.Ref
		if strings.TrimSpace(target.Ref) == "" || seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, target)
	}
	return out
}

func (r Runtime) routeFromIntentDecision(ctx context.Context, content string, grounding intentGroundingProjection, decision semanticrouting.Decision, clientTimezone string) (app.RouteDecision, error) {
	base := app.RouteDecision{
		SchemaVersion: app.RouteDecisionSchemaVersion, CatalogRevision: r.capabilities.Revision(),
		Reason: decision.ReasonCode,
	}
	switch decision.Verdict {
	case semanticrouting.VerdictBlocked:
		base.Status = app.RouteBlocked
		return base, nil
	case semanticrouting.VerdictLow:
		base.Status = app.RouteUnmatched
		return base, nil
	case semanticrouting.VerdictAmbiguous:
		base.Status = app.RouteClarify
		return base, nil
	case semanticrouting.VerdictClear:
		if len(decision.Candidates) == 0 {
			return app.RouteDecision{}, errors.New("clear semantic decision has no candidate")
		}
	default:
		return app.RouteDecision{}, fmt.Errorf("unsupported semantic routing verdict %q", decision.Verdict)
	}
	candidate := decision.Candidates[0]
	node, ok := r.capabilities.Node(candidate.Capability)
	if !ok || node.Route == nil {
		return app.RouteDecision{}, errors.New("semantic candidate no longer resolves to a Catalog route")
	}
	if isLocalMindCapability(candidate.Capability) {
		if !containsEnglishSemanticTerm(content, "localmind") {
			base.Status = app.RouteUnmatched
			base.Reason = "explicit_localmind_assignment_required"
			return base, nil
		}
		base.CapabilityPath = append([]app.CapabilityID(nil), candidate.CapabilityPath...)
		if grounding.HasUnsupportedMedia {
			base.Status = app.RouteBlocked
			base.Reason = "localmind_text_only_input_required"
			return base, nil
		}
	}
	base.CapabilityPath = append([]app.CapabilityID(nil), candidate.CapabilityPath...)
	base.Status = app.RouteMatched
	base.Slots.Operation = candidate.Route.Operation
	base.Slots.FactScope = candidate.Route.FactScope
	if node.Route.RequireQuery {
		base.Slots.Query = materializeRoutedQuery(candidate.Capability, content, currentSearchDateForTimezone(time.Now(), clientTimezone))
	}
	if node.Route.RequireTarget {
		if grounding.HasUnavailableDocuments && slices.Contains(node.Route.TargetKinds, "workspace_path") {
			base.Status, base.Slots, base.Facts = app.RouteClarify, app.RouteSlots{}, nil
			base.Reason = "conversation_file_unavailable"
			return base, nil
		}
		compatible := make([]groundedTarget, 0, 1)
		for _, target := range grounding.Targets {
			if slices.Contains(node.Route.TargetKinds, target.Kind) {
				compatible = append(compatible, target)
			}
		}
		if len(compatible) == 0 && slices.Contains(node.Route.TargetKinds, string(app.TargetKindLocation)) {
			// The rules found no single place: read the sentence once with the
			// model. No place asks the owner; several places ask which one.
			targets, terminal, err := r.groundWeatherLocationTargets(ctx, grounding, content, base)
			if err != nil {
				return app.RouteDecision{}, err
			}
			if terminal != nil {
				return *terminal, nil
			}
			compatible = append(compatible, targets...)
		}
		if len(compatible) == 0 && node.Route.AllowsWorkflowTargetResolution() {
			compatible = append(compatible, groundedTarget{
				Kind: string(app.TargetKindPublicNamedTarget), Ref: strings.TrimSpace(content),
				Facts: map[string]string{"browser_target_source": "owner_named_public_target"},
			})
		}
		if multi, ok := groundedMultiTargets(node.Route.MaxTargets, candidate.Route.Operation, compatible); ok {
			// Several grounded targets of one kind: the workflow iterates them
			// in the owner's order. Every target was grounded verbatim, and
			// each document passes the same preflight as a single one.
			for index := range multi {
				if multi[index].Kind != "workspace_path" {
					continue
				}
				checked, failure, err := r.preflightGroundedDocumentTarget(ctx, grounding, candidate.Route.Operation, content, multi[index])
				if err != nil {
					return app.RouteDecision{}, err
				}
				if failure.Status != "" {
					base.Status, base.Slots, base.Facts = failure.Status, app.RouteSlots{}, nil
					base.Reason = failure.Reason
					return base, nil
				}
				delete(checked.Facts, documentPreflightOutputRefFact)
				multi[index] = checked
			}
			if !uniqueGroundedTargetRefs(multi) {
				base.Status, base.Slots, base.Facts = app.RouteClarify, app.RouteSlots{}, nil
				base.Reason = "required_grounded_target_ambiguous: " + strings.Join(node.Route.TargetKinds, ",")
				return base, nil
			}
			base.Slots.TargetKind, base.Slots.TargetRef, base.Slots.TargetRefs = multi[0].Kind, multi[0].Ref, groundedTargetRefs(multi)
			base.Facts = cloneFacts(multi[0].Facts)
			for index, target := range multi {
				for key, value := range target.Facts {
					base.Facts[groundedTargetFactKey(index, key)] = value
				}
			}
			if multi[0].Kind == "workspace_path" {
				base.Slots.Format = multi[0].Facts["document_format"]
			}
			if multi[0].Kind == string(app.TargetKindLocation) {
				base.Slots.Location, base.Slots.Format = multi[0].Ref, "image"
			}
			if err := r.capabilities.ValidateDecision(base); err != nil {
				return app.RouteDecision{}, err
			}
			return base, nil
		}
		if len(compatible) != 1 {
			base.Status = app.RouteClarify
			base.Slots = app.RouteSlots{}
			base.Facts = nil
			// The accepted target kinds follow the code so the owner is asked
			// for a place, a file or a page, whichever this capability needs.
			if len(compatible) == 0 {
				base.Reason = "required_grounded_target_missing: " + strings.Join(node.Route.TargetKinds, ",")
			} else {
				base.Reason = "required_grounded_target_ambiguous: " + strings.Join(node.Route.TargetKinds, ",")
			}
			return base, nil
		}
		target := compatible[0]
		if target.Kind == "workspace_path" {
			var failure groundedDocumentFailure
			var err error
			target, failure, err = r.preflightGroundedDocumentTarget(ctx, grounding, candidate.Route.Operation, content, target)
			if err != nil {
				return app.RouteDecision{}, err
			}
			if failure.Status != "" {
				base.Status, base.Slots, base.Facts = failure.Status, app.RouteSlots{}, nil
				base.Reason = failure.Reason
				return base, nil
			}
			base.Slots.OutputRef, base.Slots.Format = target.Facts[documentPreflightOutputRefFact], target.Facts["document_format"]
			delete(target.Facts, documentPreflightOutputRefFact)
		}
		base.Slots.TargetKind, base.Slots.TargetRef = target.Kind, target.Ref
		base.Facts = cloneFacts(target.Facts)
		if target.Kind == string(app.TargetKindLocation) {
			base.Slots.Location, base.Slots.Format = target.Ref, "image"
		}
	}
	if browserworkflow.IsManagedBrowserWorkflow(candidate.Workflow.ID) && asksForBrowserScreenshot(content) {
		if base.Facts == nil {
			base.Facts = map[string]string{}
		}
		base.Facts["browser_visual_reason"] = "owner_requested"
	}
	if isLocalMindCapability(candidate.Capability) {
		r.groundLocalMindRouteIdentity(candidate.Capability, &base)
	}
	if err := r.capabilities.ValidateDecision(base); err != nil {
		return app.RouteDecision{}, err
	}
	return base, nil
}

func (r Runtime) jingSiDocumentPreflightAuthorized(run app.AgentRun, ref string) bool {
	grant, scoped := jingsiscope.ForRun(run)
	if !scoped {
		return true
	}
	if r.tools == nil {
		return false
	}
	format := document.InferFormatFromMetadata(ref, "")
	if format == "" {
		return false
	}
	requirements := []app.CapabilityRequirement{{
		Name:       app.ToolCapabilityDocumentRead,
		Qualifiers: map[string]string{app.CapabilityQualifierFormat: format},
	}}
	for _, definition := range r.tools.Definitions() {
		if definition.RequiresApproval || !grant.AllowsTool(definition) || !r.policy.MayExpose(definition).Allowed {
			continue
		}
		for _, capability := range definition.Capabilities {
			if matchesAnyRequirement(capability, requirements) {
				return true
			}
		}
	}
	return false
}

// groundedMultiTargets accepts two or more grounded targets of one kind when
// the capability declares a target limit that covers them. Document paths
// keep their single-target preflight, so only kinds without per-target
// preflight are accepted here.
func groundedMultiTargets(maxTargets int, operation app.RouteOperation, targets []groundedTarget) ([]groundedTarget, bool) {
	if maxTargets < 2 || len(targets) < 2 || len(targets) > maxTargets {
		return nil, false
	}
	seen := map[string]bool{}
	for _, target := range targets {
		if target.Kind != targets[0].Kind || strings.TrimSpace(target.Ref) == "" || seen[target.Ref] {
			return nil, false
		}
		// Several documents are read only; edits keep one exact target.
		if target.Kind == "workspace_path" && operation != app.RouteOperationRead {
			return nil, false
		}
		seen[target.Ref] = true
	}
	return append([]groundedTarget(nil), targets...), true
}

func uniqueGroundedTargetRefs(targets []groundedTarget) bool {
	seen := map[string]bool{}
	for _, target := range targets {
		if seen[target.Ref] {
			return false
		}
		seen[target.Ref] = true
	}
	return true
}

var groundedTargetFactKey = workflowprofile.GroundedTargetFactKey

func groundedTargetRefs(targets []groundedTarget) []string {
	refs := make([]string, 0, len(targets))
	for _, target := range targets {
		refs = append(refs, target.Ref)
	}
	return refs
}

const documentPreflightOutputRefFact = "_preflight_output_ref"

type groundedDocumentFailure struct {
	Status app.RouteStatus
	Reason string
}

// preflightGroundedDocumentTarget authorizes, sniffs and registers one
// grounded workspace document before routing binds it.
func (r Runtime) preflightGroundedDocumentTarget(ctx context.Context, grounding intentGroundingProjection, operation app.RouteOperation, content string, target groundedTarget) (groundedTarget, groundedDocumentFailure, error) {
	// Format sniffing and document registration read file bytes too. Apply
	// the same grant as tool exposure before either preflight side effect.
	if !r.jingSiDocumentPreflightAuthorized(grounding.Run, target.Ref) {
		return target, groundedDocumentFailure{Status: app.RouteBlocked, Reason: "document_preflight_not_authorized"}, nil
	}
	edit := operation == app.RouteOperationEdit || operation == app.RouteOperationTransform
	var preflight documentPreflight
	var err error
	if grounding.ExternalMCP {
		preflight, err = preflightExternalMCPDocumentPath(target.Ref, edit)
	} else {
		if r.tools != nil {
			err = r.tools.MaterializeRead(ctx, target.Ref)
		}
		if err == nil {
			preflight, err = preflightDocumentPath(grounding.WorkspaceRoot, target.Ref, edit)
		}
	}
	if err != nil {
		failure := groundedDocumentFailure{Status: app.RouteBlocked, Reason: documentPreflightReason(err)}
		if errors.Is(err, toolhub.ErrConversationFileUnavailable) {
			failure.Reason = "conversation_file_unavailable"
		}
		return target, failure, nil
	}
	if (operation == app.RouteOperationTransform || operation == app.RouteOperationEdit) &&
		!registeredAgentDocumentFormatPolicies().allowsRouteOperation(preflight.Format, operation) {
		return target, groundedDocumentFailure{Status: app.RouteClarify, Reason: "document_operation_variant_conflicts_with_format"}, nil
	}
	target.Ref = preflight.InputRef
	target.Facts = cloneFacts(target.Facts)
	if target.Facts == nil {
		target.Facts = map[string]string{}
	}
	target.Facts["path"] = preflight.InputRef
	target.Facts["document_format"] = preflight.Format
	if r.store != nil && !grounding.ExternalMCP {
		record, err := r.confirmDocumentRecord(ctx, grounding.SessionID, grounding.RunID, target.Document, preflight)
		if err != nil {
			return target, groundedDocumentFailure{}, err
		}
		target.Facts["document_id"] = record.ID
		target.Facts["document_source"] = record.Source
		target.Facts["document_source_id"] = firstNonEmptyString(
			record.SourceToolCallID,
			record.SourceMessageID,
			record.SourceRunID,
			record.ID,
		)
		target.Facts["document_activity"] = record.LastActivity
	}
	target.Facts[documentPreflightOutputRefFact] = preflight.OutputRef
	if edit {
		target.Facts["output_path"] = preflight.OutputRef
	}
	if policy, ok := registeredAgentDocumentFormatPolicies().format(preflight.Format); ok && policy.GroundRoute != nil {
		grounding := policy.GroundRoute(content, operation, target.Facts)
		if grounding.Status != "" {
			return target, groundedDocumentFailure{Status: grounding.Status, Reason: grounding.Reason}, nil
		}
	}
	return target, groundedDocumentFailure{}, nil
}
