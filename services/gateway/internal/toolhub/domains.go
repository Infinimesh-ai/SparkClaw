package toolhub

import (
	"context"
	"fmt"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/browserautomation"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/infinimeshinfo"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub/browser"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub/core"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub/weather"
)

// domainRegistrars is the one place the hub is wired to its domain packages.
// Each domain declares its tools through an explicit Register(core.Registrar);
// core and the domain packages never import toolhub.
var domainRegistrars = []func(core.Registrar){
	weather.Register,
	browser.Register,
}

// domainTools are the tools the domain packages declared, in registration
// order. They join defaultDefinitions and toolRegistry exactly like the tools
// toolhub still declares itself.
var domainTools = func() []core.Tool {
	var set domainToolSet
	for _, register := range domainRegistrars {
		register(&set)
	}
	return set.tools
}()

type domainToolSet struct {
	tools []core.Tool
	names map[string]struct{}
}

func (s *domainToolSet) Register(tool core.Tool) {
	name := tool.Definition.Name
	if name == "" || tool.Registration.Run == nil {
		panic(fmt.Sprintf("toolhub: domain tool %q is incomplete", name))
	}
	if _, duplicate := s.names[name]; duplicate {
		panic(fmt.Sprintf("toolhub: domain tool %q is registered twice", name))
	}
	if s.names == nil {
		s.names = map[string]struct{}{}
	}
	s.names[name] = struct{}{}
	s.tools = append(s.tools, tool)
}

func domainToolDefinitions() []app.ToolDefinition {
	definitions := make([]app.ToolDefinition, 0, len(domainTools))
	for _, tool := range domainTools {
		definitions = append(definitions, tool.Definition)
	}
	return definitions
}

// withDomainRegistrations adds every domain tool to the static registry. A
// domain cannot shadow a tool toolhub declares.
func withDomainRegistrations(registry map[string]toolRegistration) map[string]toolRegistration {
	for _, tool := range domainTools {
		name := tool.Definition.Name
		if _, exists := registry[name]; exists {
			panic(fmt.Sprintf("toolhub: domain tool %q shadows a static tool", name))
		}
		run := tool.Registration.Run
		registry[name] = toolRegistration{
			enabled: tool.Registration.Enabled,
			run: func(h *ToolHub, ctx context.Context, name string, args map[string]any, sessionID, runID string) (Result, error) {
				return run(h, ctx, name, args, sessionID, runID)
			},
			capabilities: tool.Registration.Capabilities,
			directory:    tool.Registration.Directory,
		}
	}
	return registry
}

// Repository is the hub's store (core.Host).
func (h *ToolHub) Repository() Repository {
	return h.store
}

// LookupWeather runs one dedicated Info weather request (core.Host).
func (h *ToolHub) LookupWeather(ctx context.Context, runID string, request infinimeshinfo.WeatherRequest) (infinimeshinfo.WeatherResponse, error) {
	call, err := h.beginInfoCall(ctx, runID, false)
	if err != nil {
		return infinimeshinfo.WeatherResponse{}, err
	}
	defer call.finish()
	response, err := call.weather.Weather(call.ctx, request)
	if err != nil {
		return infinimeshinfo.WeatherResponse{}, mapInfoCallError(call.ctx, err)
	}
	return response, nil
}

// BrowserAutomation is the managed browser adapter (core.Host).
func (h *ToolHub) BrowserAutomation() browserautomation.Adapter {
	return h.browser
}

// RecordAudit records one audit event (core.Host).
func (h *ToolHub) RecordAudit(ctx context.Context, event app.AuditEvent) {
	h.addAudit(ctx, event)
}

// RunNodeAdapter runs one embedded Node adapter script (core.Host).
func (h *ToolHub) RunNodeAdapter(ctx context.Context, script string, request map[string]any) (map[string]any, error) {
	return runNodeAdapter(ctx, script, request)
}

// InspectImage runs images.inspect (core.Host).
func (h *ToolHub) InspectImage(ctx context.Context, args map[string]any, sessionID, runID string) (Result, error) {
	return h.imageInspect(ctx, args, sessionID, runID)
}

var _ core.Host = (*ToolHub)(nil)
