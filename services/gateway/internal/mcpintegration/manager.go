package mcpintegration

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/config"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/mcpclient"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub"
)

const defaultDiscoveryInterval = 60 * time.Second

var errDiscoveryRunning = errors.New("MCP discovery is already running")

type Status struct {
	Name             string    `json:"name"`
	URL              string    `json:"url"`
	Namespace        string    `json:"namespace"`
	ExpectedServer   string    `json:"expected_server_name,omitempty"`
	CredentialSource string    `json:"credential_source"`
	State            string    `json:"state"`
	ErrorCode        string    `json:"error_code,omitempty"`
	ActionRequired   string    `json:"action_required,omitempty"`
	ToolCount        int       `json:"tool_count"`
	LastAttemptAt    time.Time `json:"last_attempt_at,omitempty"`
	LastConnectedAt  time.Time `json:"last_connected_at,omitempty"`
	// ContractViolations lists the last contract check's diagnostics for
	// profiles with a tool contract: tools it disabled or, when the server
	// was refused, every mismatch.
	ContractViolations []ContractViolation `json:"contract_violations,omitempty"`
}

// Manager runs one discovery loop per configured MCP server and publishes
// each server's tools to ToolHub through one registration path. What is
// specific to a server lives in its Profile.
type Manager struct {
	tools  *toolhub.ToolHub
	http   *http.Client
	mu     sync.RWMutex
	server map[string]*serverRuntime
}

type serverRuntime struct {
	profile   Profile
	lifecycle Lifecycle
	status    Status
	client    *mcpclient.Client
	allowed   map[string]bool
	busy      bool
	idle      chan struct{}
}

// New creates a manager whose servers all use the generic profile. Servers
// with a dedicated profile are added with AddProfile.
func New(configs map[string]config.MCPServerConfig, tools *toolhub.ToolHub, httpClient *http.Client) *Manager {
	if httpClient == nil {
		httpClient = &http.Client{}
	}
	manager := &Manager{tools: tools, http: httpClient, server: map[string]*serverRuntime{}}
	for name, serverConfig := range configs {
		manager.server[name] = newServerRuntime(newGenericProfile(name, serverConfig, httpClient))
	}
	return manager
}

func newServerRuntime(profile Profile) *serverRuntime {
	return &serverRuntime{profile: profile, lifecycle: profile.Lifecycle(), status: profile.Describe()}
}

// AddProfile adds a server with a dedicated profile. It must be called before
// Run. The profile's ToolHub source starts empty.
func (m *Manager) AddProfile(name string, profile Profile) error {
	if m == nil || profile == nil {
		return errors.New("MCP profile requires a manager and a profile")
	}
	if m.tools == nil {
		return errors.New("MCP profile requires a ToolHub")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, exists := m.server[name]; exists {
		return fmt.Errorf("MCP server %q is already configured", name)
	}
	if err := m.tools.ReplaceDynamicTools(profile.Source(), nil); err != nil {
		return err
	}
	m.server[name] = newServerRuntime(profile)
	return nil
}

// Run starts independent discovery loops. A slow or unavailable server never
// blocks another server's cadence or prevents the Gateway from starting.
func (m *Manager) Run(ctx context.Context) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for name, runtime := range m.server {
		go m.runServer(ctx, name, runtime.lifecycle)
	}
}

func (m *Manager) runServer(ctx context.Context, name string, lifecycle Lifecycle) {
	trigger := make(chan struct{}, 1)
	if lifecycle.RefreshOnStart {
		trigger <- struct{}{}
	}
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case <-trigger:
				_, _, _, err := m.refresh(ctx, name, lifecycle.WaitForRunning)
				if err != nil && lifecycle.LogFailures && ctx.Err() == nil && !errors.Is(err, errDiscoveryRunning) {
					slog.Warn("MCP refresh failed", "server", name, "error", err)
				}
			}
		}
	}()
	interval := lifecycle.Interval
	if interval <= 0 {
		interval = defaultDiscoveryInterval
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if lifecycle.Ready != nil && !lifecycle.Ready() {
				continue
			}
			select {
			case trigger <- struct{}{}:
			default:
			}
		}
	}
}

// Refresh rediscovers one listed server now. It returns errDiscoveryRunning
// instead of waiting when a refresh of that server is already running.
func (m *Manager) Refresh(ctx context.Context, name string) (Status, error) {
	if !m.listed(name) {
		return Status{}, fmt.Errorf("MCP server %q is not configured", name)
	}
	status, _, _, err := m.refresh(ctx, name, false)
	return status, err
}

