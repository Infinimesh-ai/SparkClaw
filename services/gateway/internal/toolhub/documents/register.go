package documents

import (
	"context"
	"errors"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/modelrouter"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub/core"
)

// Host is the (possibly session-scoped) hub a document tool and the document
// service run against.
type Host interface {
	core.Host
	// Documents is the hub's document service.
	Documents() *Service
	// Models is the hub's model router.
	Models() modelrouter.Router
	// ResolveReadPath resolves a readable workspace path, materializing a
	// conversation file first; SparkClaw control files are refused.
	ResolveReadPath(ctx context.Context, path string) (string, error)
	// ResolvePath resolves a writable workspace path.
	ResolvePath(path string) (string, error)
	// ResolveOutputPath resolves a new output path that cannot escape the
	// workspace or target SparkClaw control files.
	ResolveOutputPath(path string) (string, error)
	// Validate checks a tool call's arguments against the tool's schema.
	Validate(name string, args map[string]any) error
	// ForSession is the hub scoped to a session's workspace.
	ForSession(ctx context.Context, sessionID string) (Host, error)
}

// hub is the Host a document tool runs against.
type hub struct{ Host }

func hubOf(host core.Host) hub {
	return hub{host.(Host)}
}

func hubRun(fn func(hub, context.Context, map[string]any, string, string) (Result, error)) core.Executor {
	return func(host core.Host, ctx context.Context, _ string, args map[string]any, sessionID, runID string) (Result, error) {
		return fn(hubOf(host), ctx, args, sessionID, runID)
	}
}

func (h hub) forSession(ctx context.Context, sessionID string) (hub, error) {
	scoped, err := h.ForSession(ctx, sessionID)
	if err != nil {
		return hub{}, err
	}
	if scoped == nil {
		return hub{}, errors.New("document host is unavailable")
	}
	return hub{scoped}, nil
}

// Register declares the document tools with the hub.
func Register(registrar core.Registrar) {
	for _, provider := range documentToolProviders() {
		registrar.Register(core.Tool{Definition: provider.Definition, Registration: provider.Registration})
	}
}

// WrapToolError wraps an early failure of toolName (before its operation is
// parsed) with the error wrapper its format operation registered, if any.
func WrapToolError(ctx context.Context, toolName string, err error) error {
	if wrapper := toolhubDocumentProviderRegistry().errorWrapperForTool(toolName); wrapper != nil {
		return wrapper(ctx, err)
	}
	return err
}

// ReadRegistration is the registration of a tool serving the document read
// capability for formats.
func ReadRegistration(run core.Executor, formats []string, summary string) core.Registration {
	registration := core.WorkflowRegistration(
		core.Registration{Run: run}, app.ToolCapabilityDocumentRead,
		map[string]string{app.CapabilityQualifierFormat: formats[0]},
		summary, "Use only for the preflighted exact path and detected format in a document read stage; the adapter performs the complete format-specific read and returns bounded evidence.", "Do not use for search or mutation. A document too large to read whole returns its outline and requires the retrieval stage.", app.ToolEffectWorkspaceRead,
	)
	registration.Capabilities = registration.Capabilities[:0]
	for _, format := range formats {
		registration.Capabilities = append(registration.Capabilities, app.CapabilityDescriptor{
			Name: app.ToolCapabilityDocumentRead, Qualifiers: map[string]string{app.CapabilityQualifierFormat: format},
		})
	}
	return registration
}

func editRegistration(run core.Executor, format, operation, summary string) core.Registration {
	registration := core.WorkflowRegistration(
		core.Registration{Run: run}, app.ToolCapabilityDocumentEdit,
		map[string]string{app.CapabilityQualifierFormat: format, app.CapabilityQualifierOperation: operation},
		summary, "Use only for the preflighted format, operation, input path, and output copy; the adapter runs read, structure, locate, constrain, and apply in order.", "Do not use for another format, read-only work, or an unlocated target.", app.ToolEffectWorkspaceWrite,
	)
	registration.Directory.OutputKinds = []app.OutputKind{app.OutputKindFile}
	return registration
}
