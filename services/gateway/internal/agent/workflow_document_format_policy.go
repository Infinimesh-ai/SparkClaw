package agent

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"

	documentworkflow "github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/documents"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolspec"
)

type agentDocumentOperationPolicy struct {
	RuntimeBoundArguments  []string
	ModelRequiredArguments []string
	BindArguments          func(context.Context, Runtime, app.AgentRun, map[string]any) (map[string]any, error)
	ValidateEvidence       func(context.Context, Runtime, app.AgentRun, string, map[string]any) error
	RevalidateApproved     func(context.Context, Runtime, app.ToolCall) error
}

type agentDocumentFormatPolicy struct {
	Format                  string
	RouteOperations         []app.RouteOperation
	GroundRoute             func(string, app.RouteOperation, map[string]string) documentworkflow.AgentDocumentRouteGrounding
	ScopeDirectory          func(app.RouteDecision, []app.ToolDirectoryEntry) []app.ToolDirectoryEntry
	DecisionEvidence        func(Runtime, context.Context, app.AgentRun, app.WorkflowNode, []app.ToolDirectoryEntry, int) (string, error)
	SliceWorkflowEvidence   func(app.AgentRun, string, any, workflowEvidenceSliceMode, int, string) (string, error)
	ValidateEvidenceSlice   func(string) error
	ProjectEvidenceAudit    func(string) map[string]any
	MaterializeSchemas      func([]app.ToolDefinition, app.DirectoryView, []app.ToolDirectoryEntryID) []app.ToolDefinition
	ProjectReadCoverage     func(app.ToolCall, map[string]any) documentworkflow.DocumentReadCoverage
	SliceStructuredEvidence func(map[string]any, int, string) string
	BuildReadEvidence       func(map[string]any, string, int) []toolEvidence
	DecisionRules           []documentworkflow.OrderedDocumentDecisionRule
	Operations              map[string]agentDocumentOperationPolicy
}

type agentDocumentFormatPolicyRegistry struct {
	formats map[string]agentDocumentFormatPolicy
	order   []string
}

func newAgentDocumentFormatPolicyRegistry(policies ...agentDocumentFormatPolicy) agentDocumentFormatPolicyRegistry {
	registry := agentDocumentFormatPolicyRegistry{formats: make(map[string]agentDocumentFormatPolicy, len(policies))}
	for _, policy := range policies {
		format := documentworkflow.CanonicalAgentDocumentKey(policy.Format)
		if format == "" {
			panic("agent: document format policy has an empty format")
		}
		if _, exists := registry.formats[format]; exists {
			panic(fmt.Sprintf("agent: duplicate document format policy %q", format))
		}
		policy.Format = format
		operations := make(map[string]agentDocumentOperationPolicy, len(policy.Operations))
		for operation, operationPolicy := range policy.Operations {
			operation = documentworkflow.CanonicalAgentDocumentKey(operation)
			if operation == "" {
				panic(fmt.Sprintf("agent: %s document policy has an empty operation", format))
			}
			if _, exists := operations[operation]; exists {
				panic(fmt.Sprintf("agent: duplicate document operation policy %s:%s", format, operation))
			}
			operations[operation] = operationPolicy
		}
		policy.Operations = operations
		registry.formats[format] = policy
		registry.order = append(registry.order, format)
	}
	return registry
}