// Sync rediscovers one server, waiting behind a running refresh, and returns
// the published discovery and registrations. Dedicated controllers use it to
// apply credential changes synchronously.
func (m *Manager) Sync(ctx context.Context, name string) (Discovery, []toolhub.DynamicToolRegistration, error) {
	_, discovery, registrations, err := m.refresh(ctx, name, true)
	return discovery, registrations, err
}

// Accept turns a discovery into registrations without publishing them. It is
// the same acceptance step a refresh applies before publication: the
// profile's tool contract is validated first, and a refused server returns
// a *ContractError.
func (m *Manager) Accept(name string, discovery Discovery) ([]toolhub.DynamicToolRegistration, error) {
	m.mu.RLock()
	runtime, ok := m.server[name]
	m.mu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("MCP server %q is not configured", name)
	}
	_, registrations, _, err := accept(name, runtime.profile, discovery)
	return registrations, err
}

// Status reports one server, listed or not.
func (m *Manager) Status(name string) (Status, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	runtime, ok := m.server[name]
	if !ok {
		return Status{}, false
	}
	return runtime.status, true
}

func accept(name string, profile Profile, discovery Discovery) (Discovery, []toolhub.DynamicToolRegistration, []ContractViolation, error) {
	var violations []ContractViolation
	if contracted, ok := profile.(ContractProfile); ok {
		report := ValidateContract(contracted.Contract(), discovery.Tools)
		violations = report.Violations
		if report.Refused() {
			return discovery, nil, violations, &ContractError{Server: name, Violations: violations}
		}
		discovery.Tools = report.Accepted
	}
	registrations, err := profile.Registrations(discovery)
	return discovery, registrations, violations, err
}

func logContractViolations(name string, previous, current []ContractViolation, refused bool) {
	if len(current) == 0 || slices.Equal(previous, current) {
		return
	}
	details := make([]string, 0, len(current))
	for _, violation := range current {
		details = append(details, violation.String())
	}
	slog.Warn("MCP tools do not match the profile contract", "server", name, "refused", refused, "violations", details)
}

// Clear removes one server's published tools, waiting behind a running
// refresh.
func (m *Manager) Clear(name string) error {
	runtime, _, err := m.begin(context.Background(), name, true)
	if err != nil {
		return err
	}
	clearErr := m.tools.ReplaceDynamicTools(runtime.profile.Source(), nil)
	runtime.profile.Cleared()
	status := runtime.profile.Describe()
	m.mu.Lock()
	status.LastAttemptAt = runtime.status.LastAttemptAt
	status.LastConnectedAt = runtime.status.LastConnectedAt
	runtime.client, runtime.allowed, runtime.status = nil, nil, status
	m.endLocked(runtime)
	m.mu.Unlock()
	return clearErr
}

func (m *Manager) begin(ctx context.Context, name string, wait bool) (*serverRuntime, Status, error) {
	for {
		m.mu.Lock()
		runtime, ok := m.server[name]
		if !ok {
			m.mu.Unlock()
			return nil, Status{}, fmt.Errorf("MCP server %q is not configured", name)
		}
		if !runtime.busy {
			runtime.busy = true
			runtime.idle = make(chan struct{})
			runtime.status.LastAttemptAt = time.Now().UTC()
			status := runtime.status
			m.mu.Unlock()
			return runtime, status, nil
		}
		status, idle := runtime.status, runtime.idle
		m.mu.Unlock()
		if !wait {
			return nil, status, errDiscoveryRunning
		}
		if idle == nil {
			idle = make(chan struct{})
			go func(done chan struct{}) {
				time.Sleep(10 * time.Millisecond)
				close(done)
			}(idle)
		}
		select {
		case <-ctx.Done():
			return nil, status, ctx.Err()
		case <-idle:
		}
	}
}

func (m *Manager) endLocked(runtime *serverRuntime) {
	runtime.busy = false
	if runtime.idle != nil {
		close(runtime.idle)
		runtime.idle = nil
	}
}

