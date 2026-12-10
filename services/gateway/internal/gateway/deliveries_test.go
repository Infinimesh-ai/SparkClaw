package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/delivery"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/messagecontrol"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/modelrouter"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/policy"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/storetest"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/trace"
)

type gatewayDeliveryProvider struct {
	key       string
	calls     []app.DeliveryRequest
	partialOn int
}

func (p *gatewayDeliveryProvider) Key() string { return p.key }
func (p *gatewayDeliveryProvider) Capabilities() app.DeliveryCapabilities {
	return app.DeliveryCapabilities{
		Kinds:             []app.MessagePartKind{app.MessagePartText, app.MessagePartImage, app.MessagePartAudio, app.MessagePartFile},
		Dispositions:      []app.MessagePartDisposition{app.MessageDispositionInline, app.MessageDispositionAttachment, app.MessageDispositionVoiceNote},
		FileFallbackKinds: []app.MessagePartKind{app.MessagePartAudio}, MaxParts: 8, MaxTotalBytes: 25 << 20,
		SupportsCaption: true, SupportsFileFallback: true,
	}
}
func (p *gatewayDeliveryProvider) Deliver(_ context.Context, endpoint app.MessageEndpoint, request app.DeliveryRequest) (app.DeliveryReceipt, error) {
	p.calls = append(p.calls, request)
	now := time.Now().UTC()
	receipt := app.DeliveryReceipt{DeliveryID: request.ID, EndpointID: endpoint.ID, Status: app.DeliverySucceeded, Attempt: 1, AttemptedAt: now, DeliveredAt: &now}
	for index, part := range request.Content.Parts {
		status := "sent"
		code := ""
		if p.partialOn > 0 && len(p.calls) == p.partialOn && index > 0 {
			status = "failed"
			code = delivery.CodeProviderRetryable
		}
		receipt.PartReceipts = append(receipt.PartReceipts, app.PartDeliveryReceipt{PartID: part.ID, Status: status, Representation: "native", ErrorCode: code})
	}
	if p.partialOn > 0 && len(p.calls) == p.partialOn {
		receipt.Status = app.DeliveryPartiallySent
		receipt.ErrorCode = delivery.CodeProviderRetryable
		receipt.RetryState = "retryable"
		return receipt, delivery.NewError(delivery.CodeProviderRetryable, "provider temporarily unavailable", "retryable")
	}
	return receipt, nil
}

func TestDeliveryEndpointCatalogListsOpaqueExactEndpoints(t *testing.T) {
	ts, endpointID := newDeliveryTestServer(t)

	resp, err := http.Get(ts.URL + "/api/delivery-endpoints")
	if err != nil {
		t.Fatal(err)
	}
	raw := readResponse(t, resp)
	if resp.StatusCode != http.StatusOK || strings.Contains(string(raw), "bind-direct") || strings.Contains(string(raw), "external-user-raw") || strings.Contains(string(raw), "ctx-secret") {
		t.Fatalf("endpoint catalog leaked internal address data: status=%d body=%s", resp.StatusCode, raw)
	}
	var endpoints struct {
		Endpoints []publicDeliveryEndpoint `json:"endpoints"`
	}
	if err := json.Unmarshal(raw, &endpoints); err != nil {
		t.Fatal(err)
	}
	if len(endpoints.Endpoints) != 1 || endpoints.Endpoints[0].ID != endpointID || !strings.HasPrefix(endpoints.Endpoints[0].Recipient.ID, "recipient:") {
		t.Fatalf("unexpected endpoint catalog: %#v", endpoints)
	}
}

func newDeliveryTestServer(t *testing.T) (*httptest.Server, app.EndpointID) {
	t.Helper()
	root := t.TempDir()
	cfg := testConfig(root)
	st := store.NewMemoryStore()
	binding := storetest.MustCreateNotificationBinding(t, st, app.NotificationBinding{
		ID: "bind-direct", OwnerID: app.DefaultOwnerID, ActorID: app.DefaultOwnerID, Channel: "testchat", Status: "active",
		DisplayName: "Personal account", Scopes: []string{app.BindingScopeMessageSendSelf},
	})
	chat := storetest.MustSaveExternalChatSession(t, st, app.ExternalChatSession{
		ID: "endpoint-direct", OwnerID: "source-actor", AuthorizedOwnerID: app.DefaultOwnerID, AuthorizedActorID: app.DefaultOwnerID,
		BindingID: binding.ID, Channel: "testchat", ExternalUserID: "external-user-raw", ExternalChatID: "external-chat-raw",
		DisplayName: "Alex", LastContextToken: "ctx-secret", Status: "active",
	})
	storetest.MustCreateNotificationBinding(t, st, app.NotificationBinding{ID: "bind-reminder", OwnerID: app.DefaultOwnerID, Channel: "testchat", Status: "active", Scopes: []string{app.BindingScopeReminderSendSelf}})

	provider := &gatewayDeliveryProvider{key: "testchat"}
	providers := delivery.NewProviderRegistry()
	if err := providers.Register(provider); err != nil {
		t.Fatal(err)
	}
	endpoints := messagecontrol.NewEndpointRegistry(st).WithChannelEnabled(func(string, string) bool { return true })
	deliveryGateway := delivery.NewGateway(endpoints, providers, nil)
	tools := toolhub.New(cfg, st)
	t.Cleanup(func() { _ = tools.Close() })
	runtime := agent.NewRuntime(st, tools, policy.New(cfg), modelrouter.New(cfg), trace.NewWriter(cfg.Storage.TraceDir))
	server := New(cfg, st, tools, runtime, WithMessageDelivery(endpoints, providers, deliveryGateway))
	ts := httptest.NewServer(server.Handler())
	t.Cleanup(ts.Close)
	return ts, app.EndpointID(chat.ID)
}

