package mcpintegration

import (
	"context"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/mcpclient"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub"
)

// Profile is the server-specific part of one configured MCP server. The
// Manager owns the discovery loop, refresh serialization, ToolHub publication
// and status; a profile owns how to reach the server (endpoint and auth), what
// it accepts from the server, and how discovered tools become ToolHub tools.
type Profile interface {
	// Source is the ToolHub dynamic source that owns this server's tools.
	Source() string
	// Lifecycle describes the server's discovery cadence and failure policy.
	Lifecycle() Lifecycle
	// Describe returns the static status fields of the server.
	Describe() Status
	// Discover connects with the profile's current credentials and lists the
	// server's tools. It must not publish anything.
	Discover(context.Context) (Discovery, error)
	// Registrations adapts an accepted discovery to ToolHub tools.
	Registrations(Discovery) ([]toolhub.DynamicToolRegistration, error)
	// Published runs after the registrations were published to ToolHub.
	Published(Discovery, []toolhub.DynamicToolRegistration)
	// Cleared runs after the server's tools were removed from ToolHub.
	Cleared()
}

// Lifecycle is the per-profile policy the shared discovery loop applies.
type Lifecycle struct {
	// Interval is the periodic discovery cadence.
	Interval time.Duration
	// RefreshOnStart refreshes once as soon as Run starts.
	RefreshOnStart bool
	// Ready gates periodic refreshes; nil means always ready.
	Ready func() bool
	// WaitForRunning makes a periodic refresh wait behind a refresh that is
	// already running instead of skipping that tick.
	WaitForRunning bool
	// ClearOnFailure removes the last published tools when a refresh fails;
	// otherwise the last good tools stay registered.
	ClearOnFailure bool
	// LogFailures logs failed periodic refreshes.
	LogFailures bool
	// Unlisted servers are managed by a dedicated controller: they are
	// omitted from ListStatus and cannot be refreshed or called by name
	// through the generic MCP endpoints.
	Unlisted bool
}

// Discovery is one listing of a server, carried from Discover to
// Registrations and Published.
type Discovery struct {
	Client     *mcpclient.Client
	Initialize mcpclient.InitializeResult
	Tools      []mcpclient.DiscoveredTool
	// State is profile-owned data derived during discovery.
	State any
}

// DiscoveryError carries the status classification of a failed discovery.
// The Manager reports State/Code/Action and returns Err to the caller.
type DiscoveryError struct {
	State  string
	Code   string
	Action string
	Err    error
}

func (e *DiscoveryError) Error() string { return e.Err.Error() }

func (e *DiscoveryError) Unwrap() error { return e.Err }
