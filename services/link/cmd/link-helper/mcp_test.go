package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Chiiz0/SparkClaw/services/link/contract"
)

// fakeLink answers mcp.dispatch the way the backend does, through the
// same JSON encoding the link frames use.
type fakeLink struct {
	mu    sync.Mutex
	calls []contract.MCPDispatchParams
	ops   []string
	fn    func(n int, p contract.MCPDispatchParams) (contract.MCPDispatchResult, error)
}

func (f *fakeLink) WaitReady(context.Context) error { return nil }

func (f *fakeLink) Request(_ context.Context, op string, params, out any) error {
	raw, err := json.Marshal(params)
	if err != nil {
		return err
	}
	var p contract.MCPDispatchParams
	if err := json.Unmarshal(raw, &p); err != nil {
		return err
	}
	f.mu.Lock()
	f.ops = append(f.ops, op)
	f.calls = append(f.calls, p)
	n := len(f.calls)
	f.mu.Unlock()
	result, err := f.fn(n, p)
	if err != nil {
		return err
	}
	b, _ := json.Marshal(result)
	return json.Unmarshal(b, out)
}

func runEndpoint(t *testing.T, l *fakeLink, input string) []map[string]any {
	t.Helper()
	var out bytes.Buffer
	e := newMCPEndpoint(l, &out, 30*time.Second)
	e.retryDelay = time.Millisecond
	if err := e.serve(context.Background(), strings.NewReader(input)); err != nil {
		t.Fatal(err)
	}
	var lines []map[string]any
	for _, line := range strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n") {
		if line == "" {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("output line is not JSON: %q", line)
		}
		lines = append(lines, m)
	}
	for _, op := range l.ops {
		if op != contract.OpMCPDispatch {
			t.Fatalf("op %s", op)
		}
	}
	return lines
}

func TestMCPEndpointRoundTrip(t *testing.T) {
	request := `{"jsonrpc":"2.0","id":7,"method":"tools/list","params":{}}`
	l := &fakeLink{fn: func(_ int, p contract.MCPDispatchParams) (contract.MCPDispatchResult, error) {
		if string(p.Message) != request {
			t.Errorf("message changed on the way: %s", p.Message)
		}
		// A response spread over lines still leaves as one line.
		return contract.MCPDispatchResult{Message: json.RawMessage("{\n  \"jsonrpc\": \"2.0\", \"id\": 7,\n  \"result\": {\"tools\": [{\"name\": \"sparkclaw.conversation.send\"}]}\n}")}, nil
	}}
	out := runEndpoint(t, l, "\n"+request+"\n")
	if len(out) != 1 || out[0]["id"] != float64(7) || out[0]["result"] == nil {
		t.Fatalf("output %v", out)
	}
	p := l.calls[0]
	if p.DeadlineMS != 30000 || !strings.HasPrefix(p.IdempotencyKey, "lh-") || p.Continue != nil {
		t.Fatalf("params %+v", p)
	}
}

func TestMCPEndpointNotificationHasNoOutput(t *testing.T) {
	l := &fakeLink{fn: func(_ int, p contract.MCPDispatchParams) (contract.MCPDispatchResult, error) {
		if p.IdempotencyKey != "" {
			t.Error("a notification carries no idempotency key")
		}
		return contract.MCPDispatchResult{}, nil
	}}
	failing := &fakeLink{fn: func(int, contract.MCPDispatchParams) (contract.MCPDispatchResult, error) {
		return contract.MCPDispatchResult{}, &contract.Error{Code: contract.CodeRevoked, Message: "revoked"}
	}}
	for _, link := range []*fakeLink{l, failing} {
		if out := runEndpoint(t, link, `{"jsonrpc":"2.0","method":"notifications/initialized"}`+"\n"); len(out) != 0 {
			t.Fatalf("notification answered: %v", out)
		}
	}
	// A response from the client (this server sends no requests) is dropped.
	if out := runEndpoint(t, l, `{"jsonrpc":"2.0","id":1,"result":{}}`+"\n"); len(out) != 0 || len(l.calls) != 1 {
		t.Fatalf("client response forwarded: %v", out)
	}
}

func TestMCPEndpointErrors(t *testing.T) {
	l := &fakeLink{fn: func(int, contract.MCPDispatchParams) (contract.MCPDispatchResult, error) {
		return contract.MCPDispatchResult{}, &contract.Error{Code: contract.CodeUnauthorized, Message: "MCP over the LAN path is disabled in Settings", Reason: "mcp_path_disabled"}
	}}
	out := runEndpoint(t, l, `{"jsonrpc":"2.0","id":"a","method":"tools/list"}`+"\n"+`not json`+"\n"+`[{"jsonrpc":"2.0","id":1,"method":"ping"}]`+"\n")
	if len(out) != 3 {
		t.Fatalf("output %v", out)
	}
	byID := map[string]map[string]any{}
	var nulls []map[string]any
	for _, m := range out {
		e, _ := m["error"].(map[string]any)
		if e == nil {
			t.Fatalf("not an error: %v", m)
		}
		if id, ok := m["id"].(string); ok {
			byID[id] = e
		} else if m["id"] == nil {
			nulls = append(nulls, e)
		}
	}
	linkErr := byID["a"]
	data, _ := linkErr["data"].(map[string]any)
	if linkErr["code"] != float64(rpcLinkError) || data["link_code"] != contract.CodeUnauthorized || data["reason"] != "mcp_path_disabled" || !strings.Contains(linkErr["message"].(string), "disabled") {
		t.Fatalf("link error %v", linkErr)
	}
	codes := map[float64]bool{}
	for _, e := range nulls {
		codes[e["code"].(float64)] = true
	}
	if !codes[rpcParseError] || !codes[rpcInvalidRequest] {
		t.Fatalf("parse and batch errors %v", nulls)
	}
	if len(l.calls) != 1 {
		t.Fatalf("invalid input reached the link: %d calls", len(l.calls))
	}
}

