package gateway

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"strings"
	"sync"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/link"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/mcpaccess"
	"github.com/Chiiz0/SparkClaw/services/link/contract"
)

// MCP access over the link layer (docs/architecture-refactor-plan.md
// 6.1.1). A service device sends one MCP JSON-RPC message per mcp.dispatch;
// the Gateway turns its Principal into the MCP peer identity and hands the
// message, unchanged, to the same MCP access the old Bridge and POST /mcp
// use. Tickets, bindings, execution and approvals stay those of mcpaccess.

// linkMCPPathDisabled is the reason of a call refused because the Settings
// switch for the link path it arrived on is off.
const linkMCPPathDisabled = "mcp_path_disabled"

func (s *Server) linkMCPDispatch(ctx context.Context, req *link.Request) (any, error) {
	// The operation table already refuses other classes; the handler does
	// not rely on that.
	if req.Principal.Class != contract.ClassService {
		return nil, link.ClassRefusal(req.Principal.Class, contract.OpMCPDispatch)
	}
	p, err := link.DecodeParams[contract.MCPDispatchParams](req)
	if err != nil {
		return nil, err
	}
	if p.Continue != nil {
		if len(p.Message) > 0 {
			return nil, link.Errorf(contract.CodeInvalidRequest, "message and continue are exclusive")
		}
		return s.link.mcpParts.read(req.Principal.DeviceID, *p.Continue)
	}
	if s.mcpAccess == nil {
		return nil, &contract.Error{Code: contract.CodeBackendUnavailable, Message: "MCP access is unavailable", Retryable: true}
	}
	message := json.RawMessage(strings.TrimSpace(string(p.Message)))
	if len(message) == 0 || message[0] != '{' || !json.Valid(message) {
		return nil, link.Errorf(contract.CodeInvalidRequest, "message must be one JSON-RPC object")
	}
	if len(message) > mcpaccess.MaxRequestBytes {
		return nil, link.Errorf(contract.CodeTooLarge, "message is larger than %d bytes", mcpaccess.MaxRequestBytes)
	}
	if p.DeadlineMS < 0 || p.DeadlineMS > contract.MCPMaxDeadlineMS {
		return nil, link.Errorf(contract.CodeInvalidRequest, "deadline_ms must be between 0 and %d", contract.MCPMaxDeadlineMS)
	}
	if err := s.linkMCPPathEnabled(ctx, req.Principal); err != nil {
		return nil, err
	}
	peer, err := s.linkMCPPeer(req)
	if err != nil {
		return nil, err
	}
	transport := mcpaccess.TransportRequest{
		ProtocolVersion: mcpaccess.TransportProtocolVersion,
		Type:            mcpaccess.TransportTypeRequest,
		SessionID:       peer.ISCPSessionID,
		IdempotencyKey:  strings.TrimSpace(p.IdempotencyKey),
		JSONRPC:         message,
	}
	if p.DeadlineMS > 0 {
		transport.Deadline = time.Now().UTC().Add(time.Duration(p.DeadlineMS) * time.Millisecond)
	}
	if transport.IdempotencyKey == "" {
		transport.IdempotencyKey = linkMCPDerivedKey(peer.ISCPSessionID, message)
	}
	response, err := s.mcpAccess.Dispatch(ctx, mcpaccess.PeerRequest{Peer: peer, Request: transport})
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, link.Errorf(contract.CodeInvalidRequest, "%v", err)
	}
	if len(response.JSONRPC) == 0 {
		// A notification has no response.
		return contract.MCPDispatchResult{}, nil
	}
	if len(response.JSONRPC) <= contract.MCPInlineBytes {
		return contract.MCPDispatchResult{Message: response.JSONRPC}, nil
	}
	return s.link.mcpParts.put(req.Principal.DeviceID, response.JSONRPC)
}

// linkMCPPeer maps the link Principal to the MCP peer identity:
//   - domain: the MCP domain the Settings tickets are issued for (the
//     console domain when none is configured), so a ticket issued in
//     Settings is redeemed unchanged;
//   - device: the Principal's device ID;
//   - key thumbprint: the device's fingerprint in the console directory;
//   - session: the link connection's identifier.
func (s *Server) linkMCPPeer(req *link.Request) (app.MCPPeerIdentity, error) {
	rec, ok := s.link.directory.Lookup(req.Principal.DeviceID)
	if !ok || rec.Type != contract.ClassService || strings.TrimSpace(rec.Fingerprint) == "" {
		return app.MCPPeerIdentity{}, link.Errorf(contract.CodeUnauthorized, "this device is not a trusted service device")
	}
	domainID := s.mcpAccessDomainID()
	if domainID == "" {
		domainID = rec.DomainID
	}
	if domainID == "" {
		domainID = req.Principal.OwnerID
	}
	sessionID := "link-" + req.Principal.DeviceID
	if req.Conn != nil && req.Conn.ID != "" {
		sessionID = req.Conn.ID
	}
	return app.MCPPeerIdentity{DomainID: domainID, DeviceID: req.Principal.DeviceID, KeyThumbprint: rec.Fingerprint, ISCPSessionID: sessionID}, nil
}

