package toolhub

import (
	"context"
	"fmt"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/browserautomation"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/infinimeshinfo"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/mcddining"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/medicine"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/messagecontrol"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/modelcapacity"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/modelrouter"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/remindertarget"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub/browser"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub/core"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub/documents"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub/documents/pptxvisual"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub/mail"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub/mcd"
	toolmedicine "github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub/medicine"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub/schedule"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub/weather"
)

// domainRegistrars is the one place the hub is wired to its domain packages.
// Each domain declares its tools through an explicit Register(core.Registrar);
// core and the domain packages never import toolhub.
var domainRegistrars = []func(core.Registrar){
	weather.Register,
	browser.Register,
	mcd.Register,
	toolmedicine.Register,
	documents.Register,
	schedule.Register,
	mail.Register,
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
		var available func(*ToolHub) bool
		if hostAvailable := tool.Registration.Available; hostAvailable != nil {
			available = func(h *ToolHub) bool { return hostAvailable(h) }
		}
		registry[name] = toolRegistration{
			resource:  executionResource(tool.Registration.Resource),
			available: available,
			enabled:   tool.Registration.Enabled,
			run: func(h *ToolHub, ctx context.Context, name string, args map[string]any, sessionID, runID string) (Result, error) {
				return run(h, ctx, name, args, sessionID, runID)
			},
			capabilities: tool.Registration.Capabilities,
			directory:    tool.Registration.Directory,
		}
	}
	return registry
}

// WithEmailSender, WithEmailReader and WithEmailLister wire the mail
// backends; MailSender, MailReader and MailLister serve them (mail.Host).
func (h *ToolHub) WithEmailSender(sender mail.Sender) *ToolHub { h.emailSender = sender; return h }
func (h *ToolHub) WithEmailReader(reader mail.Reader) *ToolHub { h.emailReader = reader; return h }
func (h *ToolHub) WithEmailLister(lister mail.Lister) *ToolHub { h.emailLister = lister; return h }
func (h *ToolHub) MailSender() mail.Sender                     { return h.emailSender }
func (h *ToolHub) MailReader() mail.Reader                     { return h.emailReader }
func (h *ToolHub) MailLister() mail.Lister                     { return h.emailLister }

// Repository is the hub's store (core.Host).
func (h *ToolHub) Repository() Repository {
	return h.store
}

// LookupWeather runs one dedicated Info weather request (weather.Host).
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

// BrowserAutomation is the managed browser adapter (browser.Host).
func (h *ToolHub) BrowserAutomation() browserautomation.Adapter {
	return h.browser
}

// newManagedWindows builds the hub's managed browser windows on the adapter
// the hub holds when a window is opened or released.
func (h *ToolHub) newManagedWindows() *browser.ManagedWindows {
	return browser.NewManagedWindows(h.cfg.Tools.BrowserAutomation.Enabled, func() browserautomation.Adapter { return h.browser })
}

// ManagedBrowserWindows are the visible windows the gateway opens for an
// owner outside a run.
func (h *ToolHub) ManagedBrowserWindows() *browser.ManagedWindows {
	return h.managedBrowserWindows
}

// RecordAudit records one audit event (core.Host).
func (h *ToolHub) RecordAudit(ctx context.Context, event app.AuditEvent) {
	h.addAudit(ctx, event)
}

// RunNodeAdapter runs one embedded Node adapter script (core.Host).
func (h *ToolHub) RunNodeAdapter(ctx context.Context, script string, request map[string]any) (map[string]any, error) {
	return documents.RunNodeAdapter(ctx, script, request)
}

// InspectImage runs images.inspect (core.Host).
func (h *ToolHub) InspectImage(ctx context.Context, args map[string]any, sessionID, runID string) (Result, error) {
	return h.imageInspect(ctx, args, sessionID, runID)
}

// The hub is the Host of every domain, including the domain-specific holders.
var (
	_ core.Host         = (*ToolHub)(nil)
	_ browser.Host      = (*ToolHub)(nil)
	_ weather.Host      = (*ToolHub)(nil)
	_ documents.Host    = (*ToolHub)(nil)
	_ schedule.Host     = (*ToolHub)(nil)
	_ mcd.Host          = (*ToolHub)(nil)
	_ toolmedicine.Host = (*ToolHub)(nil)
)

// MCDSelection is the run's McDonald's ordering resource (mcd.Host).
func (h *ToolHub) MCDSelection() *mcddining.Selection {
	return h.mcdSelection()
}

// WithMedicineRepository backs the medicine service with repo; the service
// remains backend-owned when an execution receives an ephemeral store.
func (h *ToolHub) WithMedicineRepository(repo medicine.Repository) *ToolHub {
	h.medicine = medicine.New(repo)
	return h
}

// MedicineService is the backend-owned medicine box service (toolmedicine.Host).
func (h *ToolHub) MedicineService() *medicine.Service {
	return h.medicine
}

