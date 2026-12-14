package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"os"
	"regexp"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/browserautomation"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/browserhost"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/link"
	"github.com/Chiiz0/SparkClaw/services/link/contract"
)

// Device capabilities over the link layer (design 3.12): a desktop with a
// built-in browser declares the controller and McDonald's operations at
// hello; the Gateway's browser broker and McDonald's host reach it through
// the same reverse routes they used before, now carried by link reverse
// calls. Bodies and behavior are unchanged.

// linkReverseSessionPattern bounds a declared reverse session: the browser
// binding derives runtime_generation "iscp_<session>" from it, and the
// device accepts identifiers of at most 160 characters.
var linkReverseSessionPattern = regexp.MustCompile(`^link:[A-Za-z0-9_.:-]{1,150}$`)

// linkReverseSessionsFile keeps the declared reverse sessions in the link
// state directory.
const linkReverseSessionsFile = "reverse-sessions.json"

// setReverseSession records the session a device declared at
// device.describe. The device checks every browser binding against its own
// session, so the Gateway must bind with the same value; it changes each
// time the device starts a new session.
//
// The declaration is written to the state directory. A device behind the
// Relay stays connected while the Gateway restarts and does not describe
// itself again, so a Gateway that forgot the declaration would bind browser
// commands to a session the device refuses.
func (rt *linkRuntime) setReverseSession(deviceID, session string) error {
	if !linkReverseSessionPattern.MatchString(session) {
		return link.Errorf(contract.CodeInvalidRequest, "reverse_session is invalid")
	}
	rt.reverseMu.Lock()
	defer rt.reverseMu.Unlock()
	if rt.reverseSessions == nil {
		rt.reverseSessions = map[string]string{}
	}
	if rt.reverseSessions[deviceID] == session {
		return nil
	}
	rt.reverseSessions[deviceID] = session
	rt.saveReverseSessionsLocked()
	return nil
}

// forgetReverseSession drops the declaration of a device that left.
func (rt *linkRuntime) forgetReverseSession(deviceID string) {
	rt.reverseMu.Lock()
	defer rt.reverseMu.Unlock()
	if _, ok := rt.reverseSessions[deviceID]; !ok {
		return
	}
	delete(rt.reverseSessions, deviceID)
	rt.saveReverseSessionsLocked()
}

// loadReverseSessions restores the declarations a previous process saved.
// A missing or unreadable file leaves none: each device then keeps the
// device-derived name until it describes itself.
func (rt *linkRuntime) loadReverseSessions(path string) {
	rt.reverseMu.Lock()
	defer rt.reverseMu.Unlock()
	rt.reverseSessionsPath = path
	raw, err := os.ReadFile(path)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			slog.Warn("link reverse sessions are unreadable", "error", err)
		}
		return
	}
	var saved map[string]string
	if err := json.Unmarshal(raw, &saved); err != nil {
		slog.Warn("link reverse sessions are invalid", "error", err)
		return
	}
	rt.reverseSessions = map[string]string{}
	for deviceID, session := range saved {
		if deviceID != "" && linkReverseSessionPattern.MatchString(session) {
			rt.reverseSessions[deviceID] = session
		}
	}
}

// saveReverseSessionsLocked writes the declarations; reverseMu is held. A
// failed write keeps the declaration in memory, where it still serves this
// process.
func (rt *linkRuntime) saveReverseSessionsLocked() {
	if rt.reverseSessionsPath == "" {
		return
	}
	if err := link.WriteJSONAtomic(rt.reverseSessionsPath, maps.Clone(rt.reverseSessions)); err != nil {
		slog.Warn("link reverse sessions were not saved", "error", err)
	}
}

// reverseSession is the device's declared session. A device that declared
// none keeps the device-derived name.
func (rt *linkRuntime) reverseSession(deviceID string) string {
	rt.reverseMu.Lock()
	defer rt.reverseMu.Unlock()
	if session := rt.reverseSessions[deviceID]; session != "" {
		return session
	}
	return "link:" + deviceID
}