func (m *Manager) refresh(ctx context.Context, name string, wait bool) (Status, Discovery, []toolhub.DynamicToolRegistration, error) {
	runtime, previous, err := m.begin(ctx, name, wait)
	if err != nil {
		return previous, Discovery{}, nil, err
	}
	profile, lifecycle := runtime.profile, runtime.lifecycle
	status := profile.Describe()
	status.LastAttemptAt = previous.LastAttemptAt

	discovery, err := profile.Discover(ctx)
	var registrations []toolhub.DynamicToolRegistration
	if err != nil {
		var classified *DiscoveryError
		if errors.As(err, &classified) {
			status.State, status.ErrorCode, status.ActionRequired = classified.State, classified.Code, classified.Action
			err = classified.Err
		} else {
			status.State, status.ErrorCode = "error", "discovery_failed"
		}
	} else {
		var violations []ContractViolation
		discovery, registrations, violations, err = accept(name, profile, discovery)
		status.ContractViolations = violations
		var contractErr *ContractError
		refused := errors.As(err, &contractErr)
		logContractViolations(name, previous.ContractViolations, violations, refused)
		switch {
		case refused:
			status.State, status.ErrorCode, status.ActionRequired = "contract_invalid", "contract_mismatch", "verify_mcp_server_version"
		case err != nil:
			status.State, status.ErrorCode = "error", "registration_rejected"
		default:
			if err = m.tools.ReplaceDynamicTools(profile.Source(), registrations); err != nil {
				status.State, status.ErrorCode = "error", "tool_registration_failed"
			}
		}
	}

	cleared := false
	if err != nil && lifecycle.ClearOnFailure {
		if clearErr := m.tools.ReplaceDynamicTools(profile.Source(), nil); clearErr != nil {
			err = errors.Join(err, clearErr)
		}
		cleared = true
	}
	// Profile hooks run while the server is still marked busy so that they
	// observe refreshes in order.
	if err == nil {
		profile.Published(discovery, registrations)
	} else if cleared {
		profile.Cleared()
	}

	m.mu.Lock()
	if err == nil {
		allowed := make(map[string]bool, len(registrations))
		for _, registration := range registrations {
			allowed[registration.RemoteName] = true
		}
		runtime.client, runtime.allowed = discovery.Client, allowed
		status.State = "connected"
		status.ToolCount = len(registrations)
		status.LastConnectedAt = time.Now().UTC()
	} else {
		status.ToolCount = runtime.status.ToolCount
		status.LastConnectedAt = runtime.status.LastConnectedAt
		if cleared {
			runtime.client, runtime.allowed = nil, nil
			status.ToolCount = 0
		}
	}
	runtime.status = status
	m.endLocked(runtime)
	m.mu.Unlock()
	if err != nil {
		return status, Discovery{}, nil, err
	}
	return status, discovery, registrations, nil
}

func (m *Manager) CallTool(ctx context.Context, serverName, remoteName string, args map[string]any) (mcpclient.ToolResult, error) {
	m.mu.RLock()
	runtime, ok := m.server[serverName]
	var client *mcpclient.Client
	if ok {
		ok = !runtime.lifecycle.Unlisted
		client = runtime.client
	}
	m.mu.RUnlock()
	if !ok {
		return mcpclient.ToolResult{}, fmt.Errorf("MCP server %q is not configured", serverName)
	}
	if client == nil {
		if _, err := m.Refresh(ctx, serverName); err != nil {
			if !errors.Is(err, errDiscoveryRunning) {
				return mcpclient.ToolResult{}, err
			}
			if err := m.waitForClient(ctx, serverName); err != nil {
				return mcpclient.ToolResult{}, err
			}
		}
	}
	m.mu.RLock()
	runtime = m.server[serverName]
	client = runtime.client
	allowed := runtime.allowed[remoteName]
	m.mu.RUnlock()
	if client == nil {
		return mcpclient.ToolResult{}, fmt.Errorf("MCP server %q is not connected", serverName)
	}
	if !allowed {
		return mcpclient.ToolResult{}, fmt.Errorf("MCP tool %q is not allowed by the current %q server policy", remoteName, serverName)
	}
	return client.CallTool(ctx, remoteName, args)
}

func (m *Manager) waitForClient(ctx context.Context, serverName string) error {
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		m.mu.RLock()
		runtime := m.server[serverName]
		client, busy, status := runtime.client, runtime.busy, runtime.status
		m.mu.RUnlock()
		if client != nil {
			return nil
		}
		if !busy {
			return fmt.Errorf("MCP server %q is not connected after discovery (%s)", serverName, status.ErrorCode)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

// ListStatus reports the listed servers; servers managed by a dedicated
// controller report through that controller.
func (m *Manager) ListStatus() []Status {
	m.mu.RLock()
	defer m.mu.RUnlock()
	statuses := make([]Status, 0, len(m.server))
	for _, runtime := range m.server {
		if runtime.lifecycle.Unlisted {
			continue
		}
		statuses = append(statuses, runtime.status)
	}
	slices.SortFunc(statuses, func(a, b Status) int { return strings.Compare(a.Name, b.Name) })
	return statuses
}

func (m *Manager) listed(name string) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	runtime, ok := m.server[name]
	return ok && !runtime.lifecycle.Unlisted
}
