package agent

import "github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"

// The Runtime is the workflowprofile.AdmissionHost of the admission checks
// its domains register (hooks_route_admission.go, hooks_manual_admission.go).

func (r Runtime) RouteCatalog() workflowprofile.RouteCatalog { return r.capabilities }

func (r Runtime) Sessions() workflowprofile.SessionReader {
	if r.store == nil {
		return nil
	}
	return r.store
}

func (r Runtime) EmailAdmission() workflowprofile.EmailAdmission { return r.emailAdmission }
