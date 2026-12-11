package agent

import (
	"context"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
)

// A manualArgumentAdmission rebinds the arguments of a policy-authorized
// manual tool call from fresh Runtime state before the call runs. Caller
// supplied arguments never authorize what it admits. The composition files
// (domains*.go) register them; the first one that applies runs.
type manualArgumentAdmission struct {
	Applies func(tool string, args map[string]any) bool
	// Admit returns the arguments the call runs with, or an error that
	// fails the call before it runs.
	Admit func(ctx context.Context, host workflowprofile.AdmissionHost, sessionID, runID string, args map[string]any) (map[string]any, error)
}

var manualArgumentAdmissions []manualArgumentAdmission

func manualArgumentAdmissionFor(tool string, args map[string]any) (manualArgumentAdmission, bool) {
	for _, admission := range manualArgumentAdmissions {
		if admission.Applies(tool, args) {
			return admission, true
		}
	}
	return manualArgumentAdmission{}, false
}
