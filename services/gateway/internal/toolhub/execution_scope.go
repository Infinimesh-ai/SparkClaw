package toolhub

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/artifact"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/browserautomation"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/mcddining"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/remindertarget"
)

// ExecutionResources are supplied by the authenticated admission adapter, never
// deserialized from model/client context. Browser is already bound to the admitted
// owner, installation, conversation and task by the host broker.
// The caller owns the workspace and artifact lifetime; the hub owns Browser.
type ExecutionResources struct {
	OwnerID             string
	MCDSelection        *mcddining.Selection
	WorkspaceRoot       string
	Artifacts           artifact.Store
	Browser             browserautomation.Adapter
	MaxDuration         time.Duration
	MaxObservationBytes int
	// TextOnly is a trusted admission restriction. It removes every tool from
	// exposure and rejects invocation, including dynamic/provider tools.
	TextOnly bool
	// AllowedTools is an exact trusted admission allowlist. Nil preserves the
	// existing non-ISCP scope; a non-nil empty list permits no tools.
	AllowedTools []string
	// AuthorizeTool rechecks current authority immediately before dispatch,
	// including calls resumed after an approval. It must not come from the model.
	AuthorizeTool func(context.Context, string) error
	// MaterializeConversationFile is trusted execution-owned, read-only access.
	MaterializeConversationFile func(context.Context, string) error
	// Workspace accounting is trusted admission state, keyed by output path.
	ReserveWorkspaceBytes func(string, int) error
	ReleaseWorkspaceBytes func(string)
}

type executionResource string

const (
	resourceWorkbenchMemory    executionResource = "workbench memory repository"
	resourceSandboxWorkspace   executionResource = "sandbox workspace binding"
	resourceAcquisitionBrowser executionResource = "authorized acquisition browser"
	resourceExternalLedger     executionResource = "external connector retention ledger"
	resourceToolExecution      executionResource = "tool execution unavailable in the text-only profile"
	resourceToolPermission     executionResource = "tool permission unavailable in this execution"
)

// WithExecutionScope derives a content-isolated hub from the active services.
// Providers and registry remain service-owned. Content-bearing caches, document
// enrichers, browser windows, repositories and artifacts are execution-owned.
func (h *ToolHub) WithExecutionScope(st Repository, resources ExecutionResources) (*ToolHub, error) {
	if h == nil || st == nil || resources.Artifacts == nil || strings.TrimSpace(resources.OwnerID) == "" || !filepath.IsAbs(resources.WorkspaceRoot) {
		return nil, errors.New("execution scope requires owner, repository, artifacts and an absolute workspace")
	}
	resources.WorkspaceRoot = filepath.Clean(resources.WorkspaceRoot)
	resources.AllowedTools = slices.Clone(resources.AllowedTools)
	scoped := *h
	scoped.store = st
	scoped.resources = &resources
	scoped.cfg.Workspaces.DefaultRoot = resources.WorkspaceRoot
	scoped.cfg.Workspaces.Allowlist = []string{resources.WorkspaceRoot}
	scoped.cfg.Memory.Enabled = false
	scoped.cfg.Storage.TraceDir = ""
	scoped.cfg.Storage.LogDir = ""
	if resources.MaxDuration > 0 {
		scoped.cfg.Runtime.RunMaxDurationSeconds = int(resources.MaxDuration / time.Second)
	}
	if resources.MaxObservationBytes > 0 {
		if current := scoped.cfg.Runtime.RunMaxObservationBytes; current <= 0 || resources.MaxObservationBytes < current {
			scoped.cfg.Runtime.RunMaxObservationBytes = resources.MaxObservationBytes
		}
		if scoped.cfg.Runtime.RunObservationCompactionBytes >= scoped.cfg.Runtime.RunMaxObservationBytes {
			scoped.cfg.Runtime.RunObservationCompactionBytes = 0
		}
	}
	scoped.artifacts = resources.Artifacts
	scoped.reminders = remindertarget.NewResolver(st)
	scoped.browser = resources.Browser
	scoped.managedBrowserWindows = scoped.newManagedWindows()
	scoped.lifecycle = &toolHubLifecycle{}
	scoped.ownsProviders = false
	scoped.documents = h.documents.ForScope(&scoped)
	// These services have no admitted durable repository/browser binding in this
	// scope. The registry's resource requirement keeps them out of exposure and
	// rejects explicit invocation rather than returning an empty/ephemeral result.
	scoped.aiChatExporter = nil
	scoped.connectorGate = nil
	return &scoped, nil
}

