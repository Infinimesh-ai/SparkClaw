package documents

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolspec"
)

var (
	formatPolicyRegistryOnce sync.Once
	formatPolicyRegistry     workflowprofile.DocumentFormatPolicyRegistry
)

// FormatPolicyRegistry is the registry of FormatPolicies with the common
// edit rules, checked against the canonical format catalog.
func FormatPolicyRegistry() workflowprofile.DocumentFormatPolicyRegistry {
	formatPolicyRegistryOnce.Do(func() {
		formatPolicyRegistry = workflowprofile.NewRegisteredDocumentFormatPolicyRegistry(CommonDocumentEditRules(), FormatPolicies()...)
	})
	return formatPolicyRegistry
}

// FormatPolicies are the policies of the canonical document formats, in
// catalog order, followed by the image routing policy.
func FormatPolicies() []workflowprofile.DocumentFormatPolicy {
	implementations := map[string]workflowprofile.DocumentFormatPolicy{
		app.DocumentFormatText: textAgentDocumentPolicy(),
		app.DocumentFormatDOCX: docxAgentDocumentPolicy(),
		app.DocumentFormatXLSX: xlsxAgentDocumentPolicy(),
		app.DocumentFormatPPTX: pptxAgentDocumentPolicy(),
		app.DocumentFormatPDF:  pdfAgentDocumentPolicy(),
	}
	policies := make([]workflowprofile.DocumentFormatPolicy, 0, len(implementations)+1)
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

func textAgentDocumentPolicy() workflowprofile.DocumentFormatPolicy {
	return workflowprofile.DocumentFormatPolicy{
		Format: app.DocumentFormatText, RouteOperations: []app.RouteOperation{app.RouteOperationEdit},
		Operations: map[string]workflowprofile.DocumentOperationPolicy{app.DocumentOperationReplaceText: {ModelRequiredArguments: replaceTextModelRequired}},
	}
}

// The model must say whether every occurrence is meant: an optional flag is
// left out, and the edit then fails on the second match.
var replaceTextModelRequired = []string{"all_occurrences"}

func docxAgentDocumentPolicy() workflowprofile.DocumentFormatPolicy {
	operations := map[string]workflowprofile.DocumentOperationPolicy{}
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
		if operation == app.DocumentOperationReplaceText {
			modelRequired = replaceTextModelRequired
		}
		if operation == app.DocumentOperationReplaceParagraph || operation == app.DocumentOperationDeleteParagraph || operation == app.DocumentOperationSetTextStyle {
			modelRequired = append(modelRequired, "paragraph_index")
		}
		operations[operation] = workflowprofile.DocumentOperationPolicy{
			RuntimeBoundArguments:  runtimeBound,
			ModelRequiredArguments: modelRequired,
			BindArguments: func(ctx context.Context, host workflowprofile.DocumentPolicyHost, run app.AgentRun, args map[string]any) (map[string]any, error) {
				return bindDOCXMutationEvidence(ctx, host, run, operation, args)
			},
			ValidateEvidence: func(ctx context.Context, host workflowprofile.DocumentPolicyHost, run app.AgentRun, toolName string, args map[string]any) error {
				return validateDOCXMutationEvidence(ctx, host, run, toolName, operation, args)
			},
			RevalidateApproved: func(ctx context.Context, host workflowprofile.DocumentPolicyHost, call app.ToolCall) error {
				return revalidateApprovedDOCXMutation(ctx, host, call, operation)
			},
		}
	}
	return workflowprofile.DocumentFormatPolicy{
		Format: app.DocumentFormatDOCX, RouteOperations: []app.RouteOperation{app.RouteOperationEdit},
		EditRules:          []workflowprofile.OrderedDocumentEditRule{{Order: 50, Text: "For DOCX, the visible editors currently mutate body paragraph text or style only. Return the typed unsupported outcome for table-cell, header, footer, footnote, endnote, text-box, comment, field, drawing, tracked-change, or other unsupported targets unless one visible editor explicitly advertises that target."}},
		MaterializeSchemas: MaterializeDOCXMutationSchemas,
		Operations:         operations,
	}
}

