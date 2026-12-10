package gateway

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/integrationconfig"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/settings"
)

const maxIntegrationCredentialRequestBytes = 16 << 10

func (s *Server) listIntegrations(w http.ResponseWriter, r *http.Request) {
	statuses, _, err := s.settingsService().Integrations(r.Context())
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"integrations": statuses})
}

func (s *Server) getIntegration(w http.ResponseWriter, r *http.Request) {
	status, err := s.settingsService().Integration(r.Context(), strings.TrimSpace(r.PathValue("id")))
	if err == settings.ErrIntegrationUnavailable {
		writeError(w, http.StatusServiceUnavailable, err)
		return
	}
	if err != nil {
		writeIntegrationError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, status)
}

func (s *Server) addInfoCredential(w http.ResponseWriter, r *http.Request) {
	s.addIntegrationCredential(w, r, integrationconfig.InfoID)
}

func (s *Server) addLocalMindCredential(w http.ResponseWriter, r *http.Request) {
	s.addIntegrationCredential(w, r, integrationconfig.LocalMindID)
}

func (s *Server) addIntegrationCredential(w http.ResponseWriter, r *http.Request, id string) {
	// A body that is not one JSON credential is a request error of this
	// route, answered with its own code.
	unreadable := false
	status, err := s.settingsService().AddCredential(r.Context(), settings.CredentialChange{IntegrationID: id}, func(target any) error {
		err := readIntegrationJSON(w, r, target)
		unreadable = err != nil
		return err
	})
	if unreadable {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error(), "code": "credential_invalid"})
		return
	}
	if err != nil {
		writeSettingsError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, status)
}

func (s *Server) activateIntegrationCredential(w http.ResponseWriter, r *http.Request) {
	if s.integrations == nil {
		writeError(w, http.StatusServiceUnavailable, settings.ErrIntegrationUnavailable)
		return
	}
	var input struct {
		CredentialID string `json:"credential_id"`
		UseOperator  bool   `json:"use_operator"`
	}
	if err := readIntegrationJSON(w, r, &input); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid active credential request", "code": "credential_invalid"})
		return
	}
	change := settings.CredentialChange{IntegrationID: strings.TrimSpace(r.PathValue("id"))}
	status, err := s.settingsService().ActivateCredential(r.Context(), change, strings.TrimSpace(input.CredentialID), input.UseOperator)
	if err != nil {
		writeSettingsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, status)
}

func (s *Server) checkIntegrationCredential(w http.ResponseWriter, r *http.Request) {
	change := settings.CredentialChange{IntegrationID: strings.TrimSpace(r.PathValue("id"))}
	status, err := s.settingsService().CheckCredential(r.Context(), change, strings.TrimSpace(r.PathValue("credential_id")))
	if err != nil {
		writeSettingsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, status)
}

func (s *Server) deleteIntegrationCredential(w http.ResponseWriter, r *http.Request) {
	change := settings.CredentialChange{IntegrationID: strings.TrimSpace(r.PathValue("id"))}
	status, err := s.settingsService().DeleteCredential(r.Context(), change, strings.TrimSpace(r.PathValue("credential_id")))
	if err != nil {
		writeSettingsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, status)
}

func readIntegrationJSON(w http.ResponseWriter, r *http.Request, output any) error {
	if r.Body == nil {
		return io.EOF
	}
	defer r.Body.Close()
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxIntegrationCredentialRequestBytes))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(output); err != nil {
		return err
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		return errors.New("request must contain one JSON value")
	}
	return nil
}

func writeIntegrationError(w http.ResponseWriter, err error) {
	code := integrationconfig.ErrorCode(err)
	status := http.StatusBadRequest
	switch code {
	case "integration_not_found", "credential_not_found":
		status = http.StatusNotFound
	case "active_credential_replacement_required":
		status = http.StatusConflict
	case "vault_unavailable":
		status = http.StatusServiceUnavailable
	case "credential_auth_failed":
		status = http.StatusUnauthorized
	case "credential_check_unavailable":
		status = http.StatusBadGateway
	}
	writeJSON(w, status, map[string]any{
		"error": err.Error(), "code": code, "retryable": integrationconfig.ErrorRetryable(err),
	})
}
