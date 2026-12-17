package agent

import (
	"context"
	"strings"
	"testing"

	documentworkflow "github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/documents"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/semanticrouting"
)

func TestClarificationTopTwoFiltersWithoutBackfill(t *testing.T) {
	r, _, _, closeRuntime := newWorkflowE2ERuntime(t, nil)
	defer closeRuntime()
	read, _ := r.semanticRouter.graph.Candidate("document.read#read")
	answer, _ := r.semanticRouter.graph.Candidate("conversation.answer#answer")
	// Only the two candidates the model named are offered; a third entry is
	// never used to backfill one that is not executable.
	decision := semanticrouting.Decision{Verdict: semanticrouting.VerdictAmbiguous, Candidates: []semanticrouting.Candidate{read, read, answer}}
	if p := r.routingClarification("处理一下", app.MessageSourceWeb, decision, intentGroundingProjection{}, documentworkflow.DocumentContextResolution{}, app.RouteDecision{Status: app.RouteClarify}); p != nil {
		t.Fatal("invalid top2 was filled from a lower candidate")
	}
	decision.Candidates = []semanticrouting.Candidate{read, answer}
	if p := r.routingClarification("处理一下", app.MessageSourceWeb, semanticrouting.Decision{Verdict: semanticrouting.VerdictLow, ReasonCode: semanticrouting.ReasonModelNoRoute}, intentGroundingProjection{}, documentworkflow.DocumentContextResolution{}, app.RouteDecision{Status: app.RouteUnmatched}); p != nil {
		t.Fatalf("no_route offered choices: %+v", p)
	}
	p := r.routingClarification("处理一下", app.MessageSourceWeb, decision, intentGroundingProjection{}, documentworkflow.DocumentContextResolution{}, app.RouteDecision{Status: app.RouteClarify})
	if p == nil || len(p.Choices) != 1 || p.Choices[0].CandidateID != answer.ID || strings.Contains(p.Text, answer.ID) || strings.Contains(p.Choices[0].Label, answer.ID) {
		t.Fatalf("invalid candidate labels/choice: %+v", p)
	}
	for _, source := range []app.MessageSourceKind{app.MessageSourceThirdPartyDevice, app.MessageSourceTimer} {
		if p := r.routingClarification("处理一下", source, decision, intentGroundingProjection{}, documentworkflow.DocumentContextResolution{}, app.RouteDecision{Status: app.RouteClarify}); p != nil {
			t.Fatalf("interactive selection escaped source boundary: %s", source)
		}
	}
}

type changingEndpointRouter struct{ calls int }

func (r *changingEndpointRouter) ResolveMessageControl(_ context.Context, request MessageControlRouteRequest) (DeliveryTargetSelection, error) {
	r.calls++
	id := app.EndpointID("first")
	if r.calls > 1 {
		id = "replacement"
	}
	return DeliveryTargetSelection{Status: TargetResolved, RequestedProviderKey: request.Directive.RequestedProviderKey, RequestedRecipientText: request.Directive.RequestedRecipientText, ResolvedEndpointID: id, ResolutionRule: "test_unique"}, nil
}
func TestDeliveryEndpointCannotChangeAfterBinding(t *testing.T) {
	r, st, session, closeRuntime := newWorkflowE2ERuntime(t, nil)
	defer closeRuntime()
	resolver := &changingEndpointRouter{}
	r = r.WithMessageControlRouter(resolver)
	result, err := r.HandleMessage(t.Context(), session.ID, "查询今天杭州的天气，通过 qq 发给 Bob")
	if err != nil {
		t.Fatal(err)
	}
	if resolver.calls < 2 || result.RouteDecision == nil || result.RouteDecision.Status == app.RouteMatched || result.Run.Workflow != nil || len(testListToolCalls(st, session.ID)) != 0 {
		t.Fatalf("changed endpoint was dispatched: calls=%d route=%+v", resolver.calls, result.RouteDecision)
	}
	if result.Run.MessageContext.ReturnRoute.Mode == app.ReturnToEndpoint {
		t.Fatal("unbound external endpoint was frozen")
	}
}
