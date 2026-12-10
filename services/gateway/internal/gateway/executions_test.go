package gateway

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/execution"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/modelrouter"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/policy"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub"
)

func TestExecutionRealWorkflowUsesOnlyClientContextAndNoLegacyPersistence(t *testing.T) {
	requireLinuxExecutionWorkspace(t)
	root := t.TempDir()
	cfg := testConfig(root)
	cfg.Gateway.PairingRequired = true
	cfg.Gateway.DeploymentID = "execution-deployment"
	local := store.NewMemoryStore()
	const token = "synthetic-execution-device-token-that-is-long-enough"
	if _, err := local.RegisterClient(t.Context(), app.Client{ID: "execution-client", OwnerID: "owner-a", Name: "workbench", TokenHash: hashSecret(token)}); err != nil {
		t.Fatal(err)
	}
	tools := toolhub.New(cfg, local)
	defer tools.Close()
	runtime := agent.NewRuntime(local, tools, policy.New(cfg), modelrouter.New(cfg), nil)
	instance := New(cfg, local, tools, runtime, WithExecutions(filepath.Join(root, "execution"), nil))
	instance.BindLifecycleContext(t.Context())
	const install = "11111111-1111-4111-8111-111111111111"
	service := bindExecutionInstallation(t, instance, "owner-a", "execution-client", install)
	if err := service.Bind("owner-a", "execution-client", "22222222-2222-4222-8222-222222222222"); !errors.Is(err, execution.ErrConflict) {
		t.Fatal("rebind", err)
	}
	e := execution.Envelope{SchemaVersion: 2, DeploymentID: cfg.Gateway.DeploymentID, OwnerID: "owner-a", ClientID: "execution-client", InstallationID: install, ConversationID: "22222222-2222-4222-8222-222222222222", TaskID: "33333333-3333-4333-8333-333333333333", RequestID: "44444444-4444-4444-8444-444444444444", Messages: []execution.Message{{ID: "fixture-message-70-1", Role: "assistant", Content: "synthetic local history"}, {ID: "fixture-message-70-2", Role: "user", Content: "hello synthetic workbench private context"}}}
	submitExecutionEnvelope(t, instance, e)
	service.Wait()
	status, err := service.Lookup(e.OwnerID, e.ClientID, e.RequestID)
	if err != nil || status.State != "completed" || status.Result == nil {
		t.Fatalf("workflow: %+v %v", status, err)
	}
	sessions, err := local.ListSessions(t.Context())
	if err != nil || len(sessions) != 0 {
		t.Fatal("shared history leak", sessions, err)
	}
	for _, dir := range []string{cfg.Storage.TraceDir, cfg.Storage.ArtifactDir, cfg.Workspaces.DefaultRoot} {
		_ = filepath.WalkDir(dir, func(path string, entry os.DirEntry, err error) error {
			if err == nil && !entry.IsDir() {
				data, _ := os.ReadFile(path)
				if strings.Contains(string(data), "synthetic workbench private context") {
					t.Errorf("persistent body leak: %s", path)
				}
			}
			return nil
		})
	}
	if err := service.AckWithClientAction(e.OwnerID, e.ClientID, e.RequestID, status.Result.Sequence, status.Result.Digest, true, nil); err != nil {
		t.Fatal("ACK", err)
	}
	if status, err = service.Lookup(e.OwnerID, e.ClientID, e.RequestID); err != nil || status.Result != nil || status.State != "delivered" {
		t.Fatalf("cleanup: %+v %v", status, err)
	}
	ledger, _ := os.ReadFile(filepath.Join(root, "execution", "control.json"))
	if bytes.Contains(ledger, []byte("private context")) || bytes.Contains(ledger, []byte("local history")) {
		t.Fatal("control ledger body leak")
	}
}

// bindExecutionInstallation binds an installed client to the execution service
// the same way link-layer admission does before submitting work.
func bindExecutionInstallation(t *testing.T, s *Server, owner, client, installation string) *execution.Service {
	t.Helper()
	service, err := s.executionService()
	if err != nil {
		t.Fatal(err)
	}
	if err := service.Bind(owner, client, installation); err != nil {
		t.Fatal("bind", err)
	}
	return service
}

// submitExecutionEnvelope digests, decodes and submits a client envelope to the
// execution service under the Gateway execution context.
func submitExecutionEnvelope(t *testing.T, s *Server, e execution.Envelope) execution.Status {
	t.Helper()
	service, err := s.executionService()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	digest := execution.Digest(raw)
	decoded, err := execution.Decode(raw, digest)
	if err != nil {
		t.Fatal(err)
	}
	status, err := service.Submit(s.executionContext(), decoded, digest)
	if err != nil {
		t.Fatal("submit", err)
	}
	return status
}
