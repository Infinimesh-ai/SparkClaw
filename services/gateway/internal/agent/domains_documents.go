// Composition of the agent core with the documents domain.
package agent

import (
	documentworkflow "github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/documents"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolspec"
)

// documentFormatPolicyRegistry registers the format policies of the
// documents domain.
func documentFormatPolicyRegistry() workflowprofile.DocumentFormatPolicyRegistry {
	return documentworkflow.FormatPolicyRegistry()
}

var documentEvidence = documentEvidenceExtension{
	Paragraphs:            documentworkflow.DocumentParagraphEvidence,
	Pages:                 documentworkflow.DocumentPageEvidence,
	SlideOperationContext: documentworkflow.PPTXSlideOperationContext,
}

var scopedRead = scopedReadExtension{
	Applies:                   documentworkflow.IsScopedDocumentRead,
	MultiSource:               documentworkflow.IsMultiDocumentRead,
	ScopeFact:                 documentworkflow.ScopeFact,
	ContentCapability:         documentworkflow.DocumentContentCapability,
	FinalEvidence:             documentworkflow.DocumentFinalEvidence,
	SampledEvidence:           documentworkflow.SampledDocumentEvidence,
	PartialMessage:            documentworkflow.DocumentScopedReadMessage,
	CanPresentPartialEvidence: documentworkflow.DocumentCanPresentPartialEvidence,
	BindArguments:             documentworkflow.BindReadArguments,
	BoundModelArguments:       documentworkflow.ScopedReadModelArguments,
	ApplyScope:                documentworkflow.ApplyScopeToFinalProjection,
	SelectTaskEvidence:        documentworkflow.SelectTaskEvidence,
}

var documentContext = documentContextExtension{
	RecordMessage:      documentworkflow.RecordMessageDocuments,
	RecordToolActivity: documentworkflow.RecordDocumentToolActivity,
	ConfirmTarget:      documentworkflow.ConfirmDocumentRecord,
	Resolve:            documentworkflow.ResolveDocumentContext,
	ResolveExternal:    documentworkflow.ResolveExternalMCPDocumentContext,
}

func init() {
	blockedWorkflowMessages[documentworkflow.LargeDocumentEditUnsupported] = ownerFailureMessage{class: failureUnsupported,
		zh: "这个文档太大，暂不支持直接修改，原文件保持不变。可以先就其中的内容提问或查找相关段落。",
		en: "This document is too large to edit directly for now; the original file is unchanged. You can still ask about or search its content."}
	blockedWorkflowMessages[documentworkflow.NoRegisteredEditorMatches] = ownerFailureMessage{class: failureUnsupported,
		zh: "暂不支持这种修改，原文件保持不变。可以换成直接改动文字、单元格、幻灯片或页面的说法。",
		en: "This kind of change is not supported yet; the original file is unchanged. You can rephrase it as a direct change to text, cells, slides or pages."}
	outputCopyMutationTools = append(outputCopyMutationTools, documentworkflow.IsDocumentMutationTool)
	approvalComposers[toolspec.ComposerPPTXDeckSlides] = documentworkflow.PPTXDeckApprovalSummary
	unlistedToolApprovalSummaries = append(unlistedToolApprovalSummaries, documentworkflow.UnlistedToolApprovalSummary)
	toolOutputPathSources = append(toolOutputPathSources, documentworkflow.DocumentOutputPaths)
	registerOutcomeRefinement(app.OutcomeAdapterDocumentRetrieval, documentworkflow.AdaptRetrievalOutcome)
	semanticRepairInstructions = append(semanticRepairInstructions, documentworkflow.SemanticRepairInstruction)
	toolResultPersistenceProjections = append(toolResultPersistenceProjections, documentworkflow.ProjectLocalizationPersistence)
	groundedSummarySources = append(groundedSummarySources,
		groundedSummarySource{
			Phase: groundedSummaryCompletedAction, Strategy: strategyDocumentMutation,
			Summarize: func(_, _ string, calls []app.ToolCall) (string, bool) {
				return documentworkflow.GroundedDocumentMutationSummary(calls)
			},
		},
		groundedSummarySource{
			Phase: groundedSummaryPendingAction, Strategy: strategyGroundedResult,
			Summarize: func(goal, _ string, calls []app.ToolCall) (string, bool) {
				return documentworkflow.PendingMutationApprovalSummary(goal, calls)
			},
		},
	)
}
