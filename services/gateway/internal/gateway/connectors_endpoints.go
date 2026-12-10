package gateway

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/binding"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/credential"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/settings"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/weixinproto"
)

func (s *Server) listNotificationBindings(w http.ResponseWriter, r *http.Request) {
	channel, status := strings.TrimSpace(r.URL.Query().Get("channel")), strings.TrimSpace(r.URL.Query().Get("status"))
	if err := settings.CheckBindingStatus(status); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	s.notificationBindings(r.Context(), principalForRequest(r), channel, status).write(w)
}

// bindingIDFromPath is the binding id of the route, or false after
// answering an invalid one.
func bindingIDFromPath(w http.ResponseWriter, r *http.Request) (string, bool) {
	id := r.PathValue("id")
	if err := settings.CheckBindingID(id); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return "", false
	}
	return id, true
}

// notificationBindings lists the bindings of the principal's endpoint.
func (s *Server) notificationBindings(ctx context.Context, principal requestPrincipal, channel, status string) domainReply {
	visible := []app.NotificationBinding{}
	bindings, err := s.store.ListNotificationBindings(ctx, channel, status)
	if err != nil {
		return connectorErrorReply(err)
	}
	for _, binding := range bindings {
		actorID := strings.TrimSpace(binding.ActorID)
		if actorID == "" {
			actorID = binding.OwnerID
		}
		if binding.OwnerID == principal.OwnerID && actorID == principal.ActorID {
			visible = append(visible, binding)
		}
	}
	return reply(http.StatusOK, map[string]any{
		"bindings": publicNotificationBindings(visible),
	})
}

func (s *Server) listConnectors(w http.ResponseWriter, r *http.Request) {
	statuses, err := s.settingsService().Connectors(r.Context(), principalForRequest(r).OwnerID)
	if err == settings.ErrConnectorUnavailable {
		writeError(w, http.StatusServiceUnavailable, err)
		return
	}
	if err != nil {
		writeConnectorError(w, settings.Cause(err))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"connectors": statuses})
}

