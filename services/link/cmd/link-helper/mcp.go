package main

// The local MCP endpoint (docs/architecture-refactor-plan.md 6.1.1). An MCP
// client such as LocalMind starts link-helper as an ordinary stdio MCP
// server; link-helper carries every JSON-RPC message, unchanged, to the
// backend with mcp.dispatch over the link layer, which picks the LAN or the
// ISCP Relay and switches between them as the network changes. The MCP
// client never sees the link protocol.

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/Chiiz0/SparkClaw/services/link/contract"
	"github.com/Chiiz0/SparkClaw/services/link/devicestate"
	"github.com/Chiiz0/SparkClaw/services/link/linkclient"
)

// mcpLink is the part of the link client the endpoint uses.
type mcpLink interface {
	WaitReady(ctx context.Context) error
	Request(ctx context.Context, op string, params, out any) error
}

// JSON-RPC error codes the endpoint answers with itself.
const (
	rpcParseError     = -32700
	rpcInvalidRequest = -32600
	// rpcLinkError is a failure of the link call carrying the message
	// (backend unreachable, device revoked, path disabled in Settings).
	rpcLinkError = -32000
)

// mcpEndpoint serves newline-delimited JSON-RPC on one reader and writer.
type mcpEndpoint struct {
	link mcpLink
	out  io.Writer
	logf func(format string, args ...any)
	// deadline is sent as deadline_ms; zero leaves the backend's default.
	deadline time.Duration
	// wait bounds one message, retries included.
	wait time.Duration
	// retryDelay grows by itself between attempts of a retryable failure.
	retryDelay time.Duration
	// nonce names this process's idempotency keys, so a JSON-RPC id that
	// a later MCP session reuses never replays an older operation.
	nonce string

	outMu sync.Mutex
}

func newMCPEndpoint(l mcpLink, out io.Writer, deadline time.Duration) *mcpEndpoint {
	var b [16]byte
	_, _ = rand.Read(b[:])
	wait := 90 * time.Second
	if deadline > 0 {
		wait = deadline + 30*time.Second
	}
	return &mcpEndpoint{link: l, out: out, deadline: deadline, wait: wait, retryDelay: time.Second, nonce: hex.EncodeToString(b[:]), logf: func(string, ...any) {}}
}

// serve reads messages until in ends, answering each as it completes.
func (e *mcpEndpoint) serve(ctx context.Context, in io.Reader) error {
	sc := bufio.NewScanner(in)
	// A message travels in one link frame.
	sc.Buffer(make([]byte, 64*1024), contract.MaxFrameBytes)
	var wg sync.WaitGroup
	defer wg.Wait()
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		msg := append([]byte(nil), line...)
		wg.Add(1)
		go func() {
			defer wg.Done()
			e.handle(ctx, msg)
		}()
	}
	if err := sc.Err(); err != nil {
		if errors.Is(err, bufio.ErrTooLong) {
			e.writeError(json.RawMessage("null"), rpcInvalidRequest, "message is larger than one link frame", nil)
		}
		return err
	}
	return nil
}

type rpcHead struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
}

func (e *mcpEndpoint) handle(ctx context.Context, msg []byte) {
	if msg[0] != '{' {
		// MCP has no batches; anything but one object is refused.
		if json.Valid(msg) {
			e.writeError(json.RawMessage("null"), rpcInvalidRequest, "a message is one JSON-RPC object", nil)
		} else {
			e.writeError(json.RawMessage("null"), rpcParseError, "parse error", nil)
		}
		return
	}
	var head rpcHead
	if err := json.Unmarshal(msg, &head); err != nil {
		e.writeError(json.RawMessage("null"), rpcParseError, "parse error", nil)
		return
	}
	notification := len(head.ID) == 0
	if head.Method == "" {
		// A response from the client: this server sends no requests.
		return
	}
	params := contract.MCPDispatchParams{Message: msg, DeadlineMS: e.deadline.Milliseconds()}
	if !notification {
		sum := sha256.Sum256(append([]byte(e.nonce+"\x00"), head.ID...))
		params.IdempotencyKey = "lh-" + base64.RawURLEncoding.EncodeToString(sum[:])
	}
	rctx, cancel := context.WithTimeout(ctx, e.wait)
	defer cancel()
	response, err := e.dispatch(rctx, params)
	if notification {
		if err != nil {
			e.logf("link-helper: notification %s not delivered: %v", head.Method, err)
		}
		return
	}
	if err != nil {
		cerr := contract.AsError(err)
		code := rpcLinkError
		if cerr.Code == contract.CodeInvalidRequest || cerr.Code == contract.CodeTooLarge {
			code = rpcInvalidRequest
		}
		data := map[string]any{"link_code": cerr.Code}
		if cerr.Reason != "" {
			data["reason"] = cerr.Reason
		}
		if cerr.Retryable {
			data["retryable"] = true
		}
		e.writeError(head.ID, code, cerr.Error(), data)
		return
	}
	if len(response) == 0 {
		e.writeError(head.ID, rpcLinkError, "the backend sent no response", nil)
		return
	}
	e.writeLine(response)
}