func newRegisteredAgentDocumentFormatPolicyRegistry(policies ...agentDocumentFormatPolicy) agentDocumentFormatPolicyRegistry {
	registry := newAgentDocumentFormatPolicyRegistry(policies...)
	specs := app.DocumentFormatOperationSpecs()
	canonicalFormats := make(map[string]bool, len(specs)+1)
	for _, spec := range specs {
		canonicalFormats[spec.Format] = true
		policy, ok := registry.formats[spec.Format]
		if !ok {
			panic(fmt.Sprintf("agent: canonical document policy %q is missing", spec.Format))
		}
		for _, operation := range spec.Operations {
			if _, ok := policy.Operations[operation.Name]; !ok {
				panic(fmt.Sprintf("agent: canonical document operation policy %s:%s is missing", spec.Format, operation.Name))
			}
		}
		for operation := range policy.Operations {
			if _, ok := app.DocumentOperationFor(spec.Format, operation); !ok {
				panic(fmt.Sprintf("agent: document operation policy %s:%s is absent from the canonical catalog", spec.Format, operation))
			}
		}
	}
	image, ok := registry.formats[app.DocumentFormatImage]
	if !ok || len(image.Operations) != 0 {
		panic("agent: image routing policy must exist without executable document operations")
	}
	canonicalFormats[app.DocumentFormatImage] = true
	for format := range registry.formats {
		if !canonicalFormats[format] {
			panic(fmt.Sprintf("agent: document policy %q is absent from the canonical catalog", format))
		}
	}
	return registry
}

func (r agentDocumentFormatPolicyRegistry) format(format string) (agentDocumentFormatPolicy, bool) {
	policy, ok := r.formats[documentworkflow.CanonicalAgentDocumentKey(format)]
	return policy, ok
}

func (r agentDocumentFormatPolicyRegistry) operation(format, operation string) (agentDocumentOperationPolicy, bool) {
	formatPolicy, ok := r.format(format)
	if !ok {
		return agentDocumentOperationPolicy{}, false
	}
	policy, ok := formatPolicy.Operations[documentworkflow.CanonicalAgentDocumentKey(operation)]
	return policy, ok
}

func (r agentDocumentFormatPolicyRegistry) allowsRouteOperation(format string, operation app.RouteOperation) bool {
	policy, ok := r.format(format)
	return ok && slices.Contains(policy.RouteOperations, operation)
}

func (r agentDocumentFormatPolicyRegistry) policyForRoute(route app.RouteDecision) (agentDocumentFormatPolicy, bool) {
	format := firstNonEmptyString(route.Facts["document_format"], route.Slots.Format)
	return r.format(format)
}

func (r agentDocumentFormatPolicyRegistry) policyForResult(call app.ToolCall, output map[string]any) (agentDocumentFormatPolicy, bool) {
	document, _ := anyMap(output["document"])
	format := documentworkflow.CanonicalAgentDocumentKey(firstNonEmptyString(document["format"], output["kind"]))
	if policy, ok := r.format(format); ok {
		return policy, true
	}
	if call.Tool == toolspec.PDFExtractText {
		return r.format(app.DocumentFormatPDF)
	}
	return agentDocumentFormatPolicy{}, false
}

func (r agentDocumentFormatPolicyRegistry) decisionRules() []string {
	rules := documentworkflow.CommonDocumentDecisionRules()
	for _, format := range r.order {
		rules = append(rules, r.formats[format].DecisionRules...)
	}
	sort.SliceStable(rules, func(left, right int) bool { return rules[left].Order < rules[right].Order })
	out := make([]string, 0, len(rules))
	for _, rule := range rules {
		out = append(out, rule.Text)
	}
	return out
}

var (
	agentDocumentPoliciesOnce sync.Once
	agentDocumentPolicies     agentDocumentFormatPolicyRegistry
)

func registeredAgentDocumentFormatPolicies() agentDocumentFormatPolicyRegistry {
	agentDocumentPoliciesOnce.Do(func() {
		agentDocumentPolicies = newRegisteredAgentDocumentFormatPolicyRegistry(agentDocumentFormatPolicies()...)
	})
	return agentDocumentPolicies
}

func agentDocumentFormatPolicies() []agentDocumentFormatPolicy {
	implementations := map[string]agentDocumentFormatPolicy{
		app.DocumentFormatText: textAgentDocumentPolicy(),
		app.DocumentFormatDOCX: docxAgentDocumentPolicy(),
		app.DocumentFormatXLSX: xlsxAgentDocumentPolicy(),
		app.DocumentFormatPPTX: pptxAgentDocumentPolicy(),
		app.DocumentFormatPDF:  pdfAgentDocumentPolicy(),
	}
	policies := make([]agentDocumentFormatPolicy, 0, len(implementations)+1)
	for _, spec := range app.DocumentFormatOperationSpecs() {
		policy, ok := implementations[spec.Format]
		if !ok {
			panic(fmt.Sprintf("agent: document policy implementation %q is missing", spec.Format))
		}
		policies = append(policies, policy)
		delete(implementations, spec.Format)
	}
	if len(implementations) != 0 {
		panic("agent: document policy implementation is absent from the canonical catalog")
	}
	return append(policies, imageAgentDocumentPolicy())
}