// A retryable failure is sent again with the same idempotency key, so a
// tools/call whose reply was lost returns its original operation.
func TestMCPEndpointRetriesWithSameKey(t *testing.T) {
	l := &fakeLink{fn: func(n int, p contract.MCPDispatchParams) (contract.MCPDispatchResult, error) {
		if n == 1 {
			return contract.MCPDispatchResult{}, &contract.Error{Code: contract.CodeBackendUnavailable, Message: "connection lost before the reply", Retryable: true}
		}
		return contract.MCPDispatchResult{Message: json.RawMessage(`{"jsonrpc":"2.0","id":3,"result":{"content":[]}}`)}, nil
	}}
	out := runEndpoint(t, l, `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"sparkclaw.conversation.send","arguments":{"text":"hi"}}}`+"\n")
	if len(out) != 1 || out[0]["result"] == nil || len(l.calls) != 2 || l.calls[0].IdempotencyKey != l.calls[1].IdempotencyKey {
		t.Fatalf("retry %v calls=%+v", out, l.calls)
	}
	// Two endpoints (two MCP sessions) never share keys for the same id.
	other := newMCPEndpoint(l, &bytes.Buffer{}, 0)
	mine := newMCPEndpoint(l, &bytes.Buffer{}, 0)
	if other.nonce == mine.nonce {
		t.Fatal("nonce reused")
	}
}

// A response larger than a frame is read piece by piece and reassembled.
func TestMCPEndpointReassemblesParts(t *testing.T) {
	body := []byte(`{"jsonrpc":"2.0","id":9,"result":{"blob":"` + strings.Repeat("x", 700*1024) + `"}}`)
	sum := sha256.Sum256(body)
	piece := func(off int64) contract.MCPDispatchResult {
		end := min(off+contract.MaxChunkBytes, int64(len(body)))
		return contract.MCPDispatchResult{Part: &contract.MCPResponsePart{ResponseID: "r1", Size: int64(len(body)), SHA256: hex.EncodeToString(sum[:]), Offset: off, Data: base64.StdEncoding.EncodeToString(body[off:end]), EOF: end == int64(len(body))}}
	}
	l := &fakeLink{fn: func(_ int, p contract.MCPDispatchParams) (contract.MCPDispatchResult, error) {
		if p.Continue == nil {
			return piece(0), nil
		}
		if p.Continue.ResponseID != "r1" || len(p.Message) != 0 {
			t.Errorf("continue %+v", p)
		}
		return piece(p.Continue.Offset), nil
	}}
	var out bytes.Buffer
	e := newMCPEndpoint(l, &out, 0)
	if err := e.serve(context.Background(), strings.NewReader(`{"jsonrpc":"2.0","id":9,"method":"tools/call","params":{}}`+"\n")); err != nil {
		t.Fatal(err)
	}
	if got := bytes.TrimSuffix(out.Bytes(), []byte("\n")); !bytes.Equal(got, body) {
		t.Fatalf("reassembled %d bytes, want %d", len(got), len(body))
	}
	if len(l.calls) != 3 {
		t.Fatalf("%d calls", len(l.calls))
	}

	// A damaged reassembly becomes a JSON-RPC error, never partial output.
	bad := &fakeLink{fn: func(_ int, p contract.MCPDispatchParams) (contract.MCPDispatchResult, error) {
		r := piece(0)
		if p.Continue != nil {
			r = piece(p.Continue.Offset)
		}
		r.Part.SHA256 = "00"
		return r, nil
	}}
	got := runEndpoint(t, bad, `{"jsonrpc":"2.0","id":10,"method":"tools/call","params":{}}`+"\n")
	if len(got) != 1 || got[0]["error"] == nil {
		t.Fatalf("damaged response %v", got)
	}
}

// Requests are served concurrently and each answer carries its own id.
func TestMCPEndpointConcurrent(t *testing.T) {
	l := &fakeLink{fn: func(_ int, p contract.MCPDispatchParams) (contract.MCPDispatchResult, error) {
		var head rpcHead
		_ = json.Unmarshal(p.Message, &head)
		return contract.MCPDispatchResult{Message: json.RawMessage(`{"jsonrpc":"2.0","id":` + string(head.ID) + `,"result":{}}`)}, nil
	}}
	var in strings.Builder
	for i := 0; i < 20; i++ {
		in.WriteString(`{"jsonrpc":"2.0","id":` + strconv.Itoa(i) + `,"method":"ping"}` + "\n")
	}
	out := runEndpoint(t, l, in.String())
	seen := map[float64]bool{}
	for _, m := range out {
		seen[m["id"].(float64)] = true
	}
	if len(out) != 20 || len(seen) != 20 {
		t.Fatalf("%d answers, %d ids", len(out), len(seen))
	}
}
