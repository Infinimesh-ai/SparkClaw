package core

import (
	"context"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/artifact"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/config"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/modelcapacity"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/modelrouter"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
)

// Repository is the store surface the tool hub runs against.
type Repository interface {
	store.SessionRepository
	store.RunRepository
	store.ApprovalRepository
	store.AuditRepository
	store.ArtifactMetadataRepository
	store.MemoryRepository
	store.ScheduleRepository
	store.ConnectorRepository
	store.ExternalChatRepository
	store.MCPRepository
}

// Result is the output of one tool execution.
type Result struct {
	Output        any
	ArchiveOutput any
}

// Host is what a domain tool runs against: the (possibly session-scoped) hub.
type Host interface {
	// Config is the gateway configuration the hub was built with.
	Config() config.Config
	// Repository is the hub's store; nil when the hub has none.
	Repository() Repository
	// ArtifactStore is the artifact object store; nil when none is wired.
	ArtifactStore() artifact.Store
	// RecordAudit records one audit event; a store failure is logged, not returned.
	RecordAudit(ctx context.Context, event app.AuditEvent)
	// RunNodeAdapter runs one embedded Node adapter script on a JSON request.
	RunNodeAdapter(ctx context.Context, script string, request map[string]any) (map[string]any, error)
	// InspectImage runs images.inspect on one workspace image.
	InspectImage(ctx context.Context, args map[string]any, sessionID, runID string) (Result, error)
	// OwnerIDForSession is the owner of a session.
	OwnerIDForSession(ctx context.Context, sessionID string) (string, error)
	// RecordedFastChat calls the Fast lane for a tool-owned model operation
	// and records the model call against the run.
	RecordedFastChat(ctx context.Context, sessionID, runID string, op modelcapacity.Operation, system, user string, opts modelrouter.ChatOptions) (modelrouter.ChatResult, error)
	// RecordedFastImageChat is RecordedFastChat with one image.
	RecordedFastImageChat(ctx context.Context, sessionID, runID string, op modelcapacity.Operation, system, user string, image modelrouter.ImageInput, opts modelrouter.ChatOptions) (modelrouter.ChatResult, error)
	// WebSearch runs web.search under the hub's Info credential generation.
	WebSearch(ctx context.Context, args map[string]any, sessionID, runID string) (Result, error)
}

// Executor runs one tool against a Host.
type Executor func(host Host, ctx context.Context, name string, args map[string]any, sessionID, runID string) (Result, error)

// Registration declares how a tool is executed and when it is available. Its
// risk, approval, grant, operator controls and outcome adapter come from the
// tool's toolspec.Spec.
type Registration struct {
	// Resource names the execution-scope resource the tool needs. An
	// execution scope refuses a tool with a resource; empty means none.
	Resource string
	// Enabled gates the tool on config; nil means always available.
	Enabled func(cfg config.Config) bool
	// Available reports whether the Host holds the backend the tool needs;
	// nil means always available.
	Available    func(host Host) bool
	Run          Executor
	Capabilities []app.CapabilityDescriptor
	Directory    app.ToolDirectoryMetadata
}

// Tool is one domain tool: its definition and its registration.
type Tool struct {
	Definition   app.ToolDefinition
	Registration Registration
}

// Registrar collects the tools a domain declares.
type Registrar interface {
	Register(tool Tool)
}

// WorkflowRegistration fills the capability and directory metadata of a Workflow-bound tool.
func WorkflowRegistration(base Registration, capability string, qualifiers map[string]string, summary, whenToUse, whenNotToUse string, effects ...app.ToolEffect) Registration {
	base.Capabilities = []app.CapabilityDescriptor{{Name: capability, Qualifiers: qualifiers}}
	base.Directory = app.ToolDirectoryMetadata{
		Summary: summary, WhenToUse: whenToUse, WhenNotToUse: whenNotToUse, Effects: effects,
	}
	return base
}

// CtxArgsSessionRun lifts a handler that needs the context, arguments,
// session and run into an Executor.
func CtxArgsSessionRun(fn func(Host, context.Context, map[string]any, string, string) (Result, error)) Executor {
	return func(host Host, ctx context.Context, _ string, args map[string]any, sessionID, runID string) (Result, error) {
		return fn(host, ctx, args, sessionID, runID)
	}
}