func textAgentDocumentPolicy() agentDocumentFormatPolicy {
	return agentDocumentFormatPolicy{
		Format: app.DocumentFormatText, RouteOperations: []app.RouteOperation{app.RouteOperationEdit},
		Operations: map[string]agentDocumentOperationPolicy{app.DocumentOperationReplaceText: {}},
	}
}

func docxAgentDocumentPolicy() agentDocumentFormatPolicy {
	operations := map[string]agentDocumentOperationPolicy{}
	for _, operation := range []string{
		app.DocumentOperationReplaceText,
		app.DocumentOperationReplaceParagraph,
		app.DocumentOperationInsertParagraph,
		app.DocumentOperationDeleteParagraph,
		app.DocumentOperationSetTextStyle,
	} {
		operation := operation
		runtimeBound := []string{app.DocumentSourceSHA256Argument, "source_evidence"}
		switch operation {
		case app.DocumentOperationReplaceText:
			runtimeBound = append(runtimeBound, "evidence_targets")
		case app.DocumentOperationReplaceParagraph, app.DocumentOperationInsertParagraph, app.DocumentOperationDeleteParagraph, app.DocumentOperationSetTextStyle:
			runtimeBound = append(runtimeBound, "location", "source_hash", "old_text")
		}
		if operation == app.DocumentOperationInsertParagraph {
			runtimeBound = append(runtimeBound, "document_boundary")
		}
		if operation == app.DocumentOperationSetTextStyle {
			runtimeBound = append(runtimeBound, "before_format_sha256")
		}
		modelRequired := []string{}
		if operation == app.DocumentOperationReplaceParagraph || operation == app.DocumentOperationDeleteParagraph || operation == app.DocumentOperationSetTextStyle {
			modelRequired = append(modelRequired, "paragraph_index")
		}
		operations[operation] = agentDocumentOperationPolicy{
			RuntimeBoundArguments:  runtimeBound,
			ModelRequiredArguments: modelRequired,
			BindArguments: func(ctx context.Context, runtime Runtime, run app.AgentRun, args map[string]any) (map[string]any, error) {
				return runtime.bindDOCXMutationEvidence(ctx, run, operation, args)
			},
			ValidateEvidence: func(ctx context.Context, runtime Runtime, run app.AgentRun, toolName string, args map[string]any) error {
				return runtime.validateDOCXMutationEvidence(ctx, run, toolName, operation, args)
			},
			RevalidateApproved: func(ctx context.Context, runtime Runtime, call app.ToolCall) error {
				return runtime.revalidateApprovedDOCXMutation(ctx, call, operation)
			},
		}
	}
	return agentDocumentFormatPolicy{
		Format: app.DocumentFormatDOCX, RouteOperations: []app.RouteOperation{app.RouteOperationEdit},
		DecisionEvidence: func(runtime Runtime, ctx context.Context, run app.AgentRun, node app.WorkflowNode, entries []app.ToolDirectoryEntry, evidenceBudget int) (string, error) {
			return runtime.workflowDOCXDecisionEvidence(ctx, run, node, entries, evidenceBudget)
		},
		DecisionRules:      []documentworkflow.OrderedDocumentDecisionRule{{Order: 50, Text: "For DOCX, the listed editors currently mutate body paragraph text or style only. Return a typed no_match for table-cell, header, footer, footnote, endnote, text-box, comment, field, drawing, tracked-change, or other unsupported targets unless one eligible candidate explicitly advertises that target."}},
		MaterializeSchemas: documentworkflow.MaterializeDOCXMutationSchemas,
		Operations:         operations,
	}
}

