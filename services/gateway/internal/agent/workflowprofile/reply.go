package workflowprofile

import (
	"context"
	"strings"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/modelrouter"
)

// ReplyRuntime is the part of the agent Runtime a domain run that bypasses
// intent routing and answers directly uses: its matched route and the end
// of the run. The agent Runtime implements it.
type ReplyRuntime interface {
	// MatchedRoute is the matched route of a run bound to capability
	// without intent routing.
	MatchedRoute(capability app.CapabilityID, reason string) app.RouteDecision
	// FinishReply streams and stores the reply, then ends the run.
	FinishReply(ctx context.Context, run app.AgentRun, finish ReplyFinish) (FinishedReply, error)
}

// ReplyFinish is how a run that answers directly ends.
type ReplyFinish struct {
	// Label names the path in wrapped errors.
	Label string
	// State is the final run state.
	State string
	Reply string
	// Route is the route the run was bound to; its capability path is the
	// workflow result's.
	Route       app.RouteDecision
	ReturnRoute app.ReturnRoute
	Workflow    app.WorkflowContractRef
	Status      app.WorkflowResultStatus
	// Emit, when set, receives the reply as one text delta.
	Emit func(modelrouter.ModelStreamEvent) error
	// AfterReply runs once the reply is stored, before the run ends.
	AfterReply func(ctx context.Context, message app.Message)
	// AfterMessage runs after the run's message step.
	AfterMessage func(ctx context.Context, run app.AgentRun)
}

// FinishedReply is what FinishReply persisted.
type FinishedReply struct {
	Run            app.AgentRun
	Message        app.Message
	WorkflowResult *app.WorkflowResult
}

// MockControlLine reports a mock-model control line of a test goal, which
// is never part of the request itself.
func MockControlLine(trimmed string) bool {
	return strings.HasPrefix(trimmed, "MOCK_") && (strings.Contains(trimmed, "_RESPONSE:") || strings.HasPrefix(trimmed, "MOCK_GATHER_SCRIPT:"))
}

// SemanticRoutingContent is the owner's text without mock control lines.
func SemanticRoutingContent(content string) string {
	lines := strings.Split(content, "\n")
	out := lines[:0]
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if MockControlLine(trimmed) {
			continue
		}
		out = append(out, line)
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}