func (h *ToolHub) unavailableResource(name string) executionResource {
	if h.resources == nil {
		return ""
	}
	if registration, static := toolRegistry[name]; static && registration.available != nil && !registration.available(h) {
		return resourceToolPermission
	}
	if h.resources.TextOnly {
		return resourceToolExecution
	}
	if h.resources.AllowedTools != nil && !slices.Contains(h.resources.AllowedTools, name) {
		return resourceToolPermission
	}
	if _, dynamic := h.registry.origins[name]; dynamic {
		return resourceExternalLedger
	}
	return toolRegistry[name].resource
}

func (h *ToolHub) requireResource(name string) error {
	h.registry.mu.RLock()
	resource := h.unavailableResource(name)
	h.registry.mu.RUnlock()
	if resource == "" {
		return nil
	}
	return &app.CodedToolError{Code: app.ToolErrorResourceUnavailable, Err: fmt.Errorf("tool %q requires %s", name, resource)}
}

// ToolResourceAvailable reports whether the hub's execution scope can run a
// tool: its resource is bound and the scope permits it.
func (h *ToolHub) ToolResourceAvailable(name string) bool {
	return h.requireResource(name) == nil
}

func (h *ToolHub) validateExecutionSession(ctx context.Context, sessionID string) error {
	if h.resources == nil {
		return nil
	}
	session, found, err := h.store.GetSession(ctx, sessionID)
	if err != nil {
		return err
	}
	if !found || session.OwnerID != h.resources.OwnerID || filepath.Clean(session.WorkspaceRoot) != h.resources.WorkspaceRoot {
		return errors.New("session does not belong to the admitted execution resources")
	}
	return nil
}

// ReserveWorkspaceBytes admits an output before its contents are written. Host
// workbenches have their own storage lifetime and need no ephemeral reservation.
func (h *ToolHub) ReserveWorkspaceBytes(path string, size int) error {
	if h != nil && h.resources != nil && h.resources.ReserveWorkspaceBytes != nil {
		return h.resources.ReserveWorkspaceBytes(path, size)
	}
	return nil
}
func (h *ToolHub) ReleaseWorkspaceBytes(path string) {
	if h != nil && h.resources != nil && h.resources.ReleaseWorkspaceBytes != nil {
		h.resources.ReleaseWorkspaceBytes(path)
	}
}

func (h *ToolHub) ExecutionTextOnly() bool { return h.resources != nil && h.resources.TextOnly }

// WithBrowser returns a view of the hub whose browser tools drive adapter,
// for example a desktop's built-in browser reached over the link layer.
// Everything else (repository, workspace, connectors, memory) is the
// resident hub's.
// WithMCDSelection returns a hub whose McDonald's tools use selection, the
// ordering resources a run's device is authorized for; the rest of the hub
// is shared. The caller closes selection when the run ends.
func (h *ToolHub) WithMCDSelection(selection *mcddining.Selection) *ToolHub {
	if h == nil || selection == nil {
		return h
	}
	scoped := *h
	scoped.mcd = selection
	scoped.ownsProviders = false
	return &scoped
}

func (h *ToolHub) mcdSelection() *mcddining.Selection {
	if h.resources != nil && h.resources.MCDSelection != nil {
		return h.resources.MCDSelection
	}
	return h.mcd
}

func (h *ToolHub) WithBrowser(adapter browserautomation.Adapter) *ToolHub {
	if h == nil || adapter == nil {
		return h
	}
	scoped := *h
	scoped.browser = adapter
	scoped.managedBrowserWindows = scoped.newManagedWindows()
	scoped.ownsProviders = false
	return &scoped
}
