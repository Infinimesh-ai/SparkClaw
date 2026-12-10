package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/connector"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/iscppairing"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/mcpaccess"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/modelrouter"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/policy"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/storetest"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolspec"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/trace"
	"github.com/Infinimesh-ai/ISCP/pkg/iscp/identity"
	"github.com/Infinimesh-ai/ISCP/pkg/iscp/provisioning"
)

func TestWriteMCPStoreErrorUsesStableRedactedResponses(t *testing.T) {
	privateCause := errors.New("postgres password=private transport failure")
	tests := []struct {
		name   string
		err    error
		status int
	}{
		{name: "not found", err: &store.StoreError{Code: store.StoreErrorNotFound, Operation: store.OperationMCPBindingGet, Err: privateCause}, status: http.StatusNotFound},
		{name: "binding unavailable", err: store.ErrMCPBindingUnavailable, status: http.StatusNotFound},
		{name: "conflict", err: &store.StoreError{Code: store.StoreErrorConflict, Operation: store.OperationMCPAccessTicketRevoke, Err: privateCause}, status: http.StatusConflict},
		{name: "canceled", err: &store.StoreError{Code: store.StoreErrorCanceled, Operation: store.OperationMCPBindingList, Err: privateCause}, status: http.StatusRequestTimeout},
		{name: "timeout", err: &store.StoreError{Code: store.StoreErrorTimeout, Operation: store.OperationMCPOperationGet, Err: privateCause}, status: http.StatusGatewayTimeout},
		{name: "unavailable", err: &store.StoreError{Code: store.StoreErrorUnavailable, Operation: store.OperationMCPAccessTicketList, Err: privateCause}, status: http.StatusServiceUnavailable},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			response := httptest.NewRecorder()
			writeMCPStoreError(response, test.err)
			if response.Code != test.status {
				t.Fatalf("status=%d, want %d", response.Code, test.status)
			}
			if strings.Contains(response.Body.String(), privateCause.Error()) || strings.Contains(response.Body.String(), "password") {
				t.Fatalf("response leaked private cause: %s", response.Body.String())
			}
		})
	}
}

type gatewayPairingAuthority struct {
	result iscppairing.AuthorityResult
}

func (a gatewayPairingAuthority) Ready(context.Context) error { return nil }
func (a gatewayPairingAuthority) IssuePairingTicket(context.Context, iscppairing.AuthorityRequest) (iscppairing.AuthorityResult, error) {
	return a.result, nil
}