// OwnerIDForSession is the owner of a session (core.Host).
func (h *ToolHub) OwnerIDForSession(ctx context.Context, sessionID string) (string, error) {
	return h.ownerIDForSession(ctx, sessionID)
}

// RecordedFastChat calls the Fast lane for a tool-owned model operation and
// records the call against the run (core.Host).
func (h *ToolHub) RecordedFastChat(ctx context.Context, session, run string, op modelcapacity.Operation, system, user string, opts modelrouter.ChatOptions) (modelrouter.ChatResult, error) {
	started := time.Now().UTC()
	chat, err := h.models.ChatWithProfileOptions(ctx, op, "fast", system, user, opts)
	return h.recordFastChat(ctx, session, run, op, chat, err, started)
}

// RecordedFastImageChat calls the Fast lane with one image for a tool-owned
// model operation and records the call against the run (core.Host).
func (h *ToolHub) RecordedFastImageChat(ctx context.Context, session, run string, op modelcapacity.Operation, system, user string, image modelrouter.ImageInput, opts modelrouter.ChatOptions) (modelrouter.ChatResult, error) {
	started := time.Now().UTC()
	chat, err := h.models.ChatWithImageOptions(ctx, op, "fast", system, user, image, opts)
	return h.recordFastChat(ctx, session, run, op, chat, err, started)
}

func (h *ToolHub) recordFastChat(ctx context.Context, session, run string, op modelcapacity.Operation, chat modelrouter.ChatResult, err error, started time.Time) (modelrouter.ChatResult, error) {
	completed := time.Now().UTC()
	record := app.ModelCall{ID: app.NewID("mcall"), SessionID: session, RunID: run, Operation: string(op), Lane: chat.Lane, Profile: chat.Profile, Model: chat.Model, Mock: chat.Mock, Status: app.ModelCallStatusCompleted, PromptTokens: chat.PromptTokens, ResponseTokens: chat.ResponseTokens, TotalTokens: chat.TotalTokens, LatencyMS: completed.Sub(started).Milliseconds(), StartedAt: started, CompletedAt: &completed}
	if chat.CaptureID != "" {
		record.ID = chat.CaptureID
	}
	if err != nil {
		record.Status = app.ModelCallStatusFailed
		record.Error = err.Error()
	}
	if _, saveErr := h.store.SaveModelCall(context.WithoutCancel(ctx), record); saveErr != nil {
		return chat, saveErr
	}
	return chat, err
}

// WebSearch runs web.search (core.Host).
func (h *ToolHub) WebSearch(ctx context.Context, args map[string]any, sessionID, runID string) (Result, error) {
	return h.webSearchTool(ctx, args, sessionID, runID)
}

// documentHost is h as a documents.Host: nil on a nil hub, so the document
// code's unavailable-hub checks see it.
func (h *ToolHub) documentHost() documents.Host {
	if h == nil {
		return nil
	}
	return h
}

// Documents is the hub's document service (documents.Host).
func (h *ToolHub) Documents() *documents.Service {
	return h.documents
}

// Models is the hub's model router (documents.Host).
func (h *ToolHub) Models() modelrouter.Router {
	return h.models
}

// ResolveReadPath resolves a readable workspace path (documents.Host).
func (h *ToolHub) ResolveReadPath(ctx context.Context, path string) (string, error) {
	return h.resolveReadPath(ctx, path)
}

// ResolvePath resolves a writable workspace path (documents.Host).
func (h *ToolHub) ResolvePath(path string) (string, error) {
	return h.resolvePath(path)
}

// ForSession is the hub scoped to a session's workspace (documents.Host).
func (h *ToolHub) ForSession(ctx context.Context, sessionID string) (documents.Host, error) {
	scoped, err := h.forSession(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	return scoped, nil
}

// WithPPTXVisualQA replaces the PPTX visual QA runner of the hub's document
// service.
func (h *ToolHub) WithPPTXVisualQA(runner pptxvisual.PPTXVisualQARunner) *ToolHub {
	h.documents.SetPPTXVisualQA(runner)
	return h
}

// ScheduleRegistry builds the schedule registry with the connector-gated
// endpoint registry so schedule admission honors the owner's opt-out; with no
// gate wired, third-party return routes fail closed (schedule.Host).
func (h *ToolHub) ScheduleRegistry() *messagecontrol.ScheduleRegistry {
	endpoints := messagecontrol.NewEndpointRegistry(h.store)
	if h.connectorGate != nil {
		endpoints.WithChannelEnabled(h.connectorGate)
	}
	return messagecontrol.NewScheduleRegistry(h.store).WithEndpoints(endpoints)
}

// ReminderTargets resolves external reminder targets (schedule.Host).
func (h *ToolHub) ReminderTargets() *remindertarget.Resolver {
	return h.reminders
}

// SessionVisibleToOwner reports whether a session belongs to an owner (schedule.Host).
func (h *ToolHub) SessionVisibleToOwner(ctx context.Context, sessionID, ownerID string) (bool, error) {
	return h.sessionVisibleToOwner(ctx, sessionID, ownerID)
}
