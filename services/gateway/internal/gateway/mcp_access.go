package gateway

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/mcpaccess"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/settings"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
)

func (s *Server) issueMCPAccessTicket(w http.ResponseWriter, r *http.Request) {
	var input mcpaccess.IssueTicketRequest
	if s.mcpAccess != nil {
		if err := readJSON(r, &input); err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
	}
	if err := settings.CheckTicketRequest(input.DomainID, input.TTLSeconds); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	answer := s.mcpTicketIssue(r.Context(), principalForRequest(r), input)
	if !answer.failed() {
		w.Header().Set("Cache-Control", "no-store")
	}
	answer.write(w)
}

// The MCP access settings: the catalog and transports, the pending access
// tickets and the bindings they produced.

func (s *Server) mcpTicketIssue(ctx context.Context, principal requestPrincipal, input mcpaccess.IssueTicketRequest) domainReply {
	if s.mcpAccess == nil {
		return replyError(http.StatusServiceUnavailable, errors.New("MCP access service is unavailable"))
	}
	configuredDomain := s.mcpAccessDomainID()
	if strings.TrimSpace(input.DomainID) == "" {
		input.DomainID = configuredDomain
	}
	if input.DomainID != configuredDomain {
		return replyError(http.StatusBadRequest, errors.New("MCP access ticket domain must match the configured MCP Domain"))
	}
	issued, err := s.mcpAccess.IssueTicket(ctx, principal.OwnerID, principal.ActorID, input, time.Now().UTC())
	if err != nil {
		return replyError(http.StatusBadRequest, err)
	}
	return reply(http.StatusCreated, issued)
}

func (s *Server) listMCPAccessCatalog(w http.ResponseWriter, r *http.Request) {
	s.mcpCatalog(r.Context(), principalForRequest(r)).write(w)
}

func (s *Server) mcpCatalog(ctx context.Context, principal requestPrincipal) domainReply {
	if s.mcpAccess == nil {
		return replyError(http.StatusServiceUnavailable, errors.New("MCP access service is unavailable"))
	}
	transport, err := s.mcpTransportStatus(ctx, principal.OwnerID)
	if err != nil {
		return connectorErrorReply(err)
	}
	return reply(http.StatusOK, map[string]any{
		"scope":              app.MCPAccessConversation,
		"business_tool":      "sparkclaw.conversation.send",
		"iscp_enabled":       transport.ISCPEnabled,
		"lan_access_enabled": transport.LANAccessEnabled,
		"transport_version":  transport.Version,
		"domain_id":          s.mcpAccessDomainID(),
	})
}

func (s *Server) mcpAccessDomainID() string {
	if domainID := strings.TrimSpace(s.cfg.ISCPPairing.DomainID); domainID != "" {
		return domainID
	}
	return s.cfg.MCPAccess.LocalDomainID
}

func (s *Server) mcpTransportStatus(ctx context.Context, ownerID string) (app.ConnectorStatus, error) {
	if s.connectors == nil {
		return app.ConnectorStatus{}, errors.New("connector control is unavailable")
	}
	return s.connectors.Status(ctx, ownerID, "mcp")
}

// mcpTransports is the input of switching the MCP transports.
type mcpTransports struct {
	ISCPEnabled      *bool  `json:"iscp_enabled"`
	LANAccessEnabled *bool  `json:"lan_access_enabled"`
	ExpectedVersion  *int64 `json:"expected_version"`
}

func (s *Server) updateMCPTransports(w http.ResponseWriter, r *http.Request) {
	if s.connectors == nil {
		writeError(w, http.StatusServiceUnavailable, errors.New("MCP connector control is unavailable"))
		return
	}
	var input mcpTransports
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	if err := readJSON(r, &input); err != nil {
		input = mcpTransports{}
	}
	s.mcpTransportsUpdate(r.Context(), principalForRequest(r), input).write(w)
}

func (s *Server) mcpTransportsUpdate(ctx context.Context, principal requestPrincipal, input mcpTransports) domainReply {
	if s.connectors == nil {
		return replyError(http.StatusServiceUnavailable, errors.New("MCP connector control is unavailable"))
	}
	if input.ISCPEnabled == nil || input.LANAccessEnabled == nil || input.ExpectedVersion == nil || *input.ExpectedVersion < 0 {
		return replyError(http.StatusBadRequest, errors.New("iscp_enabled, lan_access_enabled, and a non-negative expected_version are required"))
	}
	status, err := s.connectors.SetMCPTransports(ctx, principal.OwnerID, principal.ActorID, *input.ISCPEnabled, *input.LANAccessEnabled, *input.ExpectedVersion)
	if err != nil {
		httpStatus := http.StatusBadRequest
		if errors.Is(err, store.ErrConnectorSettingConflict) {
			httpStatus = http.StatusConflict
		}
		return replyError(httpStatus, err)
	}
	return reply(http.StatusOK, status)
}

