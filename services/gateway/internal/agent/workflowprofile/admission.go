package workflowprofile

import (
	"context"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

// RouteCatalog is the capability catalog a route is built and validated
// against.
type RouteCatalog interface {
	Revision() string
	PathTo(app.CapabilityID) ([]app.CapabilityID, error)
	ValidateDecision(app.RouteDecision) error
}

// SessionReader reads a conversation session.
type SessionReader interface {
	GetSession(ctx context.Context, id string) (app.Session, bool, error)
}

// EmailAdmission validates the owner's configured browser email account
// against its live login state and returns the binding a mail tool call is
// frozen to.
type EmailAdmission interface {
	Admit(ctx context.Context, ownerID, request string) (app.EmailAdmissionBinding, error)
}

// AdmissionHost is the part of the agent Runtime an admission check reads
// before a Workflow or a manual tool call runs: the capability catalog, the
// sessions, the configured email account admission and the audit log. The
// agent Runtime implements it. Sessions and EmailAdmission are nil when the
// Runtime has none.
type AdmissionHost interface {
	RouteCatalog() RouteCatalog
	Sessions() SessionReader
	EmailAdmission() EmailAdmission
	Audit(ctx context.Context, event app.AuditEvent)
}
