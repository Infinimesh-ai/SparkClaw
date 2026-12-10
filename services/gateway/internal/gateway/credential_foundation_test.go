package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/binding"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/config"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/connector"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/credential"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/modelrouter"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/policy"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/trace"
)

// unavailableAfterSealRepository makes durable writes fail once the vault has
// sealed a secret, so the binding save that follows has no committed outcome.
type unavailableAfterSealRepository struct {
	*store.MemoryStore
	unavailable bool
}

func (r *unavailableAfterSealRepository) writeError(operation store.StoreOperation) error {
	return &store.StoreError{Code: store.StoreErrorUnknownOutcome, Operation: operation, Err: errors.New("durable write outcome unknown")}
}

func (r *unavailableAfterSealRepository) UpdateNotificationBinding(ctx context.Context, command store.NotificationBindingUpdateCommand) (app.NotificationBinding, error) {
	if r.unavailable {
		return app.NotificationBinding{}, r.writeError(store.OperationNotificationBindingUpdate)
	}
	return r.MemoryStore.UpdateNotificationBinding(ctx, command)
}

func (r *unavailableAfterSealRepository) SaveCredentialSecret(ctx context.Context, command store.CredentialSaveCommand) (app.CredentialSecret, error) {
	if r.unavailable {
		return app.CredentialSecret{}, r.writeError(store.OperationCredentialSecretSave)
	}
	return r.MemoryStore.SaveCredentialSecret(ctx, command)
}

func (r *unavailableAfterSealRepository) DeleteCredentialSecret(ctx context.Context, condition store.CredentialDeleteCondition) (app.CredentialSecret, error) {
	if r.unavailable {
		return app.CredentialSecret{}, r.writeError(store.OperationCredentialSecretDelete)
	}
	return r.MemoryStore.DeleteCredentialSecret(ctx, condition)
}

type failureAfterSealVault struct {
	credential.CredentialVault
	repository *unavailableAfterSealRepository
	ref        string
}

func (v *failureAfterSealVault) Seal(ctx context.Context, bindingID, kind string, plaintext []byte) (string, error) {
	ref, err := v.CredentialVault.Seal(ctx, bindingID, kind, plaintext)
	if err != nil {
		return "", err
	}
	v.ref = ref
	v.repository.unavailable = true
	return ref, nil
}

type credentialPollAdapter struct {
	secret string
}

func (*credentialPollAdapter) Availability() error { return nil }

func (*credentialPollAdapter) Policy() binding.AdapterPolicy {
	return binding.AdapterPolicy{ExclusiveBinding: true}
}

func (*credentialPollAdapter) Start(_ context.Context, record app.NotificationBinding, _ binding.StartOptions) (app.NotificationBinding, error) {
	record.Provider = "credential-test"
	record.Status = "waiting_confirm"
	return record, nil
}

func (a *credentialPollAdapter) Poll(context.Context, app.NotificationBinding) (binding.PollResult, error) {
	return binding.PollResult{
		Status: "active", CredentialRef: "provider-pending",
		CredentialKind: "openclaw-weixin-bot-token", CredentialSecret: a.secret,
	}, nil
}

func (*credentialPollAdapter) Cancel(context.Context, app.NotificationBinding) error { return nil }

func TestCredentialFoundationRetainsSecretWhenBindingSaveIsAmbiguous(t *testing.T) {
	const secret = "foundation-ambiguous-save-token"
	cfg := testConfig(t.TempDir())
	cfg.Tools.Notifications.Channels["credential-test"] = config.NotificationChannelConfig{
		Enabled: true, Provider: "credential-test",
	}
	st := store.NewMemoryStore()
	repository := &unavailableAfterSealRepository{MemoryStore: st}
	baseVault := credential.New(repository, credential.Options{Key: strings.Repeat("g", 32)})
	vault := &failureAfterSealVault{CredentialVault: baseVault, repository: repository}
	registry := connector.NewRegistry(cfg, repository).WithCredentialLifecycle(vault)
	if err := registry.Register(connector.Registration{
		Channel: "credential-test", Binding: &credentialPollAdapter{secret: secret},
		BindingProvider: "credential-test", CredentialKind: "openclaw-weixin-bot-token",
	}); err != nil {
		t.Fatal(err)
	}
	tools := toolhub.New(cfg, st)
	runtime := agent.NewRuntime(st, tools, policy.New(cfg), modelrouter.New(cfg), trace.NewWriter(cfg.Storage.TraceDir))
	server := New(cfg, st, tools, runtime, WithConnectorController(registry))
	ts := httptest.NewServer(server.Handler())
	defer ts.Close()

	startedResponse, err := http.Post(ts.URL+"/api/notification-bindings/credential-test/start", "application/json", bytes.NewReader([]byte(`{}`)))
	if err != nil {
		t.Fatal(err)
	}
	defer startedResponse.Body.Close()
	if startedResponse.StatusCode != http.StatusCreated {
		t.Fatalf("start returned %d", startedResponse.StatusCode)
	}
	var started app.NotificationBinding
	if err := json.NewDecoder(startedResponse.Body).Decode(&started); err != nil {
		t.Fatal(err)
	}
	if started.ID == "" || started.Status != "waiting_confirm" {
		t.Fatalf("unexpected pending binding: %#v", started)
	}

	pollResponse, err := http.Post(ts.URL+"/api/notification-bindings/"+started.ID+"/poll", "application/json", bytes.NewReader([]byte(`{}`)))
	if err != nil {
		t.Fatal(err)
	}
	defer pollResponse.Body.Close()
	var projected map[string]any
	if err := json.NewDecoder(pollResponse.Body).Decode(&projected); err != nil {
		t.Fatal(err)
	}
	if pollResponse.StatusCode != http.StatusServiceUnavailable || projected["code"] != binding.CodeConnectorUnavailable || projected["retryable"] != false {
		t.Fatalf("ambiguous binding save status=%d body=%#v", pollResponse.StatusCode, projected)
	}
	if strings.Contains(fmt.Sprint(projected), secret) || strings.Contains(fmt.Sprint(projected), "provider-pending") {
		t.Fatalf("ambiguous binding response disclosed credential material: %#v", projected)
	}
	retained, found, err := st.GetNotificationBinding(t.Context(), started.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !found || retained.Status != app.NotificationBindingCredentialPending || retained.CredentialRef != "" {
		t.Fatalf("durable binding crossed the unverified save: %#v found=%v", retained, found)
	}
	// Restart: durable writes are available again and the repository is read
	// back without the failed attempt's in-process state.
	repository.unavailable = false
	durable, found, err := st.GetNotificationBinding(t.Context(), started.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !found || durable.Status != app.NotificationBindingCredentialPending || durable.CredentialRef != "" {
		t.Fatalf("restart observed an uncommitted active binding: %#v found=%v", durable, found)
	}
	stored, found, err := st.GetCredentialSecret(t.Context(), vault.ref)
	if err != nil || !found || stored.Value == "" || strings.Contains(stored.Value, secret) {
		t.Fatalf("sealed credential was not retained safely: %#v found=%v err=%v", stored, found, err)
	}
	for _, audit := range mustGatewayListAudit(t, st, "") {
		if audit.Type == "credential_secret.deleted" {
			t.Fatalf("ambiguous binding save deleted its credential: %#v", audit)
		}
	}
}