// dispatch sends one message and returns the JSON-RPC response (empty for
// a notification). A retryable failure is sent again with the same
// idempotency key while time remains, so a tools/call whose reply was lost
// returns its original operation.
func (e *mcpEndpoint) dispatch(ctx context.Context, params contract.MCPDispatchParams) (json.RawMessage, error) {
	var last error
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return nil, last
			case <-time.After(time.Duration(attempt) * e.retryDelay):
			}
		}
		if err := e.link.WaitReady(ctx); err != nil {
			if last == nil {
				last = err
			}
			return nil, last
		}
		var out contract.MCPDispatchResult
		err := e.link.Request(ctx, contract.OpMCPDispatch, params, &out)
		if err == nil {
			if out.Part != nil {
				return e.readParts(ctx, *out.Part)
			}
			return out.Message, nil
		}
		last = err
		if !contract.AsError(err).Retryable || ctx.Err() != nil {
			return nil, err
		}
	}
	return nil, last
}

// readParts reassembles a response that came in pieces.
func (e *mcpEndpoint) readParts(ctx context.Context, part contract.MCPResponsePart) (json.RawMessage, error) {
	if part.Size <= 0 || part.Size > 64<<20 {
		return nil, &contract.Error{Code: contract.CodeInternal, Message: "the response has an invalid size"}
	}
	buf := make([]byte, 0, part.Size)
	for {
		if part.Offset != int64(len(buf)) {
			return nil, &contract.Error{Code: contract.CodeInternal, Message: "the response piece is out of order"}
		}
		raw, err := base64.StdEncoding.DecodeString(part.Data)
		if err != nil {
			return nil, &contract.Error{Code: contract.CodeInternal, Message: "the response piece is damaged"}
		}
		buf = append(buf, raw...)
		if int64(len(buf)) > part.Size {
			return nil, &contract.Error{Code: contract.CodeInternal, Message: "the response is longer than announced"}
		}
		if part.EOF {
			break
		}
		next, err := e.readPart(ctx, contract.MCPContinue{ResponseID: part.ResponseID, Offset: int64(len(buf))})
		if err != nil {
			return nil, err
		}
		part = next
	}
	sum := sha256.Sum256(buf)
	if int64(len(buf)) != part.Size || hex.EncodeToString(sum[:]) != part.SHA256 {
		return nil, &contract.Error{Code: contract.CodeInternal, Message: "the reassembled response does not match its digest"}
	}
	return buf, nil
}

func (e *mcpEndpoint) readPart(ctx context.Context, c contract.MCPContinue) (contract.MCPResponsePart, error) {
	var last error
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			if err := e.link.WaitReady(ctx); err != nil {
				return contract.MCPResponsePart{}, last
			}
		}
		var out contract.MCPDispatchResult
		err := e.link.Request(ctx, contract.OpMCPDispatch, contract.MCPDispatchParams{Continue: &c}, &out)
		if err == nil {
			if out.Part == nil {
				return contract.MCPResponsePart{}, &contract.Error{Code: contract.CodeInternal, Message: "the backend sent no response piece"}
			}
			return *out.Part, nil
		}
		last = err
		if !contract.AsError(err).Retryable || ctx.Err() != nil {
			break
		}
	}
	return contract.MCPResponsePart{}, last
}

func (e *mcpEndpoint) writeError(id json.RawMessage, code int, message string, data any) {
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	type rpcError struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    any    `json:"data,omitempty"`
	}
	raw, err := json.Marshal(struct {
		JSONRPC string          `json:"jsonrpc"`
		ID      json.RawMessage `json:"id"`
		Error   rpcError        `json:"error"`
	}{"2.0", id, rpcError{code, message, data}})
	if err != nil {
		return
	}
	e.writeLine(raw)
}

