// Composition of the agent core with the mail and schedule domains.
package agent

import (
	scheduleworkflow "github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/schedule"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolspec"
)

func init() {
	routeAdmissions = append(routeAdmissions, routeAdmission{
		Capability: app.CapabilityBrowserEmail, Admit: admitEmailRoute, BlockedReason: emailAdmissionReason,
	})
	manualArgumentAdmissions = append(manualArgumentAdmissions, manualArgumentAdmission{
		Applies: func(tool string, args map[string]any) bool {
			return tool == toolspec.EmailRead && args["sent_match"] != nil
		},
		Admit: admitManualSentRead,
	})
	receiptGroundedSummaries = append(receiptGroundedSummaries, groundedEmailReadSummary)
	registerOutcomeRefinement(app.OutcomeAdapterBrowserEmailRead, adaptBrowserEmailReadOutcome)
	registerOutcomeRefinement(app.OutcomeAdapterEmailList, adaptEmailListOutcome)
	typedActionRoute = scheduleworkflow.ActionRoute
}
