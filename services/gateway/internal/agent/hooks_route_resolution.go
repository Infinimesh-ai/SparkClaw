package agent

import (
	"context"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

// Route resolution extension points around the intent decision. The
// composition files (domains*.go) register them; they run in registration
// order.

// routeFollowups resume the route a previous run left for clarification
// when the owner's reply completes it; recent are the conversation's recent
// messages, newest first. They run before every direct route.
var routeFollowups []func(ctx context.Context, runtime workflowprofile.RouteRuntime, run app.AgentRun, text string, recent []app.Message) (app.RouteDecision, bool, error)

// directRoutes route a request the text alone settles, ahead of the intent
// decision.
var directRoutes []func(runtime workflowprofile.RouteRuntime, text string) (app.RouteDecision, bool)

// routeResolvers complete a routed request (a URL to look up, ...) before
// its route is admitted. A resolver leaves a route it does not own as is.
var routeResolvers []func(ctx context.Context, runtime workflowprofile.RouteRuntime, run app.AgentRun, route app.RouteDecision) (app.RouteDecision, error)

func (r Runtime) domainRouteFollowup(ctx context.Context, run app.AgentRun, text string, recent []app.Message) (app.RouteDecision, bool, error) {
	for _, followup := range routeFollowups {
		if route, ok, err := followup(ctx, r, run, text, recent); ok || err != nil {
			return route, ok, err
		}
	}
	return app.RouteDecision{}, false, nil
}

func (r Runtime) domainDirectRoute(text string) (app.RouteDecision, bool) {
	for _, direct := range directRoutes {
		if route, ok := direct(r, text); ok {
			return route, true
		}
	}
	return app.RouteDecision{}, false
}

func (r Runtime) resolveRoute(ctx context.Context, run app.AgentRun, route app.RouteDecision) (app.RouteDecision, error) {
	for _, resolve := range routeResolvers {
		var err error
		if route, err = resolve(ctx, r, run, route); err != nil {
			return route, err
		}
	}
	return route, nil
}