func TestISCPPairingOwnerAPIReturnsTicketOnceAndPersistsReceipt(t *testing.T) {
	now := time.Now().UTC()
	cfg := testConfig(t.TempDir())
	cfg.Gateway.APIToken = "owner-token"
	cfg.MCPAccess.LocalDomainID = "domain-a"
	cfg.ISCPPairing.Enabled = true
	cfg.ISCPPairing.DomainID = "domain-a"
	cfg.ISCPPairing.ExpectedTicketType = provisioning.TypePairingTicket
	st := store.NewMemoryStore()
	tools := toolhub.New(cfg, st)
	defer tools.Close()
	runtime := agent.NewRuntime(st, tools, policy.New(cfg), modelrouter.New(cfg), trace.NewWriter(cfg.Storage.TraceDir))
	pairing := iscppairing.New(st, iscppairing.Options{
		Enabled: true, DomainID: "domain-a", AuthorityHost: "authority.example", ExpectedTicketType: provisioning.TypePairingTicket,
		Authority: gatewayPairingAuthority{result: iscppairing.AuthorityResult{AuthorityRef: "authority-ref", Ticket: provisioning.PairingTicket{
			Type: provisioning.TypePairingTicket, TicketID: "pairing-ticket", DomainID: "domain-a", RelayID: "relay-a", TrustRootID: "root-a", MaxUses: 1,
			IssuedAt: now, ExpiresAt: now.Add(10 * time.Minute), Signature: identity.Signature{Alg: "Ed25519", KID: "root-key", Value: "copy-once-signature"},
		}}},
	})
	registry := connector.NewRegistry(cfg, st)
	if err := registry.Register(connector.Registration{
		Channel: "mcp", SetupKind: app.ConnectorSetupExternal, Binding: mcpaccess.ConnectorAdapter{},
		Provider: mcpaccess.NewProvider(st), ExternalManaged: true,
	}); err != nil {
		t.Fatal(err)
	}
	server := New(cfg, st, tools, runtime, WithISCPPairing(pairing), WithConnectorController(registry))

	status := ownerRequest(t, server.Handler(), http.MethodGet, "/api/iscp-pairing/status", "")
	if status.Code != http.StatusOK || !strings.Contains(status.Body.String(), `"ready":true`) || strings.Contains(status.Body.String(), "token") {
		t.Fatalf("invalid pairing readiness: status=%d body=%s", status.Code, status.Body.String())
	}
	disabled := ownerRequest(t, server.Handler(), http.MethodPost, "/api/iscp-pairing/start", `{"display_name":"LocalMind gateway"}`)
	if disabled.Code != http.StatusConflict || !strings.Contains(disabled.Body.String(), "disabled") {
		t.Fatalf("disabled MCP connector started pairing: status=%d body=%s", disabled.Code, disabled.Body.String())
	}
	if _, err := registry.SetEnabled(t.Context(), app.DefaultOwnerID, app.DefaultOwnerID, "mcp", true, 0); err != nil {
		t.Fatal(err)
	}
	updated := ownerRequest(t, server.Handler(), http.MethodPatch, "/api/mcp-access/transports", `{"iscp_enabled":true,"lan_access_enabled":false,"expected_version":1}`)
	if updated.Code != http.StatusOK || !strings.Contains(updated.Body.String(), `"iscp_enabled":true`) || !strings.Contains(updated.Body.String(), `"version":2`) {
		t.Fatalf("ISCP transport update failed: status=%d body=%s", updated.Code, updated.Body.String())
	}
	stale := ownerRequest(t, server.Handler(), http.MethodPatch, "/api/mcp-access/transports", `{"iscp_enabled":false,"lan_access_enabled":true,"expected_version":1}`)
	if stale.Code != http.StatusConflict {
		t.Fatalf("stale MCP transport update returned %d: %s", stale.Code, stale.Body.String())
	}
	created := ownerRequest(t, server.Handler(), http.MethodPost, "/api/iscp-pairing/start", `{"display_name":"LocalMind gateway"}`)
	if created.Code != http.StatusCreated || !strings.Contains(created.Body.String(), "copy-once-signature") || created.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("pairing ticket was not returned copy-once: status=%d headers=%v body=%s", created.Code, created.Header(), created.Body.String())
	}
	listed := ownerRequest(t, server.Handler(), http.MethodGet, "/api/iscp-pairing/onboardings", "")
	if listed.Code != http.StatusOK || !strings.Contains(listed.Body.String(), "pairing-ticket") || strings.Contains(listed.Body.String(), "copy-once-signature") || strings.Contains(listed.Body.String(), `"signature"`) {
		t.Fatalf("onboarding list leaked or omitted receipt data: status=%d body=%s", listed.Code, listed.Body.String())
	}
	audits, _ := json.Marshal(mustGatewayListAudit(t, st, ""))
	if strings.Contains(string(audits), "copy-once-signature") {
		t.Fatalf("audit leaked Pairing Ticket: %s", audits)
	}
}

