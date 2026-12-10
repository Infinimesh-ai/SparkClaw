package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/integrationconfig"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/iscppairing"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/link"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/mcpaccess"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/settings"
)

// The settings domain over the link layer: the owner profile, connectors,
// integration credentials, messaging bindings, the browser extension and
// MCP access. Each method answers with the domain result {status, body}
// the desktop's settings screens read; the owner, connector and
// integration values carry their revision, and a change names the
// revision it was made against (expected_revision). The settings rules
// live in the settings service; this file maps the methods onto it and its
// typed errors onto the screens' codes.

type settingsRevisionArgs struct {
	ExpectedRevision string `json:"expected_revision,omitempty"`
}

type settingsOwnerPatchArgs struct {
	settingsRevisionArgs
	DisplayName string            `json:"display_name"`
	Email       string            `json:"email"`
	Preferences map[string]string `json:"preferences"`
}

// settingsService is the shared settings service over the Server's
// store and controllers.
func (s *Server) settingsService() *settings.Service {
	return settings.New(s.store, s.connectors, s.integrations)
}

func settingsPrincipal(p requestPrincipal) settings.Principal {
	return settings.Principal{OwnerID: p.OwnerID, ActorID: p.ActorID}
}

// settingsReply maps the settings service's typed errors onto the codes
// the desktop's settings screens read.
func settingsReply(err error) domainReply {
	var invalid *settings.InvalidError
	switch {
	case errors.Is(err, settings.ErrOwnerUnavailable):
		return replyCode(http.StatusServiceUnavailable, "settings_unavailable")
	case errors.Is(err, settings.ErrOwnerOutcomeUnknown):
		return replyCode(http.StatusServiceUnavailable, "settings_outcome_unknown")
	case errors.Is(err, settings.ErrConnectorUnavailable):
		return replyCode(http.StatusServiceUnavailable, "connector_unavailable")
	case errors.Is(err, settings.ErrConnectorNotFound):
		return replyCode(http.StatusNotFound, "connector_not_found")
	case errors.Is(err, settings.ErrConnectorOutcomeUnknown):
		return replyCode(http.StatusServiceUnavailable, "connector_outcome_unknown")
	case errors.Is(err, settings.ErrIntegrationUnavailable):
		return replyCode(http.StatusServiceUnavailable, "integration_unavailable")
	case errors.Is(err, settings.ErrIntegrationNotFound):
		return replyCode(http.StatusNotFound, "integration_not_found")
	case errors.Is(err, settings.ErrRevisionConflict):
		return replyCode(http.StatusConflict, "revision_conflict")
	case errors.As(err, &invalid):
		return settingsInvalid()
	}
	// A failure of the integration controller itself.
	code := integrationconfig.ErrorCode(err)
	if code == "" {
		code = "integration_unavailable"
	}
	httpStatus := http.StatusBadRequest
	if code == "active_credential_replacement_required" || code == "credential_revision_conflict" {
		httpStatus = http.StatusConflict
	}
	if integrationconfig.ErrorRetryable(err) {
		httpStatus = http.StatusServiceUnavailable
	}
	return replyCode(httpStatus, code)
}

// settingsAnswer answers with a value and its revision, or the error.
func settingsAnswer(value any, err error) domainReply {
	if err != nil {
		return settingsReply(err)
	}
	return replyValue(value)
}

type settingsConnectorArgs struct {
	settingsRevisionArgs
	Channel         string `json:"channel"`
	Enabled         *bool  `json:"enabled"`
	ExpectedVersion *int64 `json:"expected_version"`
}

type settingsCredentialArgs struct {
	settingsRevisionArgs
	IntegrationID string `json:"integration_id"`
	CredentialID  string `json:"credential_id"`
	UseOperator   bool   `json:"use_operator"`
}

// settingsCredential changes one integration's credentials against the
// integration revision the screen showed.
func (s *Server) settingsCredential(ctx context.Context, method string, input settingsCredentialArgs, raw json.RawMessage) domainReply {
	service := s.settingsService()
	change := settings.CredentialChange{IntegrationID: input.IntegrationID, ExpectedRevision: &input.ExpectedRevision}
	switch method {
	case "settings.credentials.add":
		return settingsAnswer(service.AddCredential(ctx, change, func(target any) error { return json.Unmarshal(raw, target) }))
	case "settings.credentials.activate":
		return settingsAnswer(service.ActivateCredential(ctx, change, input.CredentialID, input.UseOperator))
	case "settings.credentials.check":
		return settingsAnswer(service.CheckCredential(ctx, change, input.CredentialID))
	default:
		return settingsAnswer(service.DeleteCredential(ctx, change, input.CredentialID))
	}
}

type settingsBindingArgs struct {
	BindingID string `json:"binding_id"`
}

