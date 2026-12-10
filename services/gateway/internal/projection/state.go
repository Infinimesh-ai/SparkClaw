package projection

import (
	"strings"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

func OperationStateForRun(run app.AgentRun) string {
	state := strings.ToLower(strings.TrimSpace(run.State))
	switch state {
	case "completed", "succeeded":
		return "completed"
	case "approval_pending", "awaiting_approval":
		return "approval_required"
	case "cancelled", "canceled":
		return "cancelled"
	case "failed", "blocked":
		return "failed"
	case "received", "routing", "running", "executing":
		return "running"
	default:
		if run.CompletedAt != nil {
			return "completed"
		}
		return "running"
	}
}

func OwnerIDForSession(session app.Session) string {
	if strings.TrimSpace(session.OwnerID) == "" {
		return app.DefaultOwnerID
	}
	return session.OwnerID
}
