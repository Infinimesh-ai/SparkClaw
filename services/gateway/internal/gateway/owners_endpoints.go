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

func (s *Server) getOwnerProfile(w http.ResponseWriter, r *http.Request) {
	profile, _, err := s.ownerProfileForRequest(r)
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
	current, _, err := s.ownerProfileForRequest(r)
	if err != nil {
		writeOwnerStoreError(w, err)
		return
	}
	profile, err := settings.NormalizeOwner(current, input.DisplayName, input.Email, input.Preferences)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	updated, err := s.store.SaveOwnerProfile(r.Context(), profile)
	updated, err = store.ReconcileOwnerProfileWrite(r.Context(), s.store, updated, err)
	if err != nil {
		writeOwnerStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

// updateOwnerLanguage persists the WebChat language as the default for future
// generated work. Email summaries sample this preference when they execute;
// this write intentionally has no email-analysis invalidation side effect.
func (s *Server) updateOwnerLanguage(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Language string `json:"language"`
	}
	if err := readJSON(r, &input); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	input.Language = strings.ToLower(strings.TrimSpace(input.Language))
	if input.Language != "zh" && input.Language != "en" {
		writeError(w, http.StatusBadRequest, errors.New("language must be zh or en"))
		return
	}
	ownerID := principalForRequest(r).OwnerID
	profile, found, err := s.store.GetOwnerProfileByID(r.Context(), ownerID)
	if err != nil {
		writeOwnerStoreError(w, err)
		return
	}
	if !found {
		writeError(w, http.StatusNotFound, errors.New("profile not found"))
		return
	}
	preferences := make(map[string]string, len(profile.Preferences)+1)
	for key, value := range profile.Preferences {
		preferences[key] = value
	}
	preferences[app.OwnerPreferenceLanguage] = input.Language
	profile.Preferences = preferences
	updated, err := s.store.SaveOwnerProfile(r.Context(), profile)
	updated, err = store.ReconcileOwnerProfileWrite(r.Context(), s.store, updated, err)
	if err != nil {
		writeOwnerStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) ownerProfileForRequest(r *http.Request) (app.OwnerProfile, bool, error) {
	return s.ownerProfileFor(r.Context(), principalForRequest(r))
}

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
