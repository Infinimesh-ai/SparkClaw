package agent

import (
	"errors"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

// typedActionRoute turns a typed action the owner submitted through a
// client into its route decision, without intent routing. query is the
// message content cleaned for routing. A composition file (domains*.go)
// fills it.
var typedActionRoute func(catalog workflowprofile.RouteCatalog, action workflowprofile.ScheduleAction, query string) (app.RouteDecision, error)

func (r Runtime) scheduleActionRoute(action workflowprofile.ScheduleAction, content string) (app.RouteDecision, error) {
	if typedActionRoute == nil {
		return app.RouteDecision{}, errors.New("typed actions are not available")
	}
	return typedActionRoute(r.capabilities, action, workflowprofile.SemanticRoutingContent(content))
}
