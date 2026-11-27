package emailautomation

import (
	"context"
	"errors"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/browsercontrol"
)

// Runner names in configuration.
const (
	RunnerAppCLI = "app_cli"
	RunnerMCP    = "mcp"
)

// SelectingRunner routes each operation to the App-CLI runner or the MCP
// runner. Until App-CLI is removed, switching back is a configuration change.
type SelectingRunner struct {
	appCLI *PlaywrightRunner
	mcp    *MCPRunner
	choose func(operation string) string
}

func NewSelectingRunner(appCLI *PlaywrightRunner, mcp *MCPRunner, choose func(string) string) (*SelectingRunner, error) {
	for _, operation := range []string{"probe", "send", "read", "discover", "collect_page", "enumerate_thread", "mark_read", "login"} {
		switch choose(operation) {
		case RunnerAppCLI:
			if appCLI == nil {
				return nil, errors.New("email operation " + operation + " selects the unavailable App-CLI runner")
			}
		case RunnerMCP:
			if mcp == nil {
				return nil, errors.New("email operation " + operation + " selects the unconfigured MCP runner")
			}
		default:
			return nil, errors.New("email operation " + operation + " has no runner")
		}
	}
	return &SelectingRunner{appCLI: appCLI, mcp: mcp, choose: choose}, nil
}

func (s *SelectingRunner) runner(operation string) ScriptRunner {
	if s.choose(operation) == RunnerMCP {
		return s.mcp
	}
	return s.appCLI
}

// UsesSendLedger reports whether sends are recorded in the Gateway ledger.
func (s *SelectingRunner) UsesSendLedger() bool { return s.choose("send") == RunnerMCP }

func (s *SelectingRunner) MCP() *MCPRunner { return s.mcp }

func (s *SelectingRunner) Probe(ctx context.Context, provider Provider, invocation string, generation uint64) (ProbeResult, error) {
	return s.runner("probe").Probe(ctx, provider, invocation, generation)
}

func (s *SelectingRunner) Send(ctx context.Context, provider Provider, request SendRequest) (SendResult, error) {
	return s.runner("send").Send(ctx, provider, request)
}

func (s *SelectingRunner) Read(ctx context.Context, provider Provider, request ReadRequest) (ReadResult, error) {
	return s.runner("read").Read(ctx, provider, request)
}

func (s *SelectingRunner) Discover(ctx context.Context, provider Provider, request ReadRequest) (app.EmailDiscoveryResult, error) {
	return s.runner("discover").Discover(ctx, provider, request)
}

func (s *SelectingRunner) CollectPage(ctx context.Context, provider Provider, request ReadRequest) (app.EmailPageResult, error) {
	return s.runner("collect_page").CollectPage(ctx, provider, request)
}

func (s *SelectingRunner) EnumerateThread(ctx context.Context, provider Provider, request app.EmailThreadRequest) (app.EmailThreadResult, error) {
	return s.runner("enumerate_thread").EnumerateThread(ctx, provider, request)
}

func (s *SelectingRunner) MarkRead(ctx context.Context, provider Provider, request app.EmailMarkReadRequest) (app.EmailMarkReadResult, error) {
	return s.runner("mark_read").MarkRead(ctx, provider, request)
}

func (s *SelectingRunner) OpenLogin(ctx context.Context, provider Provider) error {
	if s.choose("login") == RunnerMCP {
		return s.mcp.OpenLogin(ctx, provider)
	}
	return s.appCLI.OpenLogin(ctx, provider)
}

// ApplicationLifecycle is the App-CLI lifecycle 3.0 control. It is offered
// only while sends use App-CLI; Gateway-ledger sends have no epochs or ACKs.
func (s *SelectingRunner) ApplicationLifecycle(ctx context.Context, request browsercontrol.LifecycleRequest) (browsercontrol.LifecycleResult, error) {
	if s.UsesSendLedger() || s.appCLI == nil {
		return browsercontrol.LifecycleResult{}, ErrLifecycleUnavailable
	}
	return s.appCLI.ApplicationLifecycle(ctx, request)
}

// LegacyApplicationLifecycle reaches App-CLI for operations it issued, such as
// resolving an op3 send left unknown before the cut-over.
func (s *SelectingRunner) LegacyApplicationLifecycle(ctx context.Context, request browsercontrol.LifecycleRequest) (browsercontrol.LifecycleResult, error) {
	if s.appCLI == nil {
		return browsercontrol.LifecycleResult{}, ErrLifecycleUnavailable
	}
	return s.appCLI.ApplicationLifecycle(ctx, request)
}