func TestMCPAccessAPIRequiresConnectorOptInAndReturnsSecretOnce(t *testing.T) {
	cfg := testConfig(t.TempDir())
	cfg.Gateway.APIToken = "owner-token"
	cfg.MCPAccess.LocalDomainID = "domain-a"
	st := store.NewMemoryStore()
	registry := connector.NewRegistry(cfg, st)
	if err := registry.Register(connector.Registration{
		Channel: "mcp", SetupKind: app.ConnectorSetupExternal, Binding: mcpaccess.ConnectorAdapter{},
		Provider: mcpaccess.NewProvider(st), ExternalManaged: true,
	}); err != nil {
		t.Fatal(err)
	}
	tools := toolhub.New(cfg, st)
	defer tools.Close()
	runtime := agent.NewRuntime(st, tools, policy.New(cfg), modelrouter.New(cfg), trace.NewWriter(cfg.Storage.TraceDir))
	server := New(cfg, st, tools, runtime, WithConnectorController(registry))

	ticketBody := `{"domain_id":"domain-a"}`
	disabled := ownerRequest(t, server.Handler(), http.MethodPost, "/api/mcp-access/tickets", ticketBody)
	tickets, err := st.ListMCPAccessTickets(t.Context(), "")
	if err != nil {
		t.Fatal(err)
	}
	if disabled.Code != http.StatusBadRequest || !strings.Contains(disabled.Body.String(), "disabled") || len(tickets) != 0 {
		t.Fatalf("disabled MCP connector issued a ticket: status=%d body=%s", disabled.Code, disabled.Body.String())
	}
	if _, err := registry.SetEnabled(t.Context(), app.DefaultOwnerID, app.DefaultOwnerID, "mcp", true, 0); err != nil {
		t.Fatal(err)
	}
	created := ownerRequest(t, server.Handler(), http.MethodPost, "/api/mcp-access/tickets", ticketBody)
	if created.Code != http.StatusCreated || strings.Contains(created.Body.String(), "secret_hash") || created.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("ticket response leaked its hash: status=%d body=%s", created.Code, created.Body.String())
	}
	var issued mcpaccess.IssuedTicket
	if err := json.Unmarshal(created.Body.Bytes(), &issued); err != nil || issued.Secret == "" || issued.Ticket.ID == "" {
		t.Fatalf("invalid issued ticket: %#v err=%v", issued, err)
	}
	stored, ok, _ := st.GetMCPAccessTicket(t.Context(), issued.Ticket.ID)
	if !ok || stored.SecretHash == "" || stored.SecretHash == issued.Secret {
		t.Fatalf("ticket was not stored hash-only: %#v ok=%v", stored, ok)
	}

	listed := ownerRequest(t, server.Handler(), http.MethodGet, "/api/mcp-access/tickets", "")
	if listed.Code != http.StatusOK || strings.Contains(listed.Body.String(), issued.Secret) || strings.Contains(listed.Body.String(), "secret_hash") || strings.Contains(listed.Body.String(), `"secret"`) {
		t.Fatalf("ticket list exposed secret material: status=%d body=%s", listed.Code, listed.Body.String())
	}

}