// linkMCPPathEnabled applies the Settings switches to the link path the
// call arrived on: "ISCP access" for the Relay, "LAN access" for the LAN.
func (s *Server) linkMCPPathEnabled(ctx context.Context, p link.Principal) error {
	if s.connectors == nil {
		return &contract.Error{Code: contract.CodeBackendUnavailable, Message: "MCP access settings are unavailable", Retryable: true}
	}
	status, err := s.mcpTransportStatus(ctx, p.OwnerID)
	if err != nil {
		return &contract.Error{Code: contract.CodeBackendUnavailable, Message: "MCP access settings are unavailable", Retryable: true}
	}
	enabled, name := status.ISCPEnabled, "ISCP"
	if p.Transport == "lan" {
		enabled, name = status.LANAccessEnabled, "LAN"
	}
	if !enabled {
		return &contract.Error{Code: contract.CodeUnauthorized, Message: "MCP over the " + name + " path is disabled in Settings", Reason: linkMCPPathDisabled}
	}
	return nil
}

// linkMCPDerivedKey is the idempotency key of a request that carries none:
// the connection and the JSON-RPC id, as POST /mcp derives it from its
// session. It is empty for a message without an id.
func linkMCPDerivedKey(sessionID string, message json.RawMessage) string {
	var head struct {
		ID json.RawMessage `json:"id"`
	}
	if json.Unmarshal(message, &head) != nil || len(head.ID) == 0 || string(head.ID) == "null" {
		return ""
	}
	digest := sha256.Sum256(append([]byte(sessionID+"\x00"), head.ID...))
	return "mcp-link-" + base64.RawURLEncoding.EncodeToString(digest[:])
}

// linkMCPParts holds responses too large for one frame while the device
// reads them piece by piece; each expires linkMCPPartTTL after its last
// read.
type linkMCPParts struct {
	mu    sync.Mutex
	items map[string]*linkMCPPart
	now   func() time.Time
}

type linkMCPPart struct {
	deviceID string
	data     []byte
	sum      string
	expires  time.Time
}

const (
	// linkMCPPartTTL is how long a large response waits for its next read.
	linkMCPPartTTL = 2 * time.Minute
	// linkMCPPartsPerDevice bounds the large responses held per device.
	linkMCPPartsPerDevice = 4
)

func newLinkMCPParts() *linkMCPParts {
	return &linkMCPParts{items: map[string]*linkMCPPart{}, now: time.Now}
}

func (m *linkMCPParts) put(deviceID string, data []byte) (contract.MCPDispatchResult, error) {
	sum := sha256.Sum256(data)
	id := app.NewID("mcpr")
	m.mu.Lock()
	now := m.now()
	m.expireLocked(now)
	// The oldest of a device's held responses gives way to a new one.
	var held []string
	for k, it := range m.items {
		if it.deviceID == deviceID {
			held = append(held, k)
		}
	}
	for len(held) >= linkMCPPartsPerDevice {
		oldest := 0
		for i, k := range held {
			if m.items[k].expires.Before(m.items[held[oldest]].expires) {
				oldest = i
			}
		}
		delete(m.items, held[oldest])
		held = append(held[:oldest], held[oldest+1:]...)
	}
	m.items[id] = &linkMCPPart{deviceID: deviceID, data: append([]byte(nil), data...), sum: hex.EncodeToString(sum[:]), expires: now.Add(linkMCPPartTTL)}
	m.mu.Unlock()
	return m.read(deviceID, contract.MCPContinue{ResponseID: id})
}

func (m *linkMCPParts) read(deviceID string, c contract.MCPContinue) (contract.MCPDispatchResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now()
	m.expireLocked(now)
	it := m.items[c.ResponseID]
	if it == nil || it.deviceID != deviceID {
		return contract.MCPDispatchResult{}, link.Errorf(contract.CodeNotFound, "the response is no longer held")
	}
	size := int64(len(it.data))
	if c.Offset < 0 || c.Offset > size {
		return contract.MCPDispatchResult{}, link.Errorf(contract.CodeInvalidRequest, "offset is outside the response")
	}
	end := min(c.Offset+contract.MaxChunkBytes, size)
	part := &contract.MCPResponsePart{ResponseID: c.ResponseID, Size: size, SHA256: it.sum, Offset: c.Offset, Data: base64.StdEncoding.EncodeToString(it.data[c.Offset:end]), EOF: end == size}
	// Kept after the last piece too, so a piece whose reply was lost can
	// be read again until the response expires.
	it.expires = now.Add(linkMCPPartTTL)
	return contract.MCPDispatchResult{Part: part}, nil
}

func (m *linkMCPParts) expireLocked(now time.Time) {
	for k, it := range m.items {
		if !now.Before(it.expires) {
			delete(m.items, k)
		}
	}
}
