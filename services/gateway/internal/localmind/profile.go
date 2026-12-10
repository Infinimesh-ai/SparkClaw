package localmind

import (
	"context"
	"errors"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/mcpintegration"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub"
)

const defaultRefreshInterval = 5 * time.Minute

var _ mcpintegration.ContractProfile = taskProfile{}

// taskProfile is LocalMind's profile in the shared MCP manager: credentials
// from integration settings or the operator environment, the fixed task tool
// contract, and the four local task tools built from it.
type taskProfile struct {
	m *Manager
}

func (p taskProfile) Source() string { return DynamicSource }

func (p taskProfile) Lifecycle() mcpintegration.Lifecycle {
	interval := time.Duration(p.m.cfg.RefreshIntervalSeconds) * time.Second
	if interval <= 0 {
		interval = defaultRefreshInterval
	}
	return mcpintegration.Lifecycle{
		Interval:       interval,
		Ready:          p.m.Configured,
		WaitForRunning: true,
		ClearOnFailure: true,
		LogFailures:    true,
		// LocalMind reports through the integration settings controller.
		Unlisted: true,
	}
}

func (p taskProfile) Describe() mcpintegration.Status {
	return mcpintegration.Status{
		Name: p.m.name, Namespace: p.m.cfg.Namespace, ExpectedServer: p.m.cfg.ExpectedServerName,
		CredentialSource: "integration", State: "configured",
	}
}

func (p taskProfile) Discover(ctx context.Context) (mcpintegration.Discovery, error) {
	runtime, err := p.m.runtimeConfig()
	if err != nil {
		return mcpintegration.Discovery{}, err
	}
	return p.m.discover(ctx, runtime)
}

// Contract makes the shared manager validate the task tool contract before
// Registrations runs.
func (p taskProfile) Contract() mcpintegration.Contract { return taskToolContract() }

func (p taskProfile) Registrations(discovery mcpintegration.Discovery) ([]toolhub.DynamicToolRegistration, error) {
	snapshot, ok := discovery.State.(Snapshot)
	if !ok || discovery.Client == nil {
		return nil, errors.New("LocalMind discovery is incomplete")
	}
	return p.m.taskRegistrations(discovery.Client, snapshot), nil
}

func (p taskProfile) Published(discovery mcpintegration.Discovery, registrations []toolhub.DynamicToolRegistration) {
	p.m.publish(publishedSnapshot(discovery, registrations))
}

func (p taskProfile) Cleared() { p.m.clearSnapshot() }

func publishedSnapshot(discovery mcpintegration.Discovery, registrations []toolhub.DynamicToolRegistration) Snapshot {
	snapshot, _ := discovery.State.(Snapshot)
	snapshot = cloneSnapshot(snapshot)
	snapshot.RegisteredToolNames = nil
	for _, registration := range registrations {
		snapshot.RegisteredToolNames = append(snapshot.RegisteredToolNames, registration.Definition.Name)
	}
	return snapshot
}