func xlsxAgentDocumentPolicy() agentDocumentFormatPolicy {
	operations := map[string]agentDocumentOperationPolicy{}
	for _, operation := range []string{
		app.DocumentOperationReplaceText,
		app.DocumentOperationUpdateCell,
		app.DocumentOperationInsertRow,
		app.DocumentOperationDeleteRow,
		app.DocumentOperationUpdateRow,
		app.DocumentOperationAppendRow,
	} {
		operation := operation
		runtimeBound := []string{app.DocumentSourceSHA256Argument, "source_evidence", "evidence_targets"}
		if targetHash := documentworkflow.XLSXTargetHashArgument(operation); targetHash != "" {
			runtimeBound = append(runtimeBound, targetHash)
		}
		operations[operation] = agentDocumentOperationPolicy{
			RuntimeBoundArguments: runtimeBound,
			BindArguments: func(ctx context.Context, runtime Runtime, run app.AgentRun, args map[string]any) (map[string]any, error) {
				return runtime.bindXLSXEditEvidence(ctx, run, operation, args)
			},
			ValidateEvidence: func(ctx context.Context, runtime Runtime, run app.AgentRun, _ string, args map[string]any) error {
				return runtime.validateXLSXEditEvidence(ctx, run, operation, args)
			},
		}
	}
	return agentDocumentFormatPolicy{
		Format: app.DocumentFormatXLSX, RouteOperations: []app.RouteOperation{app.RouteOperationEdit},
		ValidateEvidenceSlice: func(text string) error {
			if complete, handled := documentworkflow.XLSXEvidenceSelectionState(text); handled && !complete {
				return errors.New("required XLSX target evidence exceeds the stage evidence budget")
			}
			return nil
		},
		ProjectEvidenceAudit: documentworkflow.XLSXEvidenceAuditFields,
		SliceStructuredEvidence: func(output map[string]any, maxBytes int, ownerRequest string) string {
			return xlsxSheetEvidenceProjection(output, ownerRequest, maxBytes)
		},
		BuildReadEvidence: xlsxDocumentReadEvidence,
		DecisionRules: []documentworkflow.OrderedDocumentDecisionRule{
			{Order: 60, Text: "Treat the structured observation only as verification for mutation target and content the owner explicitly provided; never invent a missing target or new value from observed data. For a cell update, require the owner to supply the new value and either the exact cell address or a uniquely identifying existing record plus field; otherwise return a typed no_match."},
			{Order: 70, Text: "For structured rows, change one explicit cell with a cell editor; change multiple supplied fields of one existing row with a row update; do not turn either request into a new row."},
			{Order: 80, Text: "Choose positional insertion only for a new row with an explicit before or after anchor, append only for a new row at the final structured boundary, and delete-row only for explicit removal of the complete row."},
			{Order: 90, Text: "Clearing a cell, removing exact matching text, deleting a column, deleting the workbook file, and an ambiguous target are not complete-row deletion requests; return a typed no_match when no listed operation matches exactly."},
		},
		Operations: operations,
	}
}