// linkPeerRoute finds an open link connection of the device that serves
// reverse operations for this installation.
func (s *Server) linkPeerRoute(ownerID, clientID, installationID string) (linkPeer, error) {
	rt := s.link
	if rt == nil {
		return linkPeer{}, errLinkPeerUnavailable
	}
	var c *link.Conn
	for _, conn := range rt.service.Connections("") {
		p := conn.Principal
		if p.OwnerID != ownerID || p.ClientID != clientID || linkInstallationID(p.DeviceID) != installationID || len(conn.Reverse) == 0 || conn.Context().Err() != nil {
			continue
		}
		// A device connected over both paths is reached over the LAN, as
		// its own requests are.
		if c == nil || (conn.Principal.Transport == "lan" && c.Principal.Transport != "lan") {
			c = conn
		}
	}
	if c != nil {
		p := c.Principal
		return linkPeer{
			ID:                    rt.reverseSession(p.DeviceID),
			InstallationID:        installationID,
			AuthorizationRevision: 1,
			Done:                  c.Context().Done(),
			Caller: func(ctx context.Context, operation string, body json.RawMessage) (linkPeerResponse, error) {
				// The device answers with the original reverse response
				// envelope {status, body, error_code, error}.
				raw, err := c.Call(ctx, operation, linkReverseRequest{Body: body, InstallationID: installationID})
				if errors.Is(err, link.ErrReverseUnavailable) {
					return linkPeerResponse{}, errLinkPeerUnavailable
				}
				if err != nil {
					var cerr *contract.Error
					if errors.As(err, &cerr) && cerr.Code == contract.CodeBackendUnavailable {
						return linkPeerResponse{}, errLinkPeerUnavailable
					}
					return linkPeerResponse{}, err
				}
				var out linkReverseResponse
				if json.Unmarshal(raw, &out) != nil || out.Status == 0 {
					// A device that answers with a bare body succeeded.
					return linkPeerResponse{Status: 200, Body: raw}, nil
				}
				return linkPeerResponse{Status: out.Status, Body: out.Body, Code: out.ErrorCode, Error: out.Error, Retryable: out.Retryable}, nil
			},
		}, nil
	}
	return linkPeer{}, errLinkPeerUnavailable
}

// linkReverseRequest and linkReverseResponse are the reverse-call envelope
// the device's existing handlers take and return.
type linkReverseRequest struct {
	Body           json.RawMessage `json:"body"`
	InstallationID string          `json:"installation_id,omitempty"`
}

type linkReverseResponse struct {
	Status    int             `json:"status"`
	Body      json.RawMessage `json:"body,omitempty"`
	ErrorCode string          `json:"error_code,omitempty"`
	Error     string          `json:"error,omitempty"`
	Retryable bool            `json:"retryable,omitempty"`
}

// linkBrowserAdapter binds a run's browser tools to the device's built-in
// browser.
func (s *Server) linkBrowserAdapter(p link.Principal, sessionID, runID string) (browserautomation.Adapter, error) {
	broker, err := s.browserHostBroker()
	if err != nil {
		return nil, err
	}
	return broker.ForScope(browserhost.Scope{Identity: browserhost.Identity{OwnerID: p.OwnerID, ClientID: p.ClientID, InstallationID: linkInstallationID(p.DeviceID)}, ConversationID: sessionID, TaskID: runID}), nil
}

// linkReturnedBrowserAdapter drives the pages the desktop handed back with a
// decided browser handoff, under the approval's own task binding.
func (s *Server) linkReturnedBrowserAdapter(p link.Principal, sessionID, approvalID string) (browserautomation.Adapter, error) {
	broker, err := s.browserHostBroker()
	if err != nil {
		return nil, err
	}
	return broker.ForReturnedPages(browserhost.Scope{Identity: browserhost.Identity{OwnerID: p.OwnerID, ClientID: p.ClientID, InstallationID: linkInstallationID(p.DeviceID)}, ConversationID: sessionID, TaskID: approvalID}), nil
}
