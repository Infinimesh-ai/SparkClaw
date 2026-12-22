package agent

import (
	"testing"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/jingsiscope"
)

func TestToolFailureReason(t *testing.T) {
	provided := func(reason string) *app.MessageRunContext {
		return &app.MessageRunContext{
			Source: app.MessageSourceContext{Adapter: jingsiscope.AdapterID}, Route: app.RouteDecision{Reason: reason},
		}
	}
	for name, test := range map[string]struct {
		run  app.AgentRun
		code workflowprofile.FailureCode
		want string
	}{
		"route not granted":       {run: app.AgentRun{MessageContext: provided(ReasonCapabilityNotGranted)}, want: ReasonCapabilityNotGranted},
		"another blocked route":   {run: app.AgentRun{MessageContext: provided(ReasonExternalDeliveryUnsupported)}},
		"no tool before a plan":   {run: app.AgentRun{MessageContext: provided("matched")}, code: workflowprofile.FailureToolUnavailable, want: ReasonToolUnavailable},
		"no tool in a stage":      {run: app.AgentRun{MessageContext: provided("matched"), Workflow: &app.WorkflowState{}}, code: workflowprofile.FailureToolUnavailable, want: ReasonToolUnavailable},
		"tool outside the scope":  {run: app.AgentRun{Workflow: &app.WorkflowState{}}, code: workflowprofile.FailureToolOutsideActiveScope, want: ReasonToolUnavailable},
		"model unavailable":       {run: app.AgentRun{MessageContext: provided("matched"), Workflow: &app.WorkflowState{}}, code: workflowprofile.FailureModelUnavailable},
		"failure without details": {run: app.AgentRun{}},
	} {
		before := test.run.MessageContext
		reason := ""
		if before != nil {
			reason = before.Route.Reason
		}
		if test.code != "" {
			recordWorkflowFailure(&test.run, test.code)
		}
		if got := ToolFailureReason(test.run); got != test.want {
			t.Errorf("%s: reason = %q, want %q", name, got, test.want)
		}
		if before != nil && before.Route.Reason != reason {
			t.Errorf("%s: a shared message context was changed", name)
		}
	}
}