func pptxAgentDocumentPolicy() agentDocumentFormatPolicy {
	operations := map[string]agentDocumentOperationPolicy{}
	for _, operation := range []string{
		app.DocumentOperationReplaceText,
		app.DocumentOperationAddSlide,
		app.DocumentOperationUpdateSlide,
		app.DocumentOperationUpdateDeck,
		app.DocumentOperationDuplicateSlide,
		app.DocumentOperationDeleteSlide,
	} {
		operation := operation
		operations[operation] = agentDocumentOperationPolicy{
			RuntimeBoundArguments: []string{app.DocumentSourceSHA256Argument},
			BindArguments: func(ctx context.Context, runtime Runtime, run app.AgentRun, args map[string]any) (map[string]any, error) {
				return runtime.bindPPTXEditArguments(ctx, run, operation, args)
			},
			ValidateEvidence: func(ctx context.Context, runtime Runtime, run app.AgentRun, _ string, args map[string]any) error {
				return runtime.validatePPTXEditEvidence(ctx, run, operation, args)
			},
			RevalidateApproved: func(ctx context.Context, runtime Runtime, call app.ToolCall) error {
				return runtime.revalidateApprovedPPTXMutation(ctx, call, operation)
			},
		}
	}
	return agentDocumentFormatPolicy{
		Format: app.DocumentFormatPPTX, RouteOperations: []app.RouteOperation{app.RouteOperationEdit},
		GroundRoute: func(content string, operation app.RouteOperation, facts map[string]string) documentworkflow.AgentDocumentRouteGrounding {
			if operation != app.RouteOperationEdit {
				return documentworkflow.AgentDocumentRouteGrounding{}
			}
			grounded := documentworkflow.GroundPPTXEditScope(content)
			switch grounded.Scope {
			case documentworkflow.PPTXScopeUnsupported:
				return documentworkflow.AgentDocumentRouteGrounding{Status: app.RouteBlocked, Reason: grounded.Reason}
			case documentworkflow.PPTXScopeUnspecified:
				return documentworkflow.AgentDocumentRouteGrounding{Status: app.RouteClarify, Reason: grounded.Reason}
			default:
				facts[documentworkflow.PPTXScopeFact] = grounded.Scope
				if encoded := documentworkflow.EncodePPTXSlideIndexes(grounded.SlideIndexes); encoded != "" {
					facts[documentworkflow.PPTXSlideIndexesFact] = encoded
				}
				return documentworkflow.AgentDocumentRouteGrounding{}
			}
		},
		ScopeDirectory: documentworkflow.ScopePPTXDirectoryEntries,
		SliceWorkflowEvidence: func(run app.AgentRun, tool string, output any, mode workflowEvidenceSliceMode, maxBytes int, ownerRequest string) (string, error) {
			if mode != workflowEvidenceStructured || tool != toolspec.FilesRead || run.Workflow == nil {
				return slicePersistedToolEvidenceForRequest(tool, output, mode, maxBytes, ownerRequest), nil
			}
			outputMap, ok := outputAsMap(output)
			if !ok {
				return slicePersistedToolEvidenceForRequest(tool, output, mode, maxBytes, ownerRequest), nil
			}
			document, hasDocument := anyMap(outputMap["document"])
			if !hasDocument || !strings.EqualFold(strings.TrimSpace(stringValue(document["format"])), app.DocumentFormatPPTX) {
				return slicePersistedToolEvidenceForRequest(tool, output, mode, maxBytes, ownerRequest), nil
			}
			operation := documentworkflow.PPTXSelectedOperation(run)
			if operation == "" {
				operation = documentworkflow.PPTXDefaultOperationForScope(strings.TrimSpace(run.Workflow.Route.Facts[documentworkflow.PPTXScopeFact]))
			}
			return documentworkflow.PPTXTargetStructuredEvidenceForOperation(
				outputMap,
				strings.TrimSpace(run.Workflow.Route.Facts[documentworkflow.PPTXScopeFact]),
				operation,
				documentworkflow.DecodePPTXSlideIndexes(run.Workflow.Route.Facts[documentworkflow.PPTXSlideIndexesFact]),
				maxBytes,
			)
		},
		MaterializeSchemas: documentworkflow.MaterializePPTXMutationSchemas,
		DecisionRules:      []documentworkflow.OrderedDocumentDecisionRule{{Order: 110, Text: "For PPTX, obey the frozen scope: single_slide selects update_slide, whole_deck selects update_deck, exact_text selects replace_text, and structural selects only add_slide, duplicate_slide, or delete_slide."}},
		Operations:         operations,
	}
}

func pdfAgentDocumentPolicy() agentDocumentFormatPolicy {
	operations := map[string]agentDocumentOperationPolicy{}
	for _, operation := range []string{
		app.DocumentOperationExtractPages,
		app.DocumentOperationDeletePages,
		app.DocumentOperationRotatePages,
		app.DocumentOperationSplit,
	} {
		operation := operation
		operations[operation] = agentDocumentOperationPolicy{
			ValidateEvidence: func(ctx context.Context, runtime Runtime, run app.AgentRun, _ string, args map[string]any) error {
				return runtime.validatePDFTransformEvidence(ctx, run, operation, args)
			},
		}
	}
	return agentDocumentFormatPolicy{
		Format: app.DocumentFormatPDF, RouteOperations: []app.RouteOperation{app.RouteOperationTransform},
		MaterializeSchemas:  documentworkflow.MaterializePDFTransformSchemas,
		ProjectReadCoverage: projectPDFReadCoverage,
		Operations:          operations,
	}
}