func (s *Server) listMCPAccessTickets(w http.ResponseWriter, r *http.Request) {
	s.mcpTickets(r.Context(), principalForRequest(r)).write(w)
}

func (s *Server) mcpTickets(ctx context.Context, principal requestPrincipal) domainReply {
	tickets, err := s.store.ListMCPAccessTickets(ctx, principal.OwnerID)
	if err != nil {
		return mcpStoreErrorReply(err)
	}
	for index := range tickets {
		tickets[index].SecretHash = ""
	}
	return reply(http.StatusOK, map[string]any{"tickets": tickets})
}

// mcpRecordIDFromPath is the ticket or binding id of the route, or false
// after answering an invalid one.
func mcpRecordIDFromPath(w http.ResponseWriter, r *http.Request) (string, bool) {
	id := r.PathValue("id")
	if err := settings.CheckRecordID(id); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return "", false
	}
	return id, true
}

func (s *Server) revokeMCPAccessTicket(w http.ResponseWriter, r *http.Request) {
	if id, ok := mcpRecordIDFromPath(w, r); ok {
		s.mcpTicketRevoke(r.Context(), principalForRequest(r), id).write(w)
	}
}

func (s *Server) mcpTicketRevoke(ctx context.Context, principal requestPrincipal, id string) domainReply {
	ticket, ok, err := s.store.GetMCPAccessTicket(ctx, id)
	if err != nil {
		return mcpStoreErrorReply(err)
	}
	if !ok || ticket.OwnerID != principal.OwnerID {
		return replyError(http.StatusNotFound, errors.New("MCP access ticket not found"))
	}
	revokedAt := time.Now().UTC()
	ticket, err = s.store.RevokeMCPAccessTicket(ctx, ticket.ID, revokedAt)
	ticket, err = store.ReconcileMCPAccessTicketRevoke(ctx, s.store, ticket, err)
	if err != nil {
		return mcpStoreErrorReply(err)
	}
	s.addAudit(ctx, app.AuditEvent{Actor: principal.ActorID, Type: "mcp.access_ticket.revoked", Summary: "Revoked a pending MCP access ticket", Fields: map[string]any{
		"ticket_id": ticket.ID, "domain_id": ticket.DomainID,
	}})

	ticket.SecretHash = ""
	return reply(http.StatusOK, ticket)
}

func (s *Server) deleteMCPAccessTicket(w http.ResponseWriter, r *http.Request) {
	if id, ok := mcpRecordIDFromPath(w, r); ok {
		s.mcpTicketDelete(r.Context(), principalForRequest(r), id).write(w)
	}
}

func (s *Server) mcpTicketDelete(ctx context.Context, principal requestPrincipal, id string) domainReply {
	ticket, err := s.store.DeleteMCPAccessTicket(ctx, principal.OwnerID, id)
	ticket, err = store.ReconcileMCPAccessTicketDelete(ctx, s.store, ticket, err)
	if err != nil {
		return mcpStoreErrorReply(err)
	}
	s.addAudit(ctx, app.AuditEvent{Actor: principal.ActorID, Type: "mcp.access_ticket.deleted", Summary: "Deleted an MCP access ticket record", Fields: map[string]any{
		"ticket_id": ticket.ID, "domain_id": ticket.DomainID, "status": ticket.Status,
	}})

	ticket.SecretHash = ""
	return reply(http.StatusOK, ticket)
}

func (s *Server) listMCPBindings(w http.ResponseWriter, r *http.Request) {
	s.mcpBindings(r.Context(), principalForRequest(r)).write(w)
}

func (s *Server) mcpBindings(ctx context.Context, principal requestPrincipal) domainReply {
	bindings, err := s.store.ListMCPBindings(ctx, principal.OwnerID)
	if err != nil {
		return mcpStoreErrorReply(err)
	}
	return reply(http.StatusOK, map[string]any{"bindings": bindings})
}

func (s *Server) revokeMCPBinding(w http.ResponseWriter, r *http.Request) {
	if id, ok := mcpRecordIDFromPath(w, r); ok {
		s.mcpBindingRevoke(r.Context(), principalForRequest(r), id).write(w)
	}
}