func TestMCPAccessRecordsCanBeDeletedIndividuallyAndTogether(t *testing.T) {
	cfg := testConfig(t.TempDir())
	cfg.Gateway.APIToken = "owner-token"
	st := store.NewMemoryStore()
	tools := toolhub.New(cfg, st)
	defer tools.Close()
	runtime := agent.NewRuntime(st, tools, policy.New(cfg), modelrouter.New(cfg), trace.NewWriter(cfg.Storage.TraceDir))
	server := New(cfg, st, tools, runtime)
	now := time.Now().UTC()
	saveTicket := func(ownerID, hash string, status app.MCPAccessStatus) app.MCPAccessTicket {
		ticket, err := st.SaveMCPAccessTicket(t.Context(), app.MCPAccessTicket{
			SchemaVersion: app.MCPAccessTicketSchemaVersion, OwnerID: ownerID, ActorID: ownerID, SecretHash: hash,
			DomainID: "domain-a", Scope: app.MCPAccessConversation, Status: status, MaxUses: 1,
			IssuedAt: now, ExpiresAt: now.Add(time.Hour),
		})
		if err != nil {
			t.Fatal(err)
		}
		return ticket
	}

	expired := saveTicket(app.DefaultOwnerID, "expired-record-hash", app.MCPAccessExpired)
	deletedTicket := ownerRequest(t, server.Handler(), http.MethodDelete, "/api/mcp-access/tickets/"+expired.ID, "")
	if deletedTicket.Code != http.StatusOK || strings.Contains(deletedTicket.Body.String(), "expired-record-hash") {
		t.Fatalf("expired ticket deletion failed or leaked its hash: status=%d body=%s", deletedTicket.Code, deletedTicket.Body.String())
	}
	if _, ok, _ := st.GetMCPAccessTicket(t.Context(), expired.ID); ok {
		t.Fatal("expired ticket remained after DELETE")
	}

	consumed := saveTicket(app.DefaultOwnerID, "individual-binding-hash", app.MCPAccessPending)
	binding, err := st.RedeemMCPAccessTicket(t.Context(), consumed.SecretHash, app.MCPPeerIdentity{
		DomainID: consumed.DomainID, DeviceID: "individual-device", KeyThumbprint: "individual-thumb", ISCPSessionID: "individual-iscp",
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	operation, _, err := st.CreateMCPOperation(t.Context(), app.MCPOperation{BindingID: binding.ID, IdempotencyKey: "individual-delete", Fingerprint: "individual-delete"})
	if err != nil {
		t.Fatal(err)
	}
	deletedBinding := ownerRequest(t, server.Handler(), http.MethodDelete, "/api/mcp-access/bindings/"+binding.ID, "")
	if deletedBinding.Code != http.StatusOK {
		t.Fatalf("binding deletion returned %d: %s", deletedBinding.Code, deletedBinding.Body.String())
	}
	if _, ok, _ := st.GetMCPBinding(t.Context(), binding.ID); ok {
		t.Fatal("binding remained after DELETE")
	}
	if _, ok, _ := st.GetMCPOperation(t.Context(), operation.ID); ok {
		t.Fatal("binding DELETE retained its operation")
	}

	other := saveTicket("owner-other", "other-owner-record-hash", app.MCPAccessExpired)
	forbidden := ownerRequest(t, server.Handler(), http.MethodDelete, "/api/mcp-access/tickets/"+other.ID, "")
	if forbidden.Code != http.StatusNotFound {
		t.Fatalf("cross-owner ticket deletion returned %d: %s", forbidden.Code, forbidden.Body.String())
	}
	bulkTicket := saveTicket(app.DefaultOwnerID, "bulk-binding-hash", app.MCPAccessPending)
	bulkBinding, err := st.RedeemMCPAccessTicket(t.Context(), bulkTicket.SecretHash, app.MCPPeerIdentity{
		DomainID: bulkTicket.DomainID, DeviceID: "bulk-device", KeyThumbprint: "bulk-thumb", ISCPSessionID: "bulk-iscp",
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	bulkOperation, _, err := st.CreateMCPOperation(t.Context(), app.MCPOperation{BindingID: bulkBinding.ID, IdempotencyKey: "bulk-delete", Fingerprint: "bulk-delete"})
	if err != nil {
		t.Fatal(err)
	}
	deletedAll := ownerRequest(t, server.Handler(), http.MethodDelete, "/api/mcp-access/records", "")
	if deletedAll.Code != http.StatusOK || !strings.Contains(deletedAll.Body.String(), `"deleted_tickets":2`) || !strings.Contains(deletedAll.Body.String(), `"deleted_bindings":1`) {
		t.Fatalf("bulk access-record deletion returned %d: %s", deletedAll.Code, deletedAll.Body.String())
	}
	remainingTickets, err := st.ListMCPAccessTickets(t.Context(), app.DefaultOwnerID)
	if err != nil {
		t.Fatal(err)
	}
	remainingBindings, err := st.ListMCPBindings(t.Context(), app.DefaultOwnerID)
	if err != nil {
		t.Fatal(err)
	}
	if len(remainingTickets) != 0 || len(remainingBindings) != 0 {
		t.Fatal("owner records remained after bulk DELETE")
	}
	if _, ok, _ := st.GetMCPOperation(t.Context(), bulkOperation.ID); ok {
		t.Fatal("bulk DELETE retained an operation")
	}
	if _, ok, _ := st.GetMCPAccessTicket(t.Context(), other.ID); !ok {
		t.Fatal("bulk DELETE removed another owner's record")
	}
	audits, _ := json.Marshal(mustGatewayListAudit(t, st, ""))
	for _, eventType := range []string{"mcp.access_ticket.deleted", "mcp.binding.deleted", "mcp.access_records.deleted"} {
		if !strings.Contains(string(audits), eventType) {
			t.Fatalf("deletion audit %q was not recorded: %s", eventType, audits)
		}
	}
}

func TestSuppressedCrossTargetResultStillUpdatesMCPApprovalState(t *testing.T) {
	cfg := testConfig(t.TempDir())
	st := store.NewMemoryStore()
	tools := toolhub.New(cfg, st)
	defer tools.Close()
	runtime := agent.NewRuntime(st, tools, policy.New(cfg), modelrouter.New(cfg), trace.NewWriter(cfg.Storage.TraceDir))
	server := New(cfg, st, tools, runtime)
	ref := app.MCPInvocationRef{
		InvocationID: "inv-cross-target", OperationID: "op-cross-target", BindingRef: "binding-cross-target",
		BindingRevision: 1, RequesterDeviceID: "device-cross-target",
	}
	_, created, err := st.CreateMCPOperation(t.Context(), app.MCPOperation{
		ID: ref.OperationID, BindingID: ref.BindingRef, IdempotencyKey: "cross-target", Fingerprint: "cross-target",
		Invocation: app.MCPInvocationContext{
			ID: ref.InvocationID, OperationID: ref.OperationID, BindingRef: ref.BindingRef,
			BindingRevision: ref.BindingRevision, RequesterDeviceID: ref.RequesterDeviceID, RunID: "run-cross-target",
		},
		State: app.MCPOperationRunning,
	})
	if err != nil || !created {
		t.Fatalf("create MCP operation: created=%v err=%v", created, err)
	}
	result := agent.Result{
		Run: app.AgentRun{ID: "run-cross-target"},
		WorkflowResult: &app.WorkflowResult{
			RunID: "run-cross-target", Status: app.WorkflowResultWaiting,
			Content:     app.MessageContent{Parts: []app.MessagePart{{Kind: app.MessagePartText, Text: "private workspace content"}}},
			ReturnRoute: app.ReturnRoute{Mode: app.ReturnNowhere}, MCP: &ref,
		},
	}
	receipt, err := server.deliverAgentResult(t.Context(), result)
	if err != nil || receipt != nil {
		t.Fatalf("suppressed result delivery = %#v, err=%v", receipt, err)
	}
	operation, _, _ := st.GetMCPOperation(t.Context(), ref.OperationID)
	if operation.State != app.MCPOperationApprovalRequired || operation.CompletedAt != nil ||
		strings.Contains(string(operation.Result), "private workspace content") {
		t.Fatalf("suppressed result did not safely update MCP approval state: %#v", operation)
	}
}

func TestValidateMCPApprovalRequiresLiveOperation(t *testing.T) {
	st := store.NewMemoryStore()
	server := &Server{store: st}
	ref := &app.MCPInvocationRef{OperationID: "operation-approval"}
	testSaveRun(st, app.AgentRun{ID: "run-approval", MessageContext: &app.MessageRunContext{MCP: ref}})
	operation, _, err := st.CreateMCPOperation(t.Context(), app.MCPOperation{
		ID: ref.OperationID, BindingID: "binding-a", IdempotencyKey: "approval", Fingerprint: "approval",
		Invocation: app.MCPInvocationContext{RunID: "run-approval"}, State: app.MCPOperationApprovalRequired,
	})
	if err != nil {
		t.Fatal(err)
	}
	approval := app.Approval{RunID: "run-approval"}
	if err := server.approvalService().CheckMCPOperation(t.Context(), approval); err != nil {
		t.Fatalf("live local approval was rejected: %v", err)
	}
	operation.State = app.MCPOperationCancelled
	if _, err := st.UpdateMCPOperation(t.Context(), operation, operation.Version); err != nil {
		t.Fatal(err)
	}
	if err := server.approvalService().CheckMCPOperation(t.Context(), approval); err == nil {
		t.Fatal("approval succeeded after the MCP operation became terminal")
	}
}

func TestWorkspaceApprovalPresentationUsesFrozenContextAndManagedSessionTitle(t *testing.T) {
	st := store.NewMemoryStore()
	session := storetest.MustCreateSessionWithScope(t, st, "AI · device-a", app.DefaultOwnerID, "", "mcp", false)
	server := &Server{store: st}
	approval := app.Approval{
		SessionID: session.ID,
		Tool:      toolspec.WorkspaceDataAccess,
		Arguments: map[string]any{
			"locators":   []any{map[string]any{"query": "quarterly report", "caption": "Latest report"}},
			"invocation": map[string]any{"requester_device_id": "untrusted-display-override"},
		},
		PolicyContext: &app.PolicyExecutionContext{
			PrincipalClass: app.PolicyPrincipalExternalMCPAI,
			ResourceClass:  app.PolicyResourceSparkClawWorkspaceData,
			AccessClass:    app.PolicyAccessWorkspaceDerivativeDisclosure,
			OutputClass:    app.PolicyOutputResponseMedia,
			ReturnRoute:    app.ReturnRoute{Mode: app.ReturnToSource, SourceEndpointID: "mcp:binding-a"},
		},
	}
	presentation, err := server.approvalPresentation(t.Context(), approval)
	if err != nil {
		t.Fatal(err)
	}
	if presentation == nil || presentation.Requester != session.Title || presentation.Requester == "untrusted-display-override" ||
		presentation.LocatorStatus != "unverified" || len(presentation.Locators) != 1 || presentation.Locators[0].Query != "quarterly report" ||
		presentation.AccessClass != app.PolicyAccessWorkspaceDerivativeDisclosure || presentation.OutputClass != app.PolicyOutputResponseMedia ||
		presentation.ReturnRoute.SourceEndpointID != "mcp:binding-a" || presentation.Scope != "single_operation" {
		t.Fatalf("workspace approval presentation did not preserve its display contract: %#v", presentation)
	}
}

func ownerRequest(t *testing.T, handler http.Handler, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	request.RemoteAddr = "127.0.0.1:44000"
	request.Header.Set("Authorization", "Bearer owner-token")
	if body != "" {
		request.Header.Set("Content-Type", "application/json")
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}
