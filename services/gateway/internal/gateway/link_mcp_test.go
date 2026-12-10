package gateway

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/connector"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/link"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/mcpaccess"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/modelrouter"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/policy"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/trace"
	"github.com/Chiiz0/SparkClaw/services/link/contract"
	"github.com/Chiiz0/SparkClaw/services/link/linkclient"
)

const linkMCPTestDomain = "sparkclaw-local"

// newLinkMCPBackend is a link backend whose MCP connector is enabled with
// LAN access on and ISCP access off.
func newLinkMCPBackend(t *testing.T) (*linkTestBackend, *store.MemoryStore, *connector.Registry) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cfg := testConfig(root)
	cfg.Gateway.DeploymentID = "test-deployment"
	cfg.MCPAccess.LocalDomainID = linkMCPTestDomain
	st := store.NewMemoryStore()
	registry := connector.NewRegistry(cfg, st)
	if err := registry.Register(connector.Registration{
		Channel: "mcp", SetupKind: app.ConnectorSetupExternal, Binding: mcpaccess.ConnectorAdapter{},
		Provider: mcpaccess.NewProvider(st), ExternalManaged: true,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := registry.SetEnabled(t.Context(), app.DefaultOwnerID, app.DefaultOwnerID, "mcp", true, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := registry.SetMCPTransports(t.Context(), app.DefaultOwnerID, app.DefaultOwnerID, false, true, 1); err != nil {
		t.Fatal(err)
	}
	tools := toolhub.New(cfg, st)
	t.Cleanup(func() { _ = tools.Close() })
	runtime := agent.NewRuntime(st, tools, policy.New(cfg), modelrouter.New(cfg), trace.NewWriter(cfg.Storage.TraceDir))
	s := New(cfg, st, tools, runtime, WithConnectorController(registry))
	return startLinkTestBackend(t, s), st, registry
}

func linkMCPCall(t *testing.T, ctx context.Context, c *linkclient.Client, message string) (json.RawMessage, error) {
	t.Helper()
	var out contract.MCPDispatchResult
	if err := c.Request(ctx, contract.OpMCPDispatch, contract.MCPDispatchParams{Message: json.RawMessage(message), DeadlineMS: 30000}, &out); err != nil {
		return nil, err
	}
	if out.Part != nil {
		t.Fatalf("unexpected large response %+v", out.Part)
	}
	return out.Message, nil
}

func wantClassRefusal(t *testing.T, err error, what string) {
	t.Helper()
	cerr := contract.AsError(err)
	if err == nil || cerr.Code != contract.CodeUnsupportedCapability || cerr.Reason != contract.ReasonClassNotAllowed {
		t.Fatalf("%s: want class refusal, got %v", what, err)
	}
}

func TestLinkMCPDispatchServiceDevice(t *testing.T) {
	b, st, registry := newLinkMCPBackend(t)
	service, dev, rec, _ := newLinkTestDevice(t, b, contract.ClassService, contract.Conditions{Attachments: true, BrowserSurface: true})
	rec.DomainID = "dom_test"
	rec.Fingerprint = dev.Identity.PublicKey.KID
	phone, _, phoneRec, _ := newLinkTestDevice(t, b, contract.ClassPhone, contract.Conditions{Attachments: true, Screen: contract.ScreenSmall})
	writeLinkDirectory(t, b.stateDir, rec, phoneRec)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	for _, c := range []*linkclient.Client{service, phone} {
		c.Start(ctx)
		defer c.Close()
		if err := c.WaitReady(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if service.Path() != linkclient.PathLAN {
		t.Fatal("expected the LAN path")
	}
	hello := service.Hello()
	if !slices.Equal(hello.Features, []string{contract.OpDeviceDescribe, contract.OpMCPDispatch, contract.OpPing}) || hello.Principal.Class != contract.ClassService || len(hello.Reverse) != 0 {
		t.Fatalf("service hello %+v", hello)
	}
	var described contract.DeviceDescribeResult
	if err := service.Request(ctx, contract.OpDeviceDescribe, nil, &described); err != nil || len(described.Domains) != 0 || len(described.Features) != 3 {
		t.Fatalf("service describe %+v %v", described, err)
	}
	if err := service.Request(ctx, contract.OpPing, nil, nil); err != nil {
		t.Fatal(err)
	}

	// Conversation, approval, object, projection and domain operations are
	// refused for a service; mcp.dispatch is refused for a client.
	wantClassRefusal(t, service.Request(ctx, contract.OpMessageSend, contract.MessageSendParams{SessionID: "s", ClientMessageID: "m", Content: "hi"}, nil), "message.send")
	wantClassRefusal(t, service.Request(ctx, contract.OpSessionCreate, contract.SessionCreateParams{Title: "x", ClientRequestID: "r"}, nil), "session.create")
	wantClassRefusal(t, service.Request(ctx, contract.OpApprovalList, nil, nil), "approval.list")
	wantClassRefusal(t, service.Request(ctx, contract.OpObjectDescribe, contract.ObjectReadParams{ObjectID: "o"}, nil), "object.describe")
	wantClassRefusal(t, service.Request(ctx, contract.OpProjectionSnapshot, nil, nil), "projection.snapshot")
	wantClassRefusal(t, service.Request(ctx, contract.OpDomainCall, contract.DomainCallParams{Domain: "presentation", Method: "presentation.ready"}, nil), "domain.call")
	wantClassRefusal(t, phone.Request(ctx, contract.OpMCPDispatch, contract.MCPDispatchParams{Message: json.RawMessage(`{"jsonrpc":"2.0","id":1,"method":"ping"}`)}, nil), "phone mcp.dispatch")

	// Before a binding, MCP refuses in JSON-RPC, inside a successful call.
	unbound, err := linkMCPCall(t, ctx, service, `{"jsonrpc":"2.0","id":"l-1","method":"tools/list","params":{}}`)
	if err != nil || !strings.Contains(string(unbound), `"code":-32003`) || !strings.Contains(string(unbound), `"id":"l-1"`) {
		t.Fatalf("unbound tools/list %s %v", unbound, err)
	}

	issued, err := b.server.mcpAccess.IssueTicket(ctx, app.DefaultOwnerID, app.DefaultOwnerID, mcpaccess.IssueTicketRequest{DomainID: linkMCPTestDomain}, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	redeemed, err := linkMCPCall(t, ctx, service, `{"jsonrpc":"2.0","id":1,"method":"sparkclaw/access/redeem","params":{"ticket":"`+issued.Secret+`"}}`)
	if err != nil || !strings.Contains(string(redeemed), `"binding"`) {
		t.Fatalf("redeem %s %v", redeemed, err)
	}
	// Identity mapping: the configured MCP domain, the device, its console
	// fingerprint and the link connection.
	bindings, err := st.ListMCPBindings(ctx, app.DefaultOwnerID)
	if err != nil || len(bindings) != 1 {
		t.Fatalf("bindings %+v %v", bindings, err)
	}
	bound := bindings[0]
	if bound.DomainID != linkMCPTestDomain || bound.RequesterDeviceID != dev.Identity.DeviceID || bound.RequesterKeyThumbprint != rec.Fingerprint || !strings.HasPrefix(bound.LatestISCPSessionID, "lc_") {
		t.Fatalf("binding identity %+v", bound)
	}
	conns := b.server.link.service.Connections(dev.Identity.DeviceID)
	if len(conns) != 1 || conns[0].ID != bound.LatestISCPSessionID {
		t.Fatalf("binding session %s is not the link connection", bound.LatestISCPSessionID)
	}

	initialized, err := linkMCPCall(t, ctx, service, `{"jsonrpc":"2.0","id":2,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"localmind-test","version":"1"}}}`)
	if err != nil || !strings.Contains(string(initialized), `"name":"sparkclaw-conversation-mcp"`) {
		t.Fatalf("initialize %s %v", initialized, err)
	}
	var notified contract.MCPDispatchResult
	if err := service.Request(ctx, contract.OpMCPDispatch, contract.MCPDispatchParams{Message: json.RawMessage(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)}, &notified); err != nil || len(notified.Message) != 0 || notified.Part != nil {
		t.Fatalf("notification %+v %v", notified, err)
	}
	listed, err := linkMCPCall(t, ctx, service, `{"jsonrpc":"2.0","id":"l-2","method":"tools/list","params":{}}`)
	if err != nil {
		t.Fatal(err)
	}
	var rpc struct {
		JSONRPC string          `json:"jsonrpc"`
		ID      json.RawMessage `json:"id"`
		Result  struct {
			Tools []mcpaccess.Tool `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal(listed, &rpc); err != nil || rpc.JSONRPC != "2.0" || string(rpc.ID) != `"l-2"` {
		t.Fatalf("tools/list %s %v", listed, err)
	}
	var names []string
	for _, tool := range rpc.Result.Tools {
		names = append(names, tool.Name)
	}
	if !slices.Contains(names, "sparkclaw.conversation.send") || !slices.Contains(names, "sparkclaw.operation.get") {
		t.Fatalf("tools %v", names)
	}

	// Invalid messages are refused before MCP sees them.
	if err := service.Request(ctx, contract.OpMCPDispatch, contract.MCPDispatchParams{Message: json.RawMessage(`[1]`)}, nil); contract.AsError(err).Code != contract.CodeInvalidRequest {
		t.Fatalf("array message: %v", err)
	}
	if err := service.Request(ctx, contract.OpMCPDispatch, contract.MCPDispatchParams{Message: json.RawMessage(`{"jsonrpc":"2.0","id":1,"method":"ping"}`), DeadlineMS: contract.MCPMaxDeadlineMS + 1}, nil); contract.AsError(err).Code != contract.CodeInvalidRequest {
		t.Fatalf("long deadline: %v", err)
	}

	// The Settings switch of the path the call arrives on applies.
	if _, err := registry.SetMCPTransports(ctx, app.DefaultOwnerID, app.DefaultOwnerID, true, false, 2); err != nil {
		t.Fatal(err)
	}
	_, err = linkMCPCall(t, ctx, service, `{"jsonrpc":"2.0","id":3,"method":"ping"}`)
	if cerr := contract.AsError(err); err == nil || cerr.Code != contract.CodeUnauthorized || cerr.Reason != linkMCPPathDisabled {
		t.Fatalf("LAN switch off: %v", err)
	}
}

// domain.call methods declare their classes; the Gateway refuses the rest
// and device.describe lists only the domains the class reaches.
func TestLinkDomainMethodClasses(t *testing.T) {
	b := newLinkTestBackend(t)
	s := b.server
	registerLinkDomain("classtest", map[string]linkDomainMethod{
		"classtest.service": {Classes: []string{contract.ClassService}, Call: func(context.Context, *Server, *link.Request, json.RawMessage) (any, error) {
			return map[string]bool{"ok": true}, nil
		}},
	})
	t.Cleanup(func() {
		linkDomainsMu.Lock()
		delete(linkDomains, "classtest")
		linkDomainsMu.Unlock()
	})
	call := func(class, method string) error {
		params, _ := json.Marshal(contract.DomainCallParams{Domain: strings.Split(method, ".")[0], Method: method})
		_, err := s.linkDomainCall(context.Background(), &link.Request{Principal: link.Principal{Principal: contract.Principal{OwnerID: app.DefaultOwnerID, DeviceID: "dev-" + class, Class: class}}, Op: contract.OpDomainCall, Params: params})
		return err
	}
	for _, class := range []string{contract.ClassService, "", "sparkclaw"} {
		wantClassRefusal(t, call(class, "presentation.ready"), class+" presentation.ready")
	}
	for _, class := range contract.ClientClasses {
		if err := call(class, "presentation.ready"); err != nil {
			t.Fatalf("%s presentation.ready: %v", class, err)
		}
		wantClassRefusal(t, call(class, "classtest.service"), class+" classtest.service")
	}
	if err := call(contract.ClassService, "classtest.service"); err != nil {
		t.Fatal(err)
	}
	if got := s.linkDomainNames(contract.ClassService); !slices.Equal(got, []string{"classtest"}) {
		t.Fatalf("service domains %v", got)
	}
	if got := s.linkDomainNames(contract.ClassPhone); slices.Contains(got, "classtest") || !slices.Contains(got, "presentation") {
		t.Fatalf("phone domains %v", got)
	}
}

// A response larger than one frame is read in pieces, by its device only,
// and expires after its last read.
func TestLinkMCPLargeResponseParts(t *testing.T) {
	parts := newLinkMCPParts()
	now := time.Now()
	parts.now = func() time.Time { return now }
	body := bytes.Repeat([]byte(`{"x":"大"}`), 70000) // ~770 KiB
	first, err := parts.put("svc", body)
	if err != nil || first.Part == nil || first.Message != nil || first.Part.Offset != 0 || first.Part.EOF {
		t.Fatalf("first part %+v %v", first, err)
	}
	sum := sha256.Sum256(body)
	if first.Part.Size != int64(len(body)) || first.Part.SHA256 != hex.EncodeToString(sum[:]) {
		t.Fatalf("part header %+v", first.Part)
	}
	if _, err := parts.read("other", contract.MCPContinue{ResponseID: first.Part.ResponseID}); contract.AsError(err).Code != contract.CodeNotFound {
		t.Fatalf("another device read it: %v", err)
	}
	var got []byte
	part := first.Part
	for {
		raw, err := base64.StdEncoding.DecodeString(part.Data)
		if err != nil || len(raw) > contract.MaxChunkBytes {
			t.Fatalf("piece at %d: %d bytes %v", part.Offset, len(raw), err)
		}
		frame, err := contract.Success("c1", contract.MCPDispatchResult{Part: part})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := contract.Encode(frame); err != nil {
			t.Fatalf("piece does not fit a frame: %v", err)
		}
		got = append(got, raw...)
		if part.EOF {
			break
		}
		next, err := parts.read("svc", contract.MCPContinue{ResponseID: part.ResponseID, Offset: int64(len(got))})
		if err != nil {
			t.Fatal(err)
		}
		part = next.Part
	}
	if !bytes.Equal(got, body) {
		t.Fatal("reassembled response differs")
	}
	// The last piece can be read again until the response expires.
	if _, err := parts.read("svc", contract.MCPContinue{ResponseID: part.ResponseID, Offset: part.Offset}); err != nil {
		t.Fatal(err)
	}
	now = now.Add(linkMCPPartTTL)
	if _, err := parts.read("svc", contract.MCPContinue{ResponseID: part.ResponseID}); contract.AsError(err).Code != contract.CodeNotFound {
		t.Fatalf("expired response read: %v", err)
	}
	// A device holds a bounded number of large responses.
	var ids []string
	for i := 0; i < linkMCPPartsPerDevice+2; i++ {
		now = now.Add(time.Second)
		r, _ := parts.put("svc", body)
		ids = append(ids, r.Part.ResponseID)
	}
	if _, err := parts.read("svc", contract.MCPContinue{ResponseID: ids[0]}); err == nil {
		t.Fatal("the oldest response was kept beyond the bound")
	}
	if _, err := parts.read("svc", contract.MCPContinue{ResponseID: ids[len(ids)-1]}); err != nil {
		t.Fatal(err)
	}
}