func imageAgentDocumentPolicy() agentDocumentFormatPolicy {
	return agentDocumentFormatPolicy{Format: app.DocumentFormatImage, RouteOperations: []app.RouteOperation{app.RouteOperationEdit}}
}

func agentDocumentOperationForPlan(run app.AgentRun, definition app.ToolDefinition, plan toolPlan) (agentDocumentOperationPolicy, string, string, bool) {
	if plan.WorkflowID != app.WorkflowDocumentEdit || run.Workflow == nil {
		return agentDocumentOperationPolicy{}, "", "", false
	}
	routeFormat := documentworkflow.CanonicalAgentDocumentKey(firstNonEmptyString(run.Workflow.Route.Slots.Format, run.Workflow.Route.Facts["document_format"]))
	for _, capability := range definition.Capabilities {
		format := documentworkflow.CanonicalAgentDocumentKey(capability.Qualifiers[app.CapabilityQualifierFormat])
		operation := documentworkflow.CanonicalAgentDocumentKey(capability.Qualifiers[app.CapabilityQualifierOperation])
		if capability.Name != plan.Capability || capability.Name != app.ToolCapabilityDocumentEdit || format == "" || operation == "" || format != routeFormat {
			continue
		}
		policy, ok := registeredAgentDocumentFormatPolicies().operation(format, operation)
		return policy, format, operation, ok
	}
	return agentDocumentOperationPolicy{}, "", "", false
}

func scopeDocumentDirectoryEntries(route app.RouteDecision, entries []app.ToolDirectoryEntry) []app.ToolDirectoryEntry {
	policy, ok := registeredAgentDocumentFormatPolicies().policyForRoute(route)
	if !ok || policy.ScopeDirectory == nil {
		return entries
	}
	return policy.ScopeDirectory(route, entries)
}

func materializeDocumentOperationSchemas(definitions []app.ToolDefinition, view app.DirectoryView, entryIDs []app.ToolDirectoryEntryID) []app.ToolDefinition {
	if len(entryIDs) != 1 {
		return definitions
	}
	for _, entry := range view.Entries {
		if entry.ID != entryIDs[0] {
			continue
		}
		policy, ok := registeredAgentDocumentFormatPolicies().format(entry.Capability.Qualifiers[app.CapabilityQualifierFormat])
		if !ok || policy.MaterializeSchemas == nil {
			return definitions
		}
		return policy.MaterializeSchemas(definitions, view, entryIDs)
	}
	return definitions
}

func projectDocumentReadCoverage(call app.ToolCall, output map[string]any) documentworkflow.DocumentReadCoverage {
	policy, ok := registeredAgentDocumentFormatPolicies().policyForResult(call, output)
	if !ok || policy.ProjectReadCoverage == nil {
		return documentworkflow.DocumentReadCoverage{}
	}
	return policy.ProjectReadCoverage(call, output)
}

func (r Runtime) revalidateApprovedDocumentOperation(ctx context.Context, call app.ToolCall, definition app.ToolDefinition) error {
	run, ok, err := r.store.GetRun(ctx, call.RunID)
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("approved DOCX mutation run is unavailable")
	}
	plan := toolPlan{
		Name: call.Tool, Args: call.Arguments, WorkflowID: call.WorkflowID, WorkflowNodeID: call.WorkflowNodeID,
		ScopeRevision: call.ScopeRevision, Capability: call.Capability,
	}
	policy, _, _, registered := agentDocumentOperationForPlan(run, definition, plan)
	if !registered || policy.RevalidateApproved == nil {
		return nil
	}
	return policy.RevalidateApproved(ctx, r, call)
}
