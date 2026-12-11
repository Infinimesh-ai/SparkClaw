package agent

import (
	"context"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

// A routeAdmission validates a matched route against live state before its
// Workflow is created, and may add Runtime-owned facts to it. The
// composition files (domains*.go) register them; the first one whose
// capability the route targets runs.
type routeAdmission struct {
	Capability app.CapabilityID
	// Admit returns the admitted route, or an error that blocks it.
	Admit func(ctx context.Context, host workflowprofile.AdmissionHost, sessionID, runID, ownerID, request string, route app.RouteDecision) (app.RouteDecision, error)
	// BlockedReason is the route reason recorded when Admit fails.
	BlockedReason func(error) string
}

var routeAdmissions []routeAdmission

func routeAdmissionFor(route app.RouteDecision) (routeAdmission, bool) {
	for _, admission := range routeAdmissions {
		if routeTargetsCapability(route, admission.Capability) {
			return admission, true
		}
	}
	return routeAdmission{}, false
}

func routeTargetsCapability(route app.RouteDecision, capability app.CapabilityID) bool {
	return len(route.CapabilityPath) > 0 && route.CapabilityPath[len(route.CapabilityPath)-1] == capability
}
