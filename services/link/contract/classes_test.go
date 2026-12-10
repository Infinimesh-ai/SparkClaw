package contract_test

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/Chiiz0/SparkClaw/services/link/contract"
)

// Every operation and every class: the service class reaches only ping,
// device.describe and mcp.dispatch; the clients reach everything else, as
// before, and never mcp.dispatch.
func TestOperationClasses(t *testing.T) {
	serviceOps := []string{contract.OpPing, contract.OpDeviceDescribe, contract.OpMCPDispatch}
	classes := []string{contract.ClassDesktop, contract.ClassPhone, contract.ClassWatch, contract.ClassService, "", "sparkclaw", "unknown"}
	for _, op := range contract.Operations() {
		for _, class := range classes {
			var want bool
			switch {
			case class == contract.ClassService:
				want = slices.Contains(serviceOps, op.Name)
			case contract.ClientClass(class):
				want = op.Name != contract.OpMCPDispatch
			}
			if got := op.AllowsClass(class); got != want {
				t.Errorf("%s for class %q: got %v, want %v", op.Name, class, got, want)
			}
			if got := slices.Contains(op.AllowedClasses(), class); got != want {
				t.Errorf("%s AllowedClasses for %q: got %v, want %v", op.Name, class, got, want)
			}
		}
	}
	mcp, ok := contract.LookupOperation(contract.OpMCPDispatch)
	if !ok || !mcp.Mutation || mcp.DuplexOnly || mcp.Requires != (contract.Requirement{}) {
		t.Fatalf("mcp.dispatch definition %+v", mcp)
	}
}

func TestAvailableByClass(t *testing.T) {
	all := contract.Conditions{BrowserSurface: true, Attachments: true, Microphone: true, Screen: contract.ScreenLarge}
	for _, profile := range []string{contract.ProfileDuplex, contract.ProfilePull} {
		got := contract.Available(contract.ClassService, all, profile)
		if want := []string{contract.OpDeviceDescribe, contract.OpMCPDispatch, contract.OpPing}; !slices.Equal(got, want) {
			t.Errorf("service %s: %v", profile, got)
		}
		for _, class := range contract.ClientClasses {
			got := contract.Available(class, all, profile)
			if slices.Contains(got, contract.OpMCPDispatch) || !slices.Contains(got, contract.OpMessageSend) || !slices.Contains(got, contract.OpDomainCall) {
				t.Errorf("%s %s: %v", class, profile, got)
			}
		}
		if got := contract.Available("", all, profile); len(got) != 0 {
			t.Errorf("no class must reach nothing, got %v", got)
		}
	}
	if !contract.ValidClass(contract.ClassService) || contract.ClientClass(contract.ClassService) || contract.ValidClass("sparkclaw") {
		t.Fatal("class predicates")
	}
}

// The JSON-RPC message travels unchanged, byte for byte.
func TestMCPDispatchPayload(t *testing.T) {
	msg := json.RawMessage(`{"jsonrpc":"2.0","id":"a-1","method":"tools/call","params":{"name":"x","arguments":{"text":"你好"}}}`)
	f, err := contract.Request("c1", contract.OpMCPDispatch, contract.MCPDispatchParams{Message: msg, DeadlineMS: 30000, IdempotencyKey: "k"})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := contract.Encode(f)
	if err != nil {
		t.Fatal(err)
	}
	back, err := contract.Decode(raw)
	if err != nil {
		t.Fatal(err)
	}
	var p contract.MCPDispatchParams
	if err := contract.DecodeParams(back.Params, &p); err != nil {
		t.Fatal(err)
	}
	if string(p.Message) != string(msg) || p.DeadlineMS != 30000 || p.IdempotencyKey != "k" || p.Continue != nil {
		t.Fatalf("params %+v", p)
	}
	var empty contract.MCPDispatchResult
	if b, _ := json.Marshal(empty); string(b) != "{}" {
		t.Fatalf("notification result %s", b)
	}
}
