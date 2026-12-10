package gateway

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/config"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/connector"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/modelrouter"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/policy"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/trace"
)

// The HTTP settings routes answer the settings service's invalid input,
// missing connector and revision conflict with the codes link answers.
func TestHTTPSettingsAnswerTheSharedErrorCodes(t *testing.T) {
	cfg := testConfig(t.TempDir())
	cfg.Tools.Notifications.Channels["alpha"] = config.NotificationChannelConfig{Enabled: false, Provider: "alpha-http"}
	st := store.NewMemoryStore()
	registry := connector.NewRegistry(cfg, st)
	if err := registry.Register(connector.Registration{
		Channel: "alpha", SetupKind: app.ConnectorSetupSecret, Binding: &genericBindingAdapter{},
	}); err != nil {
		t.Fatal(err)
	}
	tools := toolhub.New(cfg, st)
	runtime := agent.NewRuntime(st, tools, policy.New(cfg), modelrouter.New(cfg), trace.NewWriter(cfg.Storage.TraceDir))
	ts := httptest.NewServer(New(cfg, st, tools, runtime, WithConnectorController(registry)).Handler())
	defer ts.Close()

	for _, fixture := range []struct {
		name, method, path, body string
		status                   int
		code                     string
	}{
		{"invalid owner", http.MethodPost, "/api/owner", `{"display_name":" "}`, http.StatusBadRequest, "invalid_input"},
		{"unknown connector", http.MethodPatch, "/api/connectors/nope", `{"enabled":true,"expected_version":0}`, http.StatusNotFound, "connector_not_found"},
		{"connector without version", http.MethodPatch, "/api/connectors/alpha", `{"enabled":true}`, http.StatusBadRequest, "invalid_input"},
		{"stale connector version", http.MethodPatch, "/api/connectors/alpha", `{"enabled":true,"expected_version":7}`, http.StatusConflict, "revision_conflict"},
		{"unknown binding status", http.MethodGet, "/api/notification-bindings?status=sleeping", "", http.StatusBadRequest, "invalid_input"},
		{"padded binding id", http.MethodGet, "/api/notification-bindings/%20binding", "", http.StatusBadRequest, "invalid_input"},
		{"MCP record id", http.MethodDelete, "/api/mcp-access/tickets/a.b", "", http.StatusBadRequest, "invalid_input"},
		{"MCP ticket lifetime", http.MethodPost, "/api/mcp-access/tickets", `{"ttl_seconds":5}`, http.StatusBadRequest, "invalid_input"},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			request, err := http.NewRequest(fixture.method, ts.URL+fixture.path, bytes.NewBufferString(fixture.body))
			if err != nil {
				t.Fatal(err)
			}
			request.Header.Set("Content-Type", "application/json")
			response, err := http.DefaultClient.Do(request)
			if err != nil {
				t.Fatal(err)
			}
			defer response.Body.Close()
			var body struct {
				Code string `json:"code"`
			}
			_ = json.NewDecoder(response.Body).Decode(&body)
			if response.StatusCode != fixture.status || body.Code != fixture.code {
				t.Fatalf("answer = %d %q, want %d %q", response.StatusCode, body.Code, fixture.status, fixture.code)
			}
		})
	}
}