func xlsxAgentDocumentPolicy() workflowprofile.DocumentFormatPolicy {
	operations := map[string]workflowprofile.DocumentOperationPolicy{}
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
		if targetHash := XLSXTargetHashArgument(operation); targetHash != "" {
			runtimeBound = append(runtimeBound, targetHash)
		}
		var modelRequired []string
		if operation == app.DocumentOperationReplaceText {
			modelRequired = replaceTextModelRequired
		}
		operations[operation] = workflowprofile.DocumentOperationPolicy{
			RuntimeBoundArguments:  runtimeBound,
			ModelRequiredArguments: modelRequired,
			BindArguments: func(ctx context.Context, host workflowprofile.DocumentPolicyHost, run app.AgentRun, args map[string]any) (map[string]any, error) {
				return bindXLSXEditEvidence(ctx, host, run, operation, args)
			},
			ValidateEvidence: func(ctx context.Context, host workflowprofile.DocumentPolicyHost, run app.AgentRun, _ string, args map[string]any) error {
				return validateXLSXEditEvidence(ctx, host, run, operation, args)
			},
		}
	}
	return workflowprofile.DocumentFormatPolicy{
		Format: app.DocumentFormatXLSX, RouteOperations: []app.RouteOperation{app.RouteOperationEdit},
		ValidateEvidenceSlice: func(text string) error {
			if complete, handled := XLSXEvidenceSelectionState(text); handled && !complete {
				return errors.New("required XLSX target evidence exceeds the stage evidence budget")
			}
			return nil
		},
		ProjectEvidenceAudit: XLSXEvidenceAuditFields,
		SliceStructuredEvidence: func(output map[string]any, maxBytes int, ownerRequest string) string {
			return xlsxSheetEvidenceProjection(output, ownerRequest, maxBytes)
		},
		BuildReadEvidence: xlsxDocumentReadEvidence,
		EditRules: []workflowprofile.OrderedDocumentEditRule{
			{Order: 60, Text: "Treat the structured observation only as verification for mutation target and content the owner explicitly provided; never invent a missing target or new value from observed data. For a cell update, require the owner to supply the new value and either the exact cell address or a uniquely identifying existing record plus field; otherwise return the typed unsupported outcome."},
			{Order: 70, Text: "For structured rows, change one explicit cell with a cell editor; change multiple supplied fields of one existing row with a row update; do not turn either request into a new row."},
			{Order: 80, Text: "Choose positional insertion only for a new row with an explicit before or after anchor, append only for a new row at the final structured boundary, and delete-row only for explicit removal of the complete row."},
			{Order: 90, Text: "Clearing a cell, removing exact matching text, deleting a column, deleting the workbook file, and an ambiguous target are not complete-row deletion requests; return the typed unsupported outcome when no visible editor matches exactly."},
		},
		Operations: operations,
	}
}