func (s *Server) mcpBindingRevoke(ctx context.Context, principal requestPrincipal, id string) domainReply {
	binding, ok, err := s.store.GetMCPBinding(ctx, id)
	if err != nil {
		return mcpStoreErrorReply(err)
	}
	if !ok || binding.OwnerID != principal.OwnerID {
		return replyError(http.StatusNotFound, errors.New("MCP binding not found"))
	}
	if s.mcpAccess == nil {
		return replyError(http.StatusServiceUnavailable, errors.New("MCP access service is unavailable"))
	}
	binding, err = s.mcpAccess.RevokeBinding(ctx, binding.ID, time.Now().UTC())
	if err != nil {
		return mcpStoreErrorReply(err)
	}
	s.addAudit(ctx, app.AuditEvent{SessionID: binding.LinkedSessionID, Actor: principal.ActorID, Type: "mcp.binding.revoked", Summary: "Revoked an MCP binding", Fields: map[string]any{
		"binding_id": binding.ID, "domain_id": binding.DomainID, "requester_device_id": binding.RequesterDeviceID,
		"binding_revision": binding.AuthorizationRevision,
	}})

	return reply(http.StatusOK, binding)
}

func (s *Server) deleteMCPBinding(w http.ResponseWriter, r *http.Request) {
	if id, ok := mcpRecordIDFromPath(w, r); ok {
		s.mcpBindingDelete(r.Context(), principalForRequest(r), id).write(w)
	}
}

func (s *Server) mcpBindingDelete(ctx context.Context, principal requestPrincipal, id string) domainReply {
	if s.mcpAccess == nil {
		return replyError(http.StatusServiceUnavailable, errors.New("MCP access service is unavailable"))
	}
	binding, err := s.mcpAccess.DeleteBinding(ctx, principal.OwnerID, id, time.Now().UTC())
	if err != nil {
		return mcpStoreErrorReply(err)
	}
	s.addAudit(ctx, app.AuditEvent{SessionID: binding.LinkedSessionID, Actor: principal.ActorID, Type: "mcp.binding.deleted", Summary: "Deleted an MCP binding record", Fields: map[string]any{
		"binding_id": binding.ID, "domain_id": binding.DomainID, "requester_device_id": binding.RequesterDeviceID,
		"status": binding.Status, "binding_revision": binding.AuthorizationRevision,
	}})

	return reply(http.StatusOK, binding)
}

func (s *Server) deleteMCPAccessRecords(w http.ResponseWriter, r *http.Request) {
	s.mcpRecordsDelete(r.Context(), principalForRequest(r)).write(w)
}

func (s *Server) mcpRecordsDelete(ctx context.Context, principal requestPrincipal) domainReply {
	if s.mcpAccess == nil {
		return replyError(http.StatusServiceUnavailable, errors.New("MCP access service is unavailable"))
	}
	deleted, err := s.mcpAccess.DeleteAccessRecords(ctx, principal.OwnerID, time.Now().UTC())
	if err != nil {
		return mcpStoreErrorReply(err)
	}
	if deleted.DeletedTickets > 0 || deleted.DeletedBindings > 0 {
		s.addAudit(ctx, app.AuditEvent{Actor: principal.ActorID, Type: "mcp.access_records.deleted", Summary: "Deleted all MCP access records", Fields: map[string]any{
			"deleted_tickets": deleted.DeletedTickets, "deleted_bindings": deleted.DeletedBindings,
		}})

	}
	return reply(http.StatusOK, deleted)
}

func writeMCPStoreError(w http.ResponseWriter, err error) {
	mcpStoreErrorReply(err).write(w)
}

func mcpStoreErrorReply(err error) domainReply {
	if errors.Is(err, store.ErrMCPBindingUnavailable) {
		return replyError(http.StatusNotFound, errors.New("MCP record was not found"))
	}
	switch store.StoreErrorCodeOf(err) {
	case store.StoreErrorInvalid:
		return replyError(http.StatusBadRequest, errors.New("MCP request is invalid"))
	case store.StoreErrorNotFound:
		return replyError(http.StatusNotFound, errors.New("MCP record was not found"))
	case store.StoreErrorConflict:
		return replyError(http.StatusConflict, errors.New("MCP record conflicts with existing state"))
	case store.StoreErrorCanceled:
		return replyError(http.StatusRequestTimeout, errors.New("MCP request was canceled"))
	case store.StoreErrorTimeout:
		return replyError(http.StatusGatewayTimeout, errors.New("MCP operation timed out"))
	default:
		return replyError(http.StatusServiceUnavailable, errors.New("MCP state is temporarily unavailable"))
	}
}

func bearerCredential(value string) string {
	value = strings.TrimSpace(value)
	if !strings.HasPrefix(value, "Bearer ") {
		return ""
	}
	return strings.TrimSpace(strings.TrimPrefix(value, "Bearer "))
}
