package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/execution"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/modelrouter"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/policy"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub"
)

// Exercise the execution-service decision channel with a real policy-gated
// tool and the same continuation helper used by transient agent workflows.
func TestExecutionApprovalRunsOriginalToolOnlyAfterExplicitDecision(t *testing.T) {
	for _, decision := range []string{"approve", "reject", "approve_failed"} {
		t.Run(decision, func(t *testing.T) {
			root := t.TempDir()
			for _, fixture := range []string{filepath.Join(root, "approved.txt"), filepath.Join(filepath.Dir(root), filepath.Base(root)+"-outside.txt")} {
				if err := os.WriteFile(fixture, []byte("synthetic bytes"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			cfg := testConfig(root)
			cfg.Gateway.PairingRequired = true
			cfg.Gateway.DeploymentID = "execution-approval"
			shared := store.NewMemoryStore()
			const token = "synthetic-execution-approval-device-token-long-enough"
			const install = "11111111-1111-4111-8111-111111111111"
			if _, err := shared.RegisterClient(t.Context(), app.Client{ID: "client", OwnerID: "owner", Name: "fixture", TokenHash: hashSecret(token)}); err != nil {
				t.Fatal(err)
			}
			tools := toolhub.New(cfg, shared)
			defer tools.Close()
			var instance *Server
			execute := func(ctx context.Context, e execution.Envelope, _ map[string][]byte) (execution.Output, error) {
				budget := execution.NewBudget(execution.TaskBytes)
				transient := store.NewMemoryStore().WithTransientContentAdmission(budget.Admit)
				localTools := toolhub.New(cfg, transient)
				defer localTools.Close()
				runtime := agent.NewRuntime(transient, localTools, policy.New(cfg), modelrouter.New(cfg), nil)
				session, err := transient.CreateSessionWithScope(ctx, "temporary approval", e.OwnerID, root, "webchat", false)
				if err != nil {
					return execution.Output{}, err
				}
				target := "approved.txt"
				if decision == "approve_failed" {
					target = filepath.Join("..", filepath.Base(root)+"-outside.txt")
				}
				invocation, err := runtime.InvokeToolManually(ctx, "file.delete", map[string]any{"path": target}, session.ID)
				if err != nil || invocation.Approval == nil {
					return execution.Output{}, execution.ErrUnavailable
				}
				run, _, err := transient.GetRun(ctx, invocation.Call.RunID)
				if err != nil {
					return execution.Output{}, err
				}
				result, err := instance.continueExecutionApprovals(ctx, instance.executions, e, transient, runtime, budget, agent.Result{Run: run, Message: app.Message{Content: "pending"}})
				if err != nil {
					return execution.Output{}, err
				}
				output := execution.Output{Content: result.Message.Content, Files: map[string][]byte{}}
				if raw, err := os.ReadFile(filepath.Join(root, "approved.txt")); err == nil {
					output.Files["approved.txt"] = raw
				}
				return output, nil
			}
			instance = New(cfg, shared, tools, agent.Runtime{}, WithExecutions(filepath.Join(root, "execution"), execute))
			instance.BindLifecycleContext(t.Context())
			service := bindExecutionInstallation(t, instance, "owner", "client", install)
			e := execution.Envelope{SchemaVersion: 2, DeploymentID: cfg.Gateway.DeploymentID, OwnerID: "owner", ClientID: "client", InstallationID: install, ConversationID: "22222222-2222-4222-8222-222222222222", TaskID: "33333333-3333-4333-8333-333333333333", RequestID: "44444444-4444-4444-8444-444444444444", Messages: []execution.Message{{ID: "fixture-message-97-1", Role: "user", Content: "synthetic context"}}}
			submitExecutionEnvelope(t, instance, e)
			var status execution.Status
			deadline := time.Now().Add(3 * time.Second)
			for time.Now().Before(deadline) {
				status, _ = service.Lookup(e.OwnerID, e.ClientID, e.RequestID)
				if len(status.PendingApprovals) > 0 {
					break
				}
				time.Sleep(time.Millisecond)
			}
			if status.State != "running" || len(status.PendingApprovals) != 1 || status.ExecutionExpiresAt == nil {
				t.Fatalf("no pending approval: %+v", status)
			}
			if _, err := os.Stat(filepath.Join(root, "approved.txt")); err != nil {
				t.Fatal("tool ran before approval", err)
			}
			approval := status.PendingApprovals[0]
			explicitDecision := decision
			if decision == "approve_failed" {
				explicitDecision = "approve"
			}
			if err := service.DecideApprovalWithInputs(e.OwnerID, "other-client", e.RequestID, approval.ApprovalID, approval.Digest, explicitDecision, app.ApprovalInputSubmission{Digest: approval.Digest}); err == nil {
				t.Fatal("another client resolved the approval")
			}
			if err := service.DecideApprovalWithInputs(e.OwnerID, e.ClientID, e.RequestID, approval.ApprovalID, approval.Digest, explicitDecision, app.ApprovalInputSubmission{Digest: approval.Digest}); err != nil {
				t.Fatal(err)
			}
			service.Wait()
			status, err := service.Lookup(e.OwnerID, e.ClientID, e.RequestID)
			if err != nil {
				t.Fatal(err)
			}
			if decision == "approve_failed" {
				if status.State != "unknown" || status.Result != nil {
					t.Fatalf("failed tool falsely completed: %+v", status)
				}
				if _, err := os.Stat(filepath.Join(filepath.Dir(root), filepath.Base(root)+"-outside.txt")); err != nil {
					t.Fatal("failed tool removed a file outside the workspace", err)
				}
				return
			}
			if status.State != "completed" || status.Result == nil {
				t.Fatalf("%+v", status)
			}
			var payload execution.Payload
			_ = json.Unmarshal([]byte(status.Result.Payload), &payload)
			if decision == "approve" {
				if _, err := os.Stat(filepath.Join(root, "approved.txt")); !os.IsNotExist(err) || len(payload.Files) != 0 {
					t.Fatal("approved tool failed", err, payload)
				}
			} else if len(payload.Files) != 1 || !bytes.Contains([]byte(payload.Content), []byte("rejected")) {
				t.Fatal("rejected tool affected output", payload)
			}
			if sessions, err := shared.ListSessions(t.Context()); err != nil || len(sessions) != 0 {
				t.Fatal("legacy state leak", sessions, err)
			}
		})
	}
}
