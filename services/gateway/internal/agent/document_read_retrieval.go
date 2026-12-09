package agent

import (
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

// document.read revision 5 keeps the direct complete read for documents that
// fit and adds a retrieval stage for documents too large to read whole
// (docs/large-document-context-design.md section 4.8).
const (
	documentReadStage           = "read_by_type"
	documentRetrievalStage      = "retrieve"
	documentReadNodeID          = app.WorkflowNodeID("document_read")
	documentRetrievalMaxQueries = 4
	// documentReadMaxAttempts covers the read, the bounded searches or
	// outline listings, and the final range read.
	documentReadMaxAttempts = documentRetrievalMaxQueries + 2

	documentOutlineResourceKind = "document_outline"
	documentSearchResourceKind  = "document_search"
	documentRangeResourceKind   = "document_range"
)

func documentRetrievalScope() app.CapabilityScope {
	return app.CapabilityScope{Requirements: []app.CapabilityRequirement{
		{Name: app.ToolCapabilityDocumentOutline},
		{Name: app.ToolCapabilityDocumentSearch},
		{Name: app.ToolCapabilityDocumentReadRange},
		{Name: app.ToolCapabilityDocumentSummarize},
	}, MaterializeAll: true}
}

func documentReadNode(format string) app.WorkflowNode {
	retrieval := documentRetrievalScope()
	pathBinding := func(capability string) app.ArgumentBinding {
		return app.ArgumentBinding{Capability: capability, Argument: "path", ResourceKind: "path", Source: app.ArgumentBindingRouteSlot, SourceKey: "target_ref"}
	}
	return app.WorkflowNode{
		ID: documentReadNodeID, InitialStage: documentReadStage, DependsOn: []app.WorkflowNodeID{"confirm_document_target"},
		Goal: app.NodeGoal{ObjectiveIDs: []string{"objective_1"}, Summary: "Read the exact governed path with its detected format, retrieving passages when it is too large to read whole", Completion: app.CompletionEvidence},
		InitialScope: app.CapabilityScope{Requirements: []app.CapabilityRequirement{{
			Name: app.ToolCapabilityDocumentRead, Qualifiers: map[string]string{app.CapabilityQualifierFormat: format},
		}}},
		Transitions: []app.ScopeTransition{
			{
				ID: "large_document_retrieval", On: app.TransitionPredicate{OutcomeSignals: []app.OutcomeSignal{app.OutcomeSignalRetrievalRequired}},
				NextStage: documentRetrievalStage, Replace: &retrieval, MaxActivations: 1,
			},
			{
				ID: "retrieval_query", On: app.TransitionPredicate{
					OutcomeSignals: []app.OutcomeSignal{app.OutcomeSignalResultsAvailable, app.OutcomeSignalNoResults},
					Assessments:    []app.AssessmentStatus{app.AssessmentNeedsMoreEvidence},
				},
				NextStage: documentRetrievalStage, Replace: &retrieval, MaxActivations: documentRetrievalMaxQueries,
			},
		},
		StageCapabilities: []app.StageCapabilityRule{
			{Stage: documentReadStage, Capabilities: []string{app.ToolCapabilityDocumentRead}},
			{Stage: documentRetrievalStage, Capabilities: []string{app.ToolCapabilityDocumentOutline, app.ToolCapabilityDocumentSearch, app.ToolCapabilityDocumentReadRange, app.ToolCapabilityDocumentSummarize}},
		},
		ArgumentBindings: []app.ArgumentBinding{
			pathBinding(app.ToolCapabilityDocumentRead), pathBinding(app.ToolCapabilityDocumentOutline),
			pathBinding(app.ToolCapabilityDocumentSearch), pathBinding(app.ToolCapabilityDocumentReadRange),
			pathBinding(app.ToolCapabilityDocumentSummarize),
		},
		AllowedRisks: []app.RiskLevel{app.RiskRead}, MaxAttempts: documentReadMaxAttempts,
	}
}

// DirectStage runs the format reader directly; only the retrieval stage
// asks the step model to choose queries.
func (documentReadProfileV5) DirectStage(state *app.WorkflowState) bool {
	if state == nil || len(state.ActiveNodeIDs) != 1 || state.ActiveNodeIDs[0] != documentReadNodeID {
		return false
	}
	return state.Nodes[documentReadNodeID].Stage == documentReadStage
}

func (documentReadProfileV5) DirectStageArguments(*app.WorkflowState) map[string]any { return nil }

func (documentReadProfileV5) Assess(_ *app.WorkflowState, outcome app.ToolOutcome) app.NodeAssessment {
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

func (documentReadProfileV5) StageContext(state *app.WorkflowState) workflowStageContext {
	stageContext := workflowStageContextForState(state, "inspect", "workspace", "workspace", "", "Dispatched by the document.read workflow contract.")
	if state.Nodes[documentReadNodeID].Stage != documentRetrievalStage {
		return stageContext
	}
	stageContext.Reason = documentRetrievalInstruction
	if documentReadGathers(state) {
		stageContext.Reason = documentRetrievalRoundInstruction
	}
	stageContext.EvidenceRequirements = []workflowEvidenceRequirement{
		{ResourceKind: documentOutlineResourceKind, Mode: workflowEvidenceStructured, Optional: true},
		{ResourceKind: documentSearchResourceKind, Mode: workflowEvidenceStructured, Optional: true},
	}
	return stageContext
}

const documentRetrievalInstruction = "Large-document retrieval stage: the document is too large to read whole, and its outline and latest search results are provisioned below. " +
	"Turn the owner request into 2-6 search keywords, including Chinese and English synonyms and the key terms it names, and call document.search; pass section with an outline node ID to search one chapter. " +
	"Then call document.read_range once with the chunk_ids (at most 12) that answer the request; neighbouring context is added automatically. " +
	"For a request about a whole chapter, call document.read_range with that chapter's section ID instead. " +
	"In a scanned document pages have no text until read: when search returns sections but no chunks, call document.read_range with the best section ID or a page range; its scanned pages are recognized first, at most 8 per call. " +
	"For a request about the whole document, such as summarizing an entire book or report, call document.summarize once instead of searching. " +
	"Use document.outline only when searches miss. Search at most three times; after that, read the best chunks you have."

// documentRetrievalRoundInstruction is the revision 13 retrieval stage. It
// describes the tools only; the caps and the judge bound the loop.
const documentRetrievalRoundInstruction = "Large-document retrieval stage: the document is too large to read whole, and its outline and search results are provisioned below. " +
	"document.search takes 2-6 keywords, including Chinese and English synonyms and the key terms the request names; pass section with the id of an outline node or of a search sections entry to search one chapter. " +
	"document.read_range reads passages: chunk_ids (at most 12) from search hits, with neighbouring context added automatically, or section with the id of an outline node or of a search sections entry for a whole chapter, or a page range. section takes an id such as n0003, never a heading title or path. " +
	"In a scanned document pages have no text until read: when search returns sections but no chunks, read the best section ID or a page range; its scanned pages are recognized first, at most 8 per call. " +
	"For a request about the whole document, such as summarizing an entire book or report, document.summarize reads it whole. " +
	"document.outline lists the structure. Passages read earlier are in the observations."