type settingsBindingsListArgs struct {
	Channel string `json:"channel,omitempty"`
	Status  string `json:"status,omitempty"`
}

type settingsBindingStartArgs struct {
	notificationBindingStart
	Channel string `json:"channel"`
}

type settingsTicketArgs struct {
	TicketID string `json:"ticket_id"`
}

type settingsBrowserTokenArgs struct {
	Token string `json:"token"`
}

func settingsInvalid() domainReply { return replyCode(http.StatusBadRequest, "invalid_input") }

// linkBindingChannel reports whether devices bind channel: their settings
// screens offer WeChat and Telegram only. The host WebChat's API binds any
// registered connector.
func linkBindingChannel(channel string) bool { return channel == "weixin" || channel == "telegram" }

func init() {
	credential := func(method string) linkDomainMethod {
		return linkDomainMethod{Mutation: true, Call: func(ctx context.Context, s *Server, req *link.Request, raw json.RawMessage) (any, error) {
			return linkReply(true, func(ctx context.Context, s *Server, _ requestPrincipal, args settingsCredentialArgs) domainReply {
				return s.settingsCredential(ctx, method, args, raw)
			}).Call(ctx, s, req, raw)
		}}
	}
	// A record id of the binding and MCP methods names one record, never a path.
	bindingCall := func(mutation bool, call func(*Server, context.Context, requestPrincipal, string) domainReply) linkDomainMethod {
		return linkReply(mutation, func(ctx context.Context, s *Server, p requestPrincipal, args settingsBindingArgs) domainReply {
			if settings.CheckBindingID(args.BindingID) != nil {
				return settingsInvalid()
			}
			return call(s, ctx, p, args.BindingID)
		})
	}
	mcpRecord := func(call func(*Server, context.Context, requestPrincipal, string) domainReply, ticket bool) linkDomainMethod {
		if ticket {
			return linkReply(true, func(ctx context.Context, s *Server, p requestPrincipal, args settingsTicketArgs) domainReply {
				if settings.CheckRecordID(args.TicketID) != nil {
					return settingsInvalid()
				}
				return call(s, ctx, p, args.TicketID)
			})
		}
		return linkReply(true, func(ctx context.Context, s *Server, p requestPrincipal, args settingsBindingArgs) domainReply {
			if settings.CheckRecordID(args.BindingID) != nil {
				return settingsInvalid()
			}
			return call(s, ctx, p, args.BindingID)
		})
	}
	registerLinkDomain("settings", map[string]linkDomainMethod{
		"settings.owner.get": linkReply(false, func(ctx context.Context, s *Server, p requestPrincipal, _ struct{}) domainReply {
			profile, _, err := s.settingsService().Owner(ctx, settingsPrincipal(p))
			return settingsAnswer(profile, err)
		}),
		"settings.owner.patch": linkReply(true, func(ctx context.Context, s *Server, p requestPrincipal, args settingsOwnerPatchArgs) domainReply {
			return settingsAnswer(s.settingsService().UpdateOwner(ctx, settingsPrincipal(p), settings.OwnerChange{
				DisplayName: args.DisplayName, Email: args.Email, Preferences: args.Preferences, ExpectedRevision: &args.ExpectedRevision,
			}))
		}),
		"settings.connectors.list": linkReply(false, func(ctx context.Context, s *Server, p requestPrincipal, _ struct{}) domainReply {
			statuses, err := s.settingsService().Connectors(ctx, p.OwnerID)
			return settingsAnswer(map[string]any{"connectors": statuses}, err)
		}),
		"settings.connectors.patch": linkReply(true, func(ctx context.Context, s *Server, p requestPrincipal, args settingsConnectorArgs) domainReply {
			return settingsAnswer(s.settingsService().SetConnector(ctx, settingsPrincipal(p), settings.ConnectorChange{
				Channel: args.Channel, Enabled: args.Enabled, ExpectedVersion: args.ExpectedVersion, ExpectedRevision: args.ExpectedRevision,
			}))
		}),
		"settings.integrations.list": linkReply(false, func(ctx context.Context, s *Server, _ requestPrincipal, _ struct{}) domainReply {
			statuses, revisions, err := s.settingsService().Integrations(ctx)
			return settingsAnswer(map[string]any{"integrations": statuses, "resource_revisions": revisions}, err)
		}),
		"settings.credentials.add":      credential("settings.credentials.add"),
		"settings.credentials.activate": credential("settings.credentials.activate"),
		"settings.credentials.check":    credential("settings.credentials.check"),
		"settings.credentials.delete":   credential("settings.credentials.delete"),

		"settings.bindings.list": linkReply(false, func(ctx context.Context, s *Server, p requestPrincipal, args settingsBindingsListArgs) domainReply {
			if args.Channel != "" && !linkBindingChannel(args.Channel) || settings.CheckBindingStatus(args.Status) != nil {
				return settingsInvalid()
			}
			return s.notificationBindings(ctx, p, args.Channel, args.Status)
		}),
		"settings.bindings.start": linkReply(true, func(ctx context.Context, s *Server, p requestPrincipal, args settingsBindingStartArgs) domainReply {
			if !linkBindingChannel(args.Channel) || settings.CheckBindingCredential(args.Channel, args.CredentialSecret, args.BotToken) != nil {
				return settingsInvalid()
			}
			return s.notificationBindingStart(ctx, p, args.Channel, args.notificationBindingStart)
		}),
		"settings.bindings.get":    bindingCall(false, (*Server).notificationBinding),
		"settings.bindings.poll":   bindingCall(false, (*Server).notificationBindingPoll),
		"settings.bindings.revoke": bindingCall(true, (*Server).notificationBindingRevoke),
		"settings.bindings.login":  bindingCall(false, (*Server).notificationBindingLoginURL),

		"settings.browser.get": linkReply(false, func(ctx context.Context, s *Server, _ requestPrincipal, _ struct{}) domainReply {
			return s.browserExtension(ctx)
		}),
		"settings.browser.save": linkReply(true, func(ctx context.Context, s *Server, _ requestPrincipal, args settingsBrowserTokenArgs) domainReply {
			if args.Token == "" || len(args.Token) > maxBrowserControlRequestBytes {
				return settingsInvalid()
			}
			token := []byte(args.Token)
			defer zeroBrowserControlBytes(token)
			return s.browserExtensionSave(ctx, token)
		}),
		"settings.browser.check": linkReply(true, func(ctx context.Context, s *Server, _ requestPrincipal, _ struct{}) domainReply {
			return s.browserExtensionCheck(ctx)
		}),
		"settings.browser.delete": linkReply(true, func(ctx context.Context, s *Server, _ requestPrincipal, _ struct{}) domainReply {
			return s.browserExtensionRemove(ctx)
		}),

		"settings.mcp.catalog": linkReply(false, func(ctx context.Context, s *Server, p requestPrincipal, _ struct{}) domainReply {
			return s.mcpCatalog(ctx, p)
		}),
		"settings.mcp.transports": linkReply(true, func(ctx context.Context, s *Server, p requestPrincipal, args mcpTransports) domainReply {
			return s.mcpTransportsUpdate(ctx, p, args)
		}),
		"settings.mcp.tickets.list": linkReply(false, func(ctx context.Context, s *Server, p requestPrincipal, _ struct{}) domainReply {
			return s.mcpTickets(ctx, p)
		}),
		"settings.mcp.tickets.issue": linkReply(true, func(ctx context.Context, s *Server, p requestPrincipal, args mcpaccess.IssueTicketRequest) domainReply {
			if settings.CheckTicketRequest(args.DomainID, args.TTLSeconds) != nil {
				return settingsInvalid()
			}
			return s.mcpTicketIssue(ctx, p, args)
		}),
		"settings.mcp.tickets.revoke": mcpRecord((*Server).mcpTicketRevoke, true),
		"settings.mcp.tickets.delete": mcpRecord((*Server).mcpTicketDelete, true),
		"settings.mcp.bindings.list": linkReply(false, func(ctx context.Context, s *Server, p requestPrincipal, _ struct{}) domainReply {
			return s.mcpBindings(ctx, p)
		}),
		"settings.mcp.bindings.revoke": mcpRecord((*Server).mcpBindingRevoke, false),
		"settings.mcp.bindings.delete": mcpRecord((*Server).mcpBindingDelete, false),
		"settings.mcp.records.delete": linkReply(true, func(ctx context.Context, s *Server, p requestPrincipal, _ struct{}) domainReply {
			return s.mcpRecordsDelete(ctx, p)
		}),
		"settings.mcp.pairing.status": linkReply(false, func(ctx context.Context, s *Server, _ requestPrincipal, _ struct{}) domainReply {
			return s.mcpPairingStatus(ctx)
		}),
		"settings.mcp.pairing.onboardings": linkReply(false, func(ctx context.Context, s *Server, p requestPrincipal, _ struct{}) domainReply {
			return s.mcpPairingOnboardings(ctx, p)
		}),
		"settings.mcp.pairing.start": linkReply(true, func(ctx context.Context, s *Server, p requestPrincipal, args iscppairing.StartRequest) domainReply {
			// iscppairing.Service.Start's own 120-byte display name limit.
			name := strings.TrimSpace(args.DisplayName)
			if name == "" || len(name) > 120 || strings.ContainsAny(args.DisplayName, "\x00\r\n") || args.TTLSeconds != 0 && (args.TTLSeconds < 60 || args.TTLSeconds > 1800) {
				return settingsInvalid()
			}
			return s.mcpPairingStart(ctx, p, args)
		}),
	})
}
