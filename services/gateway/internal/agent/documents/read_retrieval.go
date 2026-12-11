package documents

import (
	"strings"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

// The format-direct document read keeps the complete read for documents
// that fit and adds a retrieval stage for documents too large to read whole
// (docs/large-document-context-design.md section 4.8). It serves images and
// reads of several documents.
const (
	DocumentReadStage           = "read_by_type"
	DocumentRetrievalStage      = "retrieve"
	DocumentReadNodeID          = app.WorkflowNodeID("document_read")
	documentRetrievalMaxQueries = 4
	// documentReadMaxAttempts covers the read, the bounded searches or
	// outline listings, and the final range read.
	documentReadMaxAttempts = documentRetrievalMaxQueries + 2

	DocumentOutlineResourceKind = workflowprofile.DocumentOutlineResourceKind
	DocumentSearchResourceKind  = workflowprofile.DocumentSearchResourceKind
	DocumentRangeResourceKind   = workflowprofile.DocumentRangeResourceKind
)

func DocumentRetrievalScope() app.CapabilityScope {
	return app.CapabilityScope{Requirements: []app.CapabilityRequirement{
		{Name: app.ToolCapabilityDocumentOutline},
		{Name: app.ToolCapabilityDocumentSearch},
		{Name: app.ToolCapabilityDocumentReadRange},
		{Name: app.ToolCapabilityDocumentSummarize},
	}, MaterializeAll: true}
}

func documentReadNode(format string) app.WorkflowNode {
	retrieval := DocumentRetrievalScope()
	pathBinding := func(capability string) app.ArgumentBinding {
		return app.ArgumentBinding{Capability: capability, Argument: "path", ResourceKind: "path", Source: app.ArgumentBindingRouteSlot, SourceKey: "target_ref"}
	}
	return app.WorkflowNode{
		ID: DocumentReadNodeID, InitialStage: DocumentReadStage, DependsOn: []app.WorkflowNodeID{"confirm_document_target"},
		Goal: app.NodeGoal{ObjectiveIDs: []string{"objective_1"}, Summary: "Read the exact governed path with its detected format, retrieving passages when it is too large to read whole", Completion: app.CompletionEvidence},
		InitialScope: app.CapabilityScope{Requirements: []app.CapabilityRequirement{{
			Name: app.ToolCapabilityDocumentRead, Qualifiers: map[string]string{app.CapabilityQualifierFormat: format},
		}}},
		Transitions: []app.ScopeTransition{
			{
				ID: "large_document_retrieval", On: app.TransitionPredicate{OutcomeSignals: []app.OutcomeSignal{app.OutcomeSignalRetrievalRequired}},
				NextStage: DocumentRetrievalStage, Replace: &retrieval, MaxActivations: 1,
			},
			{
				ID: "retrieval_query", On: app.TransitionPredicate{
					OutcomeSignals: []app.OutcomeSignal{app.OutcomeSignalResultsAvailable, app.OutcomeSignalNoResults},
					Assessments:    []app.AssessmentStatus{app.AssessmentNeedsMoreEvidence},
				},
				NextStage: DocumentRetrievalStage, Replace: &retrieval, MaxActivations: documentRetrievalMaxQueries,
			},
		},
		StageCapabilities: []app.StageCapabilityRule{
			{Stage: DocumentReadStage, Capabilities: []string{app.ToolCapabilityDocumentRead}},
			{Stage: DocumentRetrievalStage, Capabilities: []string{app.ToolCapabilityDocumentOutline, app.ToolCapabilityDocumentSearch, app.ToolCapabilityDocumentReadRange, app.ToolCapabilityDocumentSummarize}},
		},
		ArgumentBindings: []app.ArgumentBinding{
			pathBinding(app.ToolCapabilityDocumentRead), pathBinding(app.ToolCapabilityDocumentOutline),
			pathBinding(app.ToolCapabilityDocumentSearch), pathBinding(app.ToolCapabilityDocumentReadRange),
			pathBinding(app.ToolCapabilityDocumentSummarize),
		},
		AllowedRisks: []app.RiskLevel{app.RiskRead}, MaxAttempts: documentReadMaxAttempts,
	}
}

// DocumentDirectRead is the stage behaviour of the format-direct read node.
type DocumentDirectRead struct{}

// DirectStage runs the format reader directly; only the retrieval stage
// asks the step model to choose queries.
func (DocumentDirectRead) DirectStage(state *app.WorkflowState) bool {
	if state == nil || len(state.ActiveNodeIDs) != 1 || state.ActiveNodeIDs[0] != DocumentReadNodeID {
		return false
	}
	return state.Nodes[DocumentReadNodeID].Stage == DocumentReadStage
}

func (DocumentDirectRead) DirectStageArguments(*app.WorkflowState) map[string]any { return nil }

func (DocumentDirectRead) Assess(_ *app.WorkflowState, outcome app.ToolOutcome) app.NodeAssessment {
	assessment := baseNodeAssessment(outcome)
	switch {
	case containsOutcomeSignal(outcome.Signals, app.OutcomeSignalContentAvailable):
		assessment.Status, assessment.ReasonCode = app.AssessmentComplete, "document_content_available"
	case containsOutcomeSignal(outcome.Signals, app.OutcomeSignalRetrievalRequired):
		assessment.Status, assessment.ReasonCode = app.AssessmentNeedsMoreEvidence, "document_retrieval_required"
	case containsOutcomeSignal(outcome.Signals, app.OutcomeSignalResultsAvailable), containsOutcomeSignal(outcome.Signals, app.OutcomeSignalNoResults):
		assessment.Status, assessment.ReasonCode = app.AssessmentNeedsMoreEvidence, "document_retrieval_query_completed"
	default:
		assessment.Status, assessment.ReasonCode = app.AssessmentBlocked, "document_read_failed"
	}
	return assessment
}

func (DocumentDirectRead) StageContext(state *app.WorkflowState) workflowStageContext {
	stageContext := workflowStageContextForState(state, "inspect", "workspace", "workspace", "", "Dispatched by the document.read workflow contract.")
	if state.Nodes[DocumentReadNodeID].Stage != DocumentRetrievalStage {
		return stageContext
	}
	stageContext.Reason = documentRetrievalRoundInstruction
	stageContext.EvidenceRequirements = []workflowEvidenceRequirement{
		{ResourceKind: DocumentOutlineResourceKind, Mode: workflowEvidenceStructured, Optional: true},
		{ResourceKind: DocumentSearchResourceKind, Mode: workflowEvidenceStructured, Optional: true},
	}
	return stageContext
}

// documentRetrievalRoundInstruction is the revision 13 retrieval stage. It
// describes the tools only; the caps and the judge bound the loop.
const documentRetrievalRoundInstruction = "Large-document retrieval stage: the document is too large to read whole, and its outline and search results are provisioned below. " +
	"document.search takes 2-6 keywords, including Chinese and English synonyms and the key terms the request names; pass section with the id of an outline node or of a search sections entry to search one chapter. " +
	"document.read_range reads passages: chunk_ids (at most 12) from search hits, with neighbouring context added automatically, or section with the id of an outline node or of a search sections entry for a whole chapter, or a page range. section takes an id such as n0003, never a heading title or path. " +
	"In a scanned document pages have no text until read: when search returns sections but no chunks, read the best section ID or a page range; its scanned pages are recognized first, at most 8 per call. " +
	"For a request about the whole document, such as summarizing an entire book or report, document.summarize reads it whole. " +
	"document.outline lists the structure. Passages read earlier are in the observations."

// AdaptRetrievalOutcome refines the generic outcome of a document index
// query: it maps index queries to retrieval-stage
// signals; each result is a resource ref the next stage provisions.
func AdaptRetrievalOutcome(call app.ToolCall, outcome app.ToolOutcome) app.ToolOutcome {
	if call.Status == app.ToolCallStatusFailed {
		// A rejected query, such as an unknown section ID, is a miss: the
		// step model sees the error and may query again within the stage's
		// bounded query transitions.
		outcome.Signals = []app.OutcomeSignal{app.OutcomeSignalNoResults}
		outcome.Refs = []app.ResourceRef{{Kind: "document_call", Provenance: call.ID, Attributes: map[string]string{"capability": call.Capability}}}
		return outcome
	}
	output, ok := anyMap(call.Result)
	if !ok || !toolCallCompleted(call) {
		return outcome
	}
	path := firstNonEmptyString(output["rel_path"], output["path"])
	switch call.Capability {
	case app.ToolCapabilityDocumentSearch:
		outcome.Signals = []app.OutcomeSignal{app.OutcomeSignalNoResults}
		if intLikeValue(output["count"]) > 0 {
			outcome.Signals = []app.OutcomeSignal{app.OutcomeSignalResultsAvailable}
		}
		outcome.Refs = []app.ResourceRef{{Kind: DocumentSearchResourceKind, Ref: path, Provenance: call.ID, Attributes: DocumentReadOutcomeAttributes(call, output)}}
	case app.ToolCapabilityDocumentOutline:
		outcome.Signals = []app.OutcomeSignal{app.OutcomeSignalResultsAvailable}
		outcome.Refs = []app.ResourceRef{{Kind: DocumentOutlineResourceKind, Ref: path, Provenance: call.ID, Attributes: DocumentReadOutcomeAttributes(call, output)}}
	case app.ToolCapabilityDocumentReadRange, app.ToolCapabilityDocumentSummarize:
		if strings.TrimSpace(firstNonEmptyString(output["content"])) != "" {
			outcome.Signals = []app.OutcomeSignal{app.OutcomeSignalContentAvailable}
		}
		outcome.Refs = []app.ResourceRef{{Kind: DocumentRangeResourceKind, Ref: path, Provenance: call.ID, Attributes: DocumentReadOutcomeAttributes(call, output)}}
	}
	return outcome
}
