package agent

import (
	"context"
	"slices"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/modelrouter"
)

// intentTargetPhase places the targets of a domain source among the targets
// the core grounds itself in projectIntentGrounding. The phases follow the
// URLs in the text and precede the conversation documents, in this order.
type intentTargetPhase int

const (
	// intentTargetPhaseDestination: a registered destination the text names.
	intentTargetPhaseDestination intentTargetPhase = iota + 1
	// intentTargetPhaseCurrentTab: the browser tab the text points at.
	intentTargetPhaseCurrentTab
	// intentTargetPhaseLocation: the place the text names.
	intentTargetPhaseLocation
)

// intentTargetPhases is the order the phases run in.
var intentTargetPhases = []intentTargetPhase{intentTargetPhaseDestination, intentTargetPhaseCurrentTab, intentTargetPhaseLocation}

// intentTargetSource grounds targets in the owner's text by rule.
type intentTargetSource struct {
	Phase   intentTargetPhase
	Targets func(content string) []workflowprofile.GroundedTarget
}

// intentTargetSources are the domain rule sources of intent grounding. The
// composition files (domains*.go) register them; within one phase they run
// in registration order.
var intentTargetSources []intentTargetSource

// domainIntentTargets returns the targets of every domain source, phase by
// phase.
func domainIntentTargets(content string) []groundedTarget {
	targets := []groundedTarget{}
	for _, phase := range intentTargetPhases {
		for _, source := range intentTargetSources {
			if source.Phase != phase {
				continue
			}
			for _, target := range source.Targets(content) {
				targets = append(targets, groundedTarget{Kind: target.Kind, Ref: target.Ref, Facts: target.Facts})
			}
		}
	}
	return targets
}

// modelTargetResolver grounds the targets of one kind with one model read of
// the owner's text, for a route that needs a target of that kind when the
// rules found none. Resolve returns an error only when the model call
// itself failed.
type modelTargetResolver struct {
	Kind    string
	Resolve func(ctx context.Context, runtime workflowprofile.StageRuntime, sessionID, runID, content string) ([]workflowprofile.GroundedTarget, error)
}

// modelTargetResolvers are the domain model resolvers of intent grounding,
// registered by the composition files (domains*.go).
var modelTargetResolvers []modelTargetResolver

// groundModelTargets asks the first resolver whose kind the route accepts.
// It returns the targets to route with, or a terminal route when the model
// is unavailable; no targets ask the owner.
func (r Runtime) groundModelTargets(ctx context.Context, grounding intentGroundingProjection, content string, base app.RouteDecision, kinds []string) ([]groundedTarget, *app.RouteDecision, error) {
	for _, resolver := range modelTargetResolvers {
		if !slices.Contains(kinds, resolver.Kind) {
			continue
		}
		resolved, err := resolver.Resolve(ctx, r, grounding.SessionID, grounding.RunID, content)
		if err != nil {
			if modelrouter.IsUnavailable(err) {
				// A model outage is reported as such, not as a missing target.
				base.Status, base.Slots, base.Facts = app.RouteBlocked, app.RouteSlots{}, nil
				base.Reason = workflowprofile.RoutingFailureReason(err)
				return nil, &base, nil
			}
			if ctx.Err() != nil {
				return nil, nil, ctx.Err()
			}
			return nil, nil, nil // Ask the owner for the target.
		}
		targets := make([]groundedTarget, 0, len(resolved))
		for _, target := range resolved {
			targets = append(targets, groundedTarget{Kind: target.Kind, Ref: target.Ref, Facts: target.Facts})
		}
		return targets, nil, nil
	}
	return nil, nil, nil
}
