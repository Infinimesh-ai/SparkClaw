package agent

import (
	"context"
	"errors"
	"testing"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/capability"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/modelcapacity"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/modelrouter"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/policy"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/semanticrouting"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub"
)

func mustRouteIntent(t *testing.T, runtime Runtime, content string) app.RouteDecision {
	t.Helper()
	return mustRouteIntentOutput(t, runtime, "", content, nil, app.MessageSourceWeb).Route
}

func (runtime Runtime) runWorkflow(ctx context.Context, sessionID string, run app.AgentRun, content string, profile workflowprofile.Profile, stageContext workflowprofile.StageContext, visibleTools []app.ToolDefinition) workflowprofile.StageResult {
	return runtime.runWorkflowWithSeed(ctx, sessionID, run, content, profile, stageContext, visibleTools, nil, nil, agentContextSnapshot{})
}

func mustRouteIntentWithResources(t *testing.T, runtime Runtime, sessionID, content string, resources []app.MessagePart, sourceKind app.MessageSourceKind) app.RouteDecision {
	t.Helper()
	return mustRouteIntentOutput(t, runtime, sessionID, content, resources, sourceKind).Route
}

func mustRouteIntentOutput(t *testing.T, runtime Runtime, sessionID, content string, resources []app.MessagePart, sourceKind app.MessageSourceKind) IntentRoutingOutput {
	t.Helper()
	cfg := agentTestConfig()
	if runtime.store == nil {
		runtime.store = store.NewMemoryStore()
	}
	if runtime.tools == nil {
		toolRepository, ok := runtime.store.(toolhub.Repository)
		if !ok {
			t.Fatal("agent test repository does not provide ToolHub contracts")
		}
		runtime.tools = toolhub.New(cfg, toolRepository)
	}
	if runtime.capabilities.Revision() == "" {
		runtime.capabilities = capability.MustDefaultCatalog()
	}
	if len(runtime.profiles.byID) == 0 {
		runtime.profiles = defaultWorkflowProfileRegistry()
	}
	runtime.models = modelrouter.New(cfg)
	if runtime.semanticRouter == nil {
		graph, err := runtime.profiles.SemanticGraph(runtime.capabilities)
		if err != nil {
			t.Fatal(err)
		}
		runtime.semanticRouter = newSemanticIntentRouter(runtime.capabilities.Revision(), graph)
	}
	output, err := runtime.routeIntentWithRequest(t.Context(), sessionID, app.NewID("run_route_test"), content, resources, nil, sourceKind)
	if err != nil {
		t.Fatal(err)
	}
	return output
}

func (runtime Runtime) routeIntentForTest(sessionID, runID, content string, _ agentContextSnapshot) (app.RouteDecision, error) {
	output, err := runtime.routeIntentOutputForTest(sessionID, runID, content)
	return output.Route, err
}

func (runtime Runtime) routeIntentOutputForTest(sessionID, runID, content string) (IntentRoutingOutput, error) {
	cfg := agentTestConfig()
	if runtime.store == nil {
		runtime.store = store.NewMemoryStore()
	}
	if runtime.tools == nil {
		toolRepository, ok := runtime.store.(toolhub.Repository)
		if !ok {
			return IntentRoutingOutput{}, errors.New("agent test repository does not provide ToolHub contracts")
		}
		runtime.tools = toolhub.New(cfg, toolRepository)
	}
	if runtime.capabilities.Revision() == "" {
		runtime.capabilities = capability.MustDefaultCatalog()
	}
	if len(runtime.profiles.byID) == 0 {
		runtime.profiles = defaultWorkflowProfileRegistry()
	}
	runtime.models = modelrouter.New(cfg)
	if runtime.semanticRouter == nil {
		graph, err := runtime.profiles.SemanticGraph(runtime.capabilities)
		if err != nil {
			return IntentRoutingOutput{}, err
		}
		runtime.semanticRouter = newSemanticIntentRouter(runtime.capabilities.Revision(), graph)
	}
	return runtime.routeIntentWithRequest(context.Background(), sessionID, runID, content, nil, nil, app.MessageSourceWeb)
}

func TestRuntimeStartupCallsNoModel(t *testing.T) {
	cfg := agentTestConfig()
	cfg.Model.Mock = false
	st := store.NewMemoryStore()
	hub := toolhub.New(cfg, st)
	defer hub.Close()
	runtime, err := NewRuntimeWithContext(t.Context(), st, hub, policy.New(cfg), modelrouter.New(cfg), nil)
	if err != nil || runtime.semanticRouter == nil {
		t.Fatalf("runtime startup = %v", err)
	}
	if calls := testListModelCalls(st, "", ""); len(calls) != 0 {
		t.Fatalf("startup called models: %#v", calls)
	}
}

// mustTreeRoutingPromptAdmission assembles the Tree routing prompt the way
// routeIntentWithHistory does for one owner turn: bounded history acquisition,
// current-owner exclusion, governed document resolution, then capacity
// admission of the complete request.
func mustTreeRoutingPromptAdmission(t testing.TB, runtime Runtime, sessionID, runID, content string, resources []app.MessagePart) contextAdmission {
	t.Helper()
	history, err := runtime.routingInvocationHistory(t.Context(), sessionID, runID)
	if err != nil {
		t.Fatalf("acquire routing history: %v", err)
	}
	history.Selected.Messages = withoutCurrentOwnerMessage(history.Selected.Messages, content)
	documents, err := runtime.resolveDocumentContextWithHistory(t.Context(), sessionID, content, resources, history)
	if err != nil {
		t.Fatalf("resolve document context: %v", err)
	}
	return mustAdmitTreePrompt(t, runtime, content, newTreeRoutingPromptContext(resources, history.Selected, documents))
}

func mustAdmitTreePrompt(t testing.TB, runtime Runtime, question string, treeContext treeRoutingPromptContext) contextAdmission {
	t.Helper()
	admission, err := runtime.admitTreePrompt(t.Context(), modelcapacity.OperationIntentDecision,
		"Decide the candidate.", question, app.MessageSourceWeb,
		`[{"candidate_id":"conversation.answer#answer"}]`, treeContext, modelrouter.ChatOptions{},
	)
	if err != nil {
		t.Fatalf("admit Tree routing prompt: %v", err)
	}
	return admission
}

// routingExampleText is one positive example or hard negative a candidate
// shows the routing model.
type routingExampleText struct {
	CandidateID string
	Text        string
	Negative    bool
}

func routingExampleTexts(graph *semanticrouting.Graph) []routingExampleText {
	out := make([]routingExampleText, 0)
	for _, candidate := range graph.Candidates() {
		for _, text := range candidate.EmbedTexts {
			out = append(out, routingExampleText{CandidateID: candidate.ID, Text: text})
		}
		for _, text := range candidate.HardNegatives {
			out = append(out, routingExampleText{CandidateID: candidate.ID, Text: text, Negative: true})
		}
	}
	return out
}
