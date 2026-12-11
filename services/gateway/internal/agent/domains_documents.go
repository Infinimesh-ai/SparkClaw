// Composition of the agent core with the documents domain.
package agent

import (
	documentworkflow "github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/documents"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

// documentFormatPolicyRegistry registers the format policies of the
// documents domain.
func documentFormatPolicyRegistry() workflowprofile.DocumentFormatPolicyRegistry {
	return documentworkflow.FormatPolicyRegistry()
}

var documentContext = documentContextExtension{
	RecordMessage:      documentworkflow.RecordMessageDocuments,
	RecordToolActivity: documentworkflow.RecordDocumentToolActivity,
	ConfirmTarget:      documentworkflow.ConfirmDocumentRecord,
	Resolve:            documentworkflow.ResolveDocumentContext,
	ResolveExternal:    documentworkflow.ResolveExternalMCPDocumentContext,
}

func init() {
	groundedSummarySources = append(groundedSummarySources,
		groundedSummarySource{
			Phase: groundedSummaryCompletedAction, Strategy: strategyDocumentMutation,
			Summarize: func(_ string, calls []app.ToolCall) (string, bool) {
				return documentworkflow.GroundedDocumentMutationSummary(calls)
			},
		},
		groundedSummarySource{
			Phase: groundedSummaryPendingAction, Strategy: strategyGroundedResult,
			Summarize: documentworkflow.PendingMutationApprovalSummary,
		},
	)
}
