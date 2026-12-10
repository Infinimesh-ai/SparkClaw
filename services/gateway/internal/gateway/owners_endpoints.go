package gateway

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/settings"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
)

// httpSettingsPrincipal is the requester of an HTTP settings route; a
// request without a paired client is the host WebChat's own session.
func httpSettingsPrincipal(r *http.Request) settings.Principal {
	principal := principalForRequest(r)
	return settings.Principal{OwnerID: principal.OwnerID, ActorID: principal.ActorID, Host: strings.TrimSpace(principal.ClientID) == ""}
}

func (s *Server) getOwnerProfile(w http.ResponseWriter, r *http.Request) {
	profile, _, err := s.settingsService().Owner(r.Context(), httpSettingsPrincipal(r))
	if err != nil {
		writeOwnerStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, profile)
}

func (s *Server) updateOwnerProfile(w http.ResponseWriter, r *http.Request) {
	var input struct {
		DisplayName string            `json:"display_name"`
		Email       string            `json:"email"`
		Preferences map[string]string `json:"preferences"`
	}
	if err := readJSON(r, &input); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	updated, err := s.settingsService().UpdateOwner(r.Context(), httpSettingsPrincipal(r), settings.OwnerChange{
		DisplayName: input.DisplayName, Email: input.Email, Preferences: input.Preferences,
	})
	if err != nil {
		writeSettingsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

// writeSettingsError answers a settings service failure to the host
// WebChat with the same codes the link's settings domain answers.
func writeSettingsError(w http.ResponseWriter, err error) {
	coded := func(status int, sentinel error, code string) {
		writeJSON(w, status, map[string]any{"error": sentinel.Error(), "code": code})
	}
	switch {
	case settings.IsInvalid(err):
		writeError(w, http.StatusBadRequest, err)
	case errors.Is(err, settings.ErrRevisionConflict):
		coded(http.StatusConflict, settings.ErrRevisionConflict, "revision_conflict")
	case errors.Is(err, settings.ErrOwnerUnavailable), errors.Is(err, settings.ErrOwnerOutcomeUnknown):
		writeOwnerStoreError(w, err)
	case errors.Is(err, settings.ErrConnectorUnavailable):
		writeError(w, http.StatusServiceUnavailable, settings.ErrConnectorUnavailable)
	case errors.Is(err, settings.ErrConnectorNotFound):
		coded(http.StatusNotFound, settings.ErrConnectorNotFound, "connector_not_found")
	case errors.Is(err, settings.ErrConnectorOutcomeUnknown):
		coded(http.StatusServiceUnavailable, settings.ErrConnectorOutcomeUnknown, "connector_outcome_unknown")
	case errors.Is(err, settings.ErrIntegrationUnavailable):
		writeError(w, http.StatusServiceUnavailable, settings.ErrIntegrationUnavailable)
	case errors.Is(err, settings.ErrIntegrationNotFound):
		writeJSON(w, http.StatusNotFound, map[string]any{"error": settings.ErrIntegrationNotFound.Error(), "code": "integration_not_found", "retryable": false})
	default:
		// A failure of the integration controller itself.
		writeIntegrationError(w, err)
	}
}

// updateOwnerLanguage persists the WebChat language as the default for future
// generated work (settings.Service.SetLanguage).
func (s *Server) updateOwnerLanguage(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Language string `json:"language"`
	}
	if err := readJSON(r, &input); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	updated, err := s.settingsService().SetLanguage(r.Context(), principalForRequest(r).OwnerID, input.Language)
	switch {
	case settings.IsInvalid(err):
		writeError(w, http.StatusBadRequest, err)
	case errors.Is(err, settings.ErrOwnerNotFound):
		writeError(w, http.StatusNotFound, err)
	case err != nil:
		writeOwnerStoreError(w, err)
	default:
		writeJSON(w, http.StatusOK, updated)
	}
}

// ownerProfileFor is the owner profile the presentation domain shows.
func (s *Server) ownerProfileFor(ctx context.Context, principal requestPrincipal) (app.OwnerProfile, bool, error) {
	if strings.TrimSpace(principal.ClientID) == "" {
		profile, err := s.store.GetOwnerProfile(ctx)
		return profile, err == nil, err
	}
	ownerID := principal.OwnerID
	profile, found, err := s.store.GetOwnerProfileByID(ctx, ownerID)
	if err != nil || found {
		return profile, found, err
	}
	profile = app.DefaultOwnerProfile()
	profile.ID = ownerID
	return profile, false, nil
}

func writeOwnerStoreError(w http.ResponseWriter, err error) {
	if store.StoreErrorCodeOf(err) == store.StoreErrorTimeout {
		writeError(w, http.StatusGatewayTimeout, errors.New("owner profile request timed out"))
		return
	}
	writeError(w, http.StatusServiceUnavailable, errors.New("owner profiles are temporarily unavailable"))
}