// writeLine writes one message on one line.
func (e *mcpEndpoint) writeLine(raw []byte) {
	var b bytes.Buffer
	if err := json.Compact(&b, raw); err != nil {
		e.logf("link-helper: the backend sent an invalid JSON-RPC response")
		return
	}
	b.WriteByte('\n')
	e.outMu.Lock()
	defer e.outMu.Unlock()
	_, _ = e.out.Write(b.Bytes())
}

// openServiceLink opens the link client of a device that joined as a
// service. It uses the pull profile: the backend pushes nothing to it.
func openServiceLink(ctx context.Context, dir, name string) (*linkclient.Client, error) {
	st, _, err := devicestate.Load(dir)
	if err != nil {
		return nil, fmt.Errorf("no membership in %s; join first with mcp-join: %w", dir, err)
	}
	if st.Class != contract.ClassService {
		return nil, fmt.Errorf("this device joined as a %s; the MCP endpoint needs a service device (mcp-join)", st.Class)
	}
	if name == "" {
		name = st.Name
	}
	opts, err := devicestate.Options(ctx, dir, contract.Device{Class: contract.ClassService, Name: name, App: "link-helper"})
	if err != nil {
		return nil, err
	}
	opts.Profile = contract.ProfilePull
	c, err := linkclient.New(opts)
	if err != nil {
		return nil, err
	}
	c.Start(ctx)
	return c, nil
}

// runMCP serves the local MCP endpoint on stdin/stdout. Diagnostics go to
// stderr; stdout carries only JSON-RPC.
func runMCP(dir, name string, deadline time.Duration) int {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c, err := openServiceLink(ctx, dir, name)
	if err != nil {
		fmt.Fprintln(os.Stderr, "link-helper:", err)
		return 1
	}
	defer c.Close()
	e := newMCPEndpoint(c, os.Stdout, deadline)
	e.logf = func(format string, args ...any) { fmt.Fprintf(os.Stderr, format+"\n", args...) }
	if err := e.serve(ctx, os.Stdin); err != nil {
		fmt.Fprintln(os.Stderr, "link-helper:", err)
		return 1
	}
	return 0
}

// readSecretLine reads one line from stdin, so secrets stay out of the
// process list.
func readSecretLine() (string, error) {
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	line = strings.TrimSpace(line)
	if line == "" {
		return "", errors.New("nothing was read from stdin")
	}
	return line, nil
}

// runMCPJoin joins the domain as a service device with the access
// credential read from stdin.
func runMCPJoin(dir, name string) int {
	cred, err := readSecretLine()
	if err != nil {
		fmt.Fprintln(os.Stderr, "link-helper: access credential:", err)
		return 2
	}
	if name == "" {
		name, _ = os.Hostname()
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if _, err := devicestate.Join(ctx, dir, cred, name, contract.ClassService, "link-helper/"+runtime.GOOS); err != nil {
		fmt.Fprintln(os.Stderr, "link-helper: join:", err)
		return 1
	}
	_ = json.NewEncoder(os.Stdout).Encode(devicestate.Summary(dir))
	return 0
}

// runMCPRedeem binds this service device to SparkClaw's MCP access with a
// ticket issued in Settings, read from stdin. It prints the JSON-RPC
// response.
func runMCPRedeem(dir, name string) int {
	ticket, err := readSecretLine()
	if err != nil {
		fmt.Fprintln(os.Stderr, "link-helper: ticket:", err)
		return 2
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	c, err := openServiceLink(ctx, dir, name)
	if err != nil {
		fmt.Fprintln(os.Stderr, "link-helper:", err)
		return 1
	}
	defer c.Close()
	msg, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "sparkclaw/access/redeem", "params": map[string]string{"ticket": ticket}})
	var out bytes.Buffer
	e := newMCPEndpoint(c, &out, 0)
	e.handle(ctx, msg)
	os.Stdout.Write(out.Bytes())
	var resp struct {
		Error json.RawMessage `json:"error"`
	}
	if json.Unmarshal(out.Bytes(), &resp) != nil || len(resp.Error) > 0 {
		return 1
	}
	return 0
}