func pptxAgentDocumentPolicy() workflowprofile.DocumentFormatPolicy {
	operations := map[string]workflowprofile.DocumentOperationPolicy{}
	for _, operation := range []string{
		app.DocumentOperationReplaceText,
		app.DocumentOperationAddSlide,
		app.DocumentOperationUpdateSlide,
		app.DocumentOperationUpdateDeck,
		app.DocumentOperationDuplicateSlide,
		app.DocumentOperationDeleteSlide,
	} {
		operation := operation
		var modelRequired []string
		if operation == app.DocumentOperationReplaceText {
			modelRequired = replaceTextModelRequired
		}
		operations[operation] = workflowprofile.DocumentOperationPolicy{
			RuntimeBoundArguments:  []string{app.DocumentSourceSHA256Argument},
			ModelRequiredArguments: modelRequired,
			BindArguments: func(ctx context.Context, host workflowprofile.DocumentPolicyHost, run app.AgentRun, args map[string]any) (map[string]any, error) {
				return BindPPTXEditArguments(ctx, host, run, operation, args)
			},
			ValidateEvidence: func(ctx context.Context, host workflowprofile.DocumentPolicyHost, run app.AgentRun, _ string, args map[string]any) error {
				return validatePPTXEditEvidence(ctx, host, run, operation, args)
			},
			RevalidateApproved: func(ctx context.Context, host workflowprofile.DocumentPolicyHost, call app.ToolCall) error {
				return revalidateApprovedPPTXMutation(ctx, host, call, operation)
			},
			NormalizeSemanticOutput: pptxSemanticNormalizer(operation),
		}
	}
	return workflowprofile.DocumentFormatPolicy{
		Format: app.DocumentFormatPPTX, RouteOperations: []app.RouteOperation{app.RouteOperationEdit},
		GroundRoute: func(content string, operation app.RouteOperation, facts map[string]string) workflowprofile.DocumentRouteGrounding {
			if operation != app.RouteOperationEdit {
				return workflowprofile.DocumentRouteGrounding{}
			}
			grounded := GroundPPTXEditScope(content)
			switch grounded.Scope {
			case PPTXScopeUnsupported:
				return workflowprofile.DocumentRouteGrounding{Status: app.RouteBlocked, Reason: grounded.Reason}
			case PPTXScopeUnspecified:
				return workflowprofile.DocumentRouteGrounding{Status: app.RouteClarify, Reason: grounded.Reason}
			default:
				facts[PPTXScopeFact] = grounded.Scope
				if encoded := EncodePPTXSlideIndexes(grounded.SlideIndexes); encoded != "" {
					facts[PPTXSlideIndexesFact] = encoded
				}
				return workflowprofile.DocumentRouteGrounding{}
			}
		},
		ScopeDirectory: ScopePPTXDirectoryEntries,
		SliceWorkflowEvidence: func(run app.AgentRun, tool string, output any, mode workflowprofile.EvidenceSliceMode, maxBytes int, ownerRequest string) (string, bool, error) {
			if mode != workflowEvidenceStructured || tool != toolspec.FilesRead || run.Workflow == nil {
				return "", false, nil
			}
			outputMap, ok := workflowprofile.OutputAsMap(output)
			if !ok {
				return "", false, nil
			}
			document, hasDocument := anyMap(outputMap["document"])
			if !hasDocument || !strings.EqualFold(strings.TrimSpace(stringValue(document["format"])), app.DocumentFormatPPTX) {
				return "", false, nil
			}
			operation := PPTXSelectedOperation(run)
			if operation == "" {
				operation = PPTXDefaultOperationForScope(strings.TrimSpace(run.Workflow.Route.Facts[PPTXScopeFact]))
			}
			text, err := PPTXTargetStructuredEvidenceForOperation(
				outputMap,
				strings.TrimSpace(run.Workflow.Route.Facts[PPTXScopeFact]),
				operation,
				DecodePPTXSlideIndexes(run.Workflow.Route.Facts[PPTXSlideIndexesFact]),
				maxBytes,
			)
			return text, true, err
		},
		MaterializeSchemas: MaterializePPTXMutationSchemas,
		EditRules:          []workflowprofile.OrderedDocumentEditRule{{Order: 110, Text: "For PPTX, obey the frozen scope: single_slide uses update_slide, whole_deck uses update_deck, exact_text uses replace_text, and structural uses only add_slide, duplicate_slide, or delete_slide."}},
		Operations:         operations,
	}
}

func pdfAgentDocumentPolicy() workflowprofile.DocumentFormatPolicy {
	operations := map[string]workflowprofile.DocumentOperationPolicy{}
	for _, operation := range []string{
		app.DocumentOperationExtractPages,
		app.DocumentOperationDeletePages,
		app.DocumentOperationRotatePages,
		app.DocumentOperationSplit,
	} {
		operation := operation
		operations[operation] = workflowprofile.DocumentOperationPolicy{
			ValidateEvidence: func(_ context.Context, _ workflowprofile.DocumentPolicyHost, run app.AgentRun, _ string, args map[string]any) error {
				return validatePDFTransformEvidence(run, operation, args)
			},
			CheckSemanticOutput: pdfSemanticCheck(operation),
		}
	}
	return workflowprofile.DocumentFormatPolicy{
		Format: app.DocumentFormatPDF, RouteOperations: []app.RouteOperation{app.RouteOperationTransform},
		MaterializeSchemas:  MaterializePDFTransformSchemas,
		ProjectReadCoverage: projectPDFReadCoverage,
		Operations:          operations,
	}
}

// imageAgentDocumentPolicy keeps images read-only: no route operation writes
// an image, so a clarification never offers editing one and preflight answers
// an edit request with document_format_read_only.
func imageAgentDocumentPolicy() workflowprofile.DocumentFormatPolicy {
	return workflowprofile.DocumentFormatPolicy{Format: app.DocumentFormatImage}
}

// pdf.transform takes page numbers whose meaning depends on the operation: a
// model asked to "delete page 2" of a three-page PDF has answered with the
// pages that remain ([1, 3]), and an approved run then removed the wrong
// pages. When the request names its pages once and plainly, the call must list
// exactly those pages.

func validatePDFTransformEvidence(run app.AgentRun, operation string, args map[string]any) error {
	if run.Workflow == nil {
		return nil
	}
	return ValidatePDFTransformRequestPages(run.Workflow.Route.Slots.Query, operation, args)
}
