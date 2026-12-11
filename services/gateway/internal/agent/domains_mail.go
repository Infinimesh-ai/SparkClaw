// Composition of the agent core with the mail and schedule domains.
package agent

import (
	mailworkflow "github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/mail"
	scheduleworkflow "github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/schedule"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

func init() {
	routeAdmissions = append(routeAdmissions, routeAdmission{
		Capability: app.CapabilityBrowserEmail, Admit: mailworkflow.AdmitRoute, BlockedReason: mailworkflow.AdmissionReason,
	})
	manualArgumentAdmissions = append(manualArgumentAdmissions, manualArgumentAdmission{
		Applies: mailworkflow.ManualSentReadApplies, Admit: mailworkflow.AdmitManualSentRead,
	})
	receiptGroundedSummaries = append(receiptGroundedSummaries, mailworkflow.ReadReceiptSummary)
	registerOutcomeRefinement(app.OutcomeAdapterBrowserEmailRead, mailworkflow.AdaptReadOutcome)
	registerOutcomeRefinement(app.OutcomeAdapterEmailList, mailworkflow.AdaptListOutcome)
	typedActionRoute = scheduleworkflow.ActionRoute
}
