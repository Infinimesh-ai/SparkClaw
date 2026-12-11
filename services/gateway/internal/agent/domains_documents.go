// Composition of the agent core with the documents domain.
package agent

import (
	documentworkflow "github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/documents"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
)

// documentFormatPolicyRegistry registers the format policies of the
// documents domain.
func documentFormatPolicyRegistry() workflowprofile.DocumentFormatPolicyRegistry {
	return workflowprofile.NewRegisteredDocumentFormatPolicyRegistry(documentworkflow.CommonDocumentDecisionRules(), documentworkflow.FormatPolicies()...)
}