func postJSON(t *testing.T, url string, payload any) *http.Response {
	t.Helper()
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(url, "/api/sessions/") && (strings.HasSuffix(url, "/messages") || strings.HasSuffix(url, "/messages/stream")) {
		var input map[string]any
		if err := json.Unmarshal(raw, &input); err != nil {
			t.Fatal(err)
		}
		if _, exists := input["request_id"]; !exists {
			input["request_id"] = testWorkbenchRequestID()
		}
		raw, err = json.Marshal(input)
		if err != nil {
			t.Fatal(err)
		}
	}
	resp, err := http.Post(url, "application/json", bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

func readResponse(t *testing.T, response *http.Response) []byte {
	t.Helper()
	defer response.Body.Close()
	var decoded bytes.Buffer
	if _, err := decoded.ReadFrom(response.Body); err != nil {
		t.Fatal(err)
	}
	return decoded.Bytes()
}

func TestMessageStreamDeliveryFailureEmitsDistinctEvent(t *testing.T) {
	root := t.TempDir()
	cfg := testConfig(root)
	st := store.NewMemoryStore()
	session := storetest.MustCreateSessionWithScope(t, st, "Web", app.DefaultOwnerID, root, "webchat", false)
	binding := storetest.MustCreateNotificationBinding(t, st, app.NotificationBinding{
		ID: "bind-delivery-failed", OwnerID: app.DefaultOwnerID, ActorID: app.DefaultOwnerID,
		Channel: "testchat", Status: "active", Scopes: []string{app.BindingScopeMessageSendSelf},
	})
	chat := storetest.MustSaveExternalChatSession(t, st, app.ExternalChatSession{
		ID: "endpoint-delivery-failed", OwnerID: "source-actor", AuthorizedOwnerID: app.DefaultOwnerID,
		AuthorizedActorID: app.DefaultOwnerID, BindingID: binding.ID, Channel: "testchat",
		ExternalUserID: "user", ExternalChatID: "chat", DisplayName: "Selected recipient", Status: "active",
	})
	provider := &gatewayDeliveryProvider{key: "testchat", partialOn: 1}
	providers := delivery.NewProviderRegistry()
	if err := providers.Register(provider); err != nil {
		t.Fatal(err)
	}
	endpoints := messagecontrol.NewEndpointRegistry(st).WithChannelEnabled(func(string, string) bool { return true })
	tools := toolhub.New(cfg, st)
	defer tools.Close()
	runtime := agent.NewRuntime(st, tools, policy.New(cfg), modelrouter.New(cfg), trace.NewWriter(cfg.Storage.TraceDir))
	server := New(cfg, st, tools, runtime, WithMessageDelivery(endpoints, providers, delivery.NewGateway(endpoints, providers, nil)))

	server.streamMessage = func(ctx context.Context, sessionID string, _ string, _ []agent.MessageAttachment, ingress app.MessageIngressContext, _ agent.StreamHandler) (agent.Result, error) {
		return persistAdmittedStreamFixture(t, ctx, st, sessionID, agent.Result{WorkflowResult: &app.WorkflowResult{
			SchemaVersion: app.WorkflowResultSchemaVersion,
			ID:            "result-delivery-failed",
			OwnerID:       ingress.OwnerID,
			Authorization: ingress.Authorization,
			Status:        app.WorkflowResultSucceeded,
			Content: app.MessageContent{Parts: []app.MessagePart{{
				ID: "text", Kind: app.MessagePartText, Disposition: app.MessageDispositionInline, Text: "run finished",
			}}},
			ReturnRoute: ingress.ReturnRoute,
		}}), nil
	}
	ts := httptest.NewServer(server.Handler())
	defer ts.Close()

	response := postJSON(t, ts.URL+"/api/sessions/"+session.ID+"/messages/stream", map[string]any{
		"content": "deliver externally", "target_endpoint_id": chat.ID,
	})
	raw := string(readResponse(t, response))
	if response.StatusCode != http.StatusCreated {
		t.Fatalf("stream returned %d: %s", response.StatusCode, raw)
	}
	if len(provider.calls) != 1 {
		t.Fatalf("delivery was not attempted exactly once: %#v", provider.calls)
	}
	if !strings.Contains(raw, "event: message.stream.delivery_failed") || !strings.Contains(raw, "provider temporarily unavailable") {
		t.Fatalf("post-run delivery failure did not emit a distinct event: %s", raw)
	}
	if strings.Contains(raw, "event: error") || strings.Contains(raw, "event: message.stream.final") {
		t.Fatalf("post-run delivery failure leaked into the run error or final event: %s", raw)
	}
}