func (s *Server) updateConnector(w http.ResponseWriter, r *http.Request) {
	if s.connectors == nil {
		writeError(w, http.StatusServiceUnavailable, settings.ErrConnectorUnavailable)
		return
	}
	var input struct {
		Enabled         *bool  `json:"enabled"`
		ExpectedVersion *int64 `json:"expected_version"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	if err := readJSON(r, &input); err != nil {
		writeError(w, http.StatusBadRequest, errors.New("enabled and a non-negative expected_version are required"))
		return
	}
	status, err := s.settingsService().SetConnector(r.Context(), httpSettingsPrincipal(r), settings.ConnectorChange{
		Channel: r.PathValue("channel"), Enabled: input.Enabled, ExpectedVersion: input.ExpectedVersion,
	})
	if err != nil {
		writeSettingsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, status)
}

// notificationBindingStart is the input of starting a binding.
type notificationBindingStart struct {
	DefaultForChannel bool   `json:"default_for_channel"`
	CredentialSecret  string `json:"credential_secret"`
	BotToken          string `json:"bot_token"`
}

func (s *Server) startNotificationBinding(w http.ResponseWriter, r *http.Request) {
	var input notificationBindingStart
	if r.Body != nil && r.Body != http.NoBody {
		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		if err := readJSON(r, &input); err != nil && !errors.Is(err, io.EOF) {
			writeError(w, http.StatusBadRequest, errors.New("invalid notification binding request"))
			return
		}
	}
	if err := settings.CheckBindingCredential(strings.ToLower(strings.TrimSpace(r.PathValue("channel"))), input.CredentialSecret, input.BotToken); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	s.notificationBindingStart(r.Context(), principalForRequest(r), r.PathValue("channel"), input).write(w)
}

// notificationBindingStart starts binding a messaging channel.
func (s *Server) notificationBindingStart(ctx context.Context, principal requestPrincipal, channel string, input notificationBindingStart) domainReply {
	if s.connectors == nil {
		return replyError(http.StatusServiceUnavailable, errors.New("connector control is unavailable"))
	}
	channel = strings.ToLower(strings.TrimSpace(channel))
	if channel == "" {
		return replyError(http.StatusBadRequest, errors.New("channel is required"))
	}
	requested := app.NotificationBinding{
		OwnerID:           principal.OwnerID,
		ActorID:           principal.ActorID,
		Channel:           channel,
		DefaultForChannel: input.DefaultForChannel,
		Scopes:            app.DefaultMessagingBindingScopes(),
	}
	credentialSecret := strings.TrimSpace(input.CredentialSecret)
	if credentialSecret == "" {
		credentialSecret = input.BotToken
	}
	started, err := s.connectors.StartNotificationBinding(ctx, requested, binding.StartOptions{CredentialSecret: credentialSecret})
	if err != nil {
		return connectorErrorReply(err)
	}
	return reply(http.StatusCreated, publicNotificationBinding(started, true))
}

// ownedNotificationBinding is the principal's binding id, or a reply.
func (s *Server) ownedNotificationBinding(ctx context.Context, principal requestPrincipal, id string) (app.NotificationBinding, *domainReply) {
	record, ok, err := s.store.GetNotificationBinding(ctx, strings.TrimSpace(id))
	if err != nil {
		failure := connectorErrorReply(err)
		return record, &failure
	}
	if !ok || record.OwnerID != principal.OwnerID || firstEndpointActor(record) != principal.ActorID {
		failure := replyError(http.StatusNotFound, errors.New("notification binding not found"))
		return record, &failure
	}
	return record, nil
}

func (s *Server) getNotificationBinding(w http.ResponseWriter, r *http.Request) {
	if id, ok := bindingIDFromPath(w, r); ok {
		s.notificationBinding(r.Context(), principalForRequest(r), id).write(w)
	}
}

func (s *Server) notificationBinding(ctx context.Context, principal requestPrincipal, id string) domainReply {
	record, failure := s.ownedNotificationBinding(ctx, principal, id)
	if failure != nil {
		return *failure
	}
	return reply(http.StatusOK, publicNotificationBinding(record))
}

func (s *Server) pollNotificationBinding(w http.ResponseWriter, r *http.Request) {
	if id, ok := bindingIDFromPath(w, r); ok {
		s.notificationBindingPoll(r.Context(), principalForRequest(r), id).write(w)
	}
}

// notificationBindingPoll advances a pending binding.
func (s *Server) notificationBindingPoll(ctx context.Context, principal requestPrincipal, id string) domainReply {
	if s.connectors == nil {
		return replyError(http.StatusServiceUnavailable, errors.New("connector control is unavailable"))
	}
	current, failure := s.ownedNotificationBinding(ctx, principal, id)
	if failure != nil {
		return *failure
	}
	updated, err := s.connectors.PollNotificationBinding(ctx, current.ID)
	if err != nil {
		return connectorErrorReply(err)
	}
	if !isPendingNotificationBinding(updated.Status) {
		s.closeNotificationBindingBrowser(ctx, updated)
	}
	return reply(http.StatusOK, publicNotificationBinding(updated))
}

func (s *Server) openNotificationBindingBrowser(w http.ResponseWriter, r *http.Request) {
	bindingID, ok := bindingIDFromPath(w, r)
	if !ok {
		return
	}
	binding, ok, err := s.store.GetNotificationBinding(r.Context(), bindingID)
	if err != nil {
		writeConnectorError(w, err)
		return
	}
	principal := principalForRequest(r)
	if !ok || binding.OwnerID != principal.OwnerID || firstEndpointActor(binding) != principal.ActorID {
		writeError(w, http.StatusNotFound, errors.New("notification binding not found"))
		return
	}
	if binding.Channel != "weixin" || !weixinproto.IsQRLoginProvider(binding.Provider) || !isPendingNotificationBinding(binding.Status) ||
		(binding.ExpiresAt != nil && !binding.ExpiresAt.After(time.Now().UTC())) {
		writeError(w, http.StatusConflict, errors.New("notification binding has no pending Weixin login"))
		return
	}
	if !weixinproto.IsQRLoginURL(binding.QRCodeURL) {
		writeError(w, http.StatusBadRequest, errors.New("notification binding has no valid Weixin login URL"))
		return
	}
	if s.managedBrowserWindows == nil {
		writeError(w, http.StatusServiceUnavailable, errors.New("managed Chromium is unavailable"))
		return
	}
	bindingExpiresAt := time.Time{}
	if binding.ExpiresAt != nil {
		bindingExpiresAt = *binding.ExpiresAt
	}
	if err := s.managedBrowserWindows.OpenManagedBrowserWindow(r.Context(), binding.OwnerID, binding.ID, binding.QRCodeURL, bindingExpiresAt); err != nil {
		writeError(w, http.StatusServiceUnavailable, fmt.Errorf("open managed Chromium: %w", err))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"opened": true})
}

func isPendingNotificationBinding(status string) bool {
	return status == app.NotificationBindingWaitingScan || status == app.NotificationBindingWaitingConfirm
}

func (s *Server) closeNotificationBindingBrowser(ctx context.Context, binding app.NotificationBinding) {
	if s.managedBrowserWindows == nil || binding.Channel != "weixin" || !weixinproto.IsQRLoginProvider(binding.Provider) {
		return
	}
	if err := s.managedBrowserWindows.CloseManagedBrowserWindow(ctx, binding.OwnerID, binding.ID); err != nil {
		slog.Warn("failed to close managed Weixin login window", "binding_id", binding.ID, "error", err)
	}
}

func (s *Server) revokeNotificationBinding(w http.ResponseWriter, r *http.Request) {
	if id, ok := bindingIDFromPath(w, r); ok {
		s.notificationBindingRevoke(r.Context(), principalForRequest(r), id).write(w)
	}
}

// notificationBindingRevoke revokes a binding and closes its login window.
func (s *Server) notificationBindingRevoke(ctx context.Context, principal requestPrincipal, id string) domainReply {
	if s.connectors == nil {
		return replyError(http.StatusServiceUnavailable, errors.New("connector control is unavailable"))
	}
	record, failure := s.ownedNotificationBinding(ctx, principal, id)
	if failure != nil {
		return *failure
	}
	revoked, err := s.connectors.RevokeNotificationBinding(ctx, record.ID)
	s.closeNotificationBindingBrowser(ctx, record)
	if err != nil {
		return connectorErrorReply(err)
	}
	return reply(http.StatusOK, publicNotificationBinding(revoked))
}

func connectorStartStatus(code string) int {
	switch code {
	case binding.CodeOperatorDisabled:
		return http.StatusForbidden
	case binding.CodeUserDisabled:
		return http.StatusConflict
	case binding.CodeBindingInProgress, binding.CodeBindingActive:
		return http.StatusConflict
	case binding.CodeConnectorUnavailable:
		return http.StatusServiceUnavailable
	case credential.CodeInvalid:
		return http.StatusBadRequest
	case credential.CodeCanceled:
		return http.StatusRequestTimeout
	case credential.CodeUnavailable, credential.CodeKeyUnavailable, credential.CodeUnsealFailed:
		return http.StatusServiceUnavailable
	case binding.CodeInvalidBotToken:
		return http.StatusBadRequest
	case binding.CodeTelegramRateLimited:
		return http.StatusTooManyRequests
	case binding.CodeTelegramUnavailable:
		return http.StatusServiceUnavailable
	case binding.CodeTelegramUnreachable, binding.CodeTelegramVerifyFailed:
		return http.StatusBadGateway
	default:
		return http.StatusBadRequest
	}
}

func writeConnectorError(w http.ResponseWriter, err error) {
	connectorErrorReply(err).write(w)
}

func connectorErrorReply(err error) domainReply {
	switch store.StoreErrorCodeOf(err) {
	case store.StoreErrorNotFound:
		return replyError(http.StatusNotFound, errors.New("notification binding not found"))
	case store.StoreErrorConflict:
		return replyError(http.StatusConflict, errors.New("notification binding changed"))
	case store.StoreErrorInvalid:
		return replyError(http.StatusBadRequest, errors.New("notification binding request is invalid"))
	case store.StoreErrorCanceled:
		return replyError(http.StatusRequestTimeout, &credential.Error{Code: credential.CodeCanceled})
	case store.StoreErrorTimeout, store.StoreErrorUnavailable, store.StoreErrorDurability,
		store.StoreErrorUnknownOutcome, store.StoreErrorCorrupt, store.StoreErrorInternal:
		return replyError(http.StatusServiceUnavailable, &binding.BindingError{Code: binding.CodeConnectorUnavailable})
	default:
		return replyError(connectorStartStatus(errorCode(err)), err)
	}
}

// getNotificationBindingLoginURL lets a desktop display the provider's QR page
// locally. It never copies a browser session or launches the backend browser.
func (s *Server) getNotificationBindingLoginURL(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.URL.RawQuery != "" || r.ContentLength > 0 {
		writeError(w, http.StatusBadRequest, errors.New("invalid notification binding login request"))
		return
	}
	if id, ok := bindingIDFromPath(w, r); ok {
		s.notificationBindingLoginURL(r.Context(), principalForRequest(r), id).write(w)
	}
}

func (s *Server) notificationBindingLoginURL(ctx context.Context, principal requestPrincipal, id string) domainReply {
	record, found, err := s.store.GetNotificationBinding(ctx, id)
	if err != nil {
		return connectorErrorReply(err)
	}
	if !found || record.OwnerID != principal.OwnerID || firstEndpointActor(record) != principal.ActorID {
		return replyError(http.StatusNotFound, errors.New("notification binding not found"))
	}
	if record.Channel != "weixin" || !weixinproto.IsQRLoginProvider(record.Provider) ||
		!isPendingNotificationBinding(record.Status) || record.ExpiresAt == nil || !record.ExpiresAt.After(time.Now().UTC()) {
		return replyError(http.StatusConflict, errors.New("notification binding has no pending Weixin login"))
	}
	if !weixinproto.IsQRLoginURL(record.QRCodeURL) {
		return replyError(http.StatusBadRequest, errors.New("notification binding has no valid Weixin login URL"))
	}
	return reply(http.StatusOK, map[string]any{"url": record.QRCodeURL, "expires_at": record.ExpiresAt})
}
