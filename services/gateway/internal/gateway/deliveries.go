package gateway

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/delivery"
)

type publicDeliveryRecipient struct {
	ID          string `json:"id"`
	DisplayName string `json:"display_name"`
}

type publicDeliveryEndpoint struct {
	ID                  app.EndpointID           `json:"id"`
	Channel             string                   `json:"channel"`
	SoftwareDisplayName string                   `json:"software_display_name"`
	AccountDisplayName  string                   `json:"account_display_name"`
	ConversationLabel   string                   `json:"conversation_label,omitempty"`
	Recipient           publicDeliveryRecipient  `json:"recipient"`
	Capabilities        app.DeliveryCapabilities `json:"capabilities"`
}

func (s *Server) listDeliveryEndpoints(w http.ResponseWriter, r *http.Request) {
	if s.endpoints == nil || s.providers == nil {
		writeError(w, http.StatusServiceUnavailable, errors.New("message delivery is unavailable"))
		return
	}
	principal := principalForRequest(r)
	endpoints, err := s.endpoints.List(r.Context(), principal.OwnerID, principal.ActorID)
	if err != nil {
		writeError(w, deliveryHTTPStatus(errorCode(err)), err)
		return
	}
	out := make([]publicDeliveryEndpoint, 0, len(endpoints))
	for _, endpoint := range endpoints {
		capabilities, ok := s.providers.Capabilities(endpoint.ProviderKey)
		if !ok {
			continue
		}
		out = append(out, publicDeliveryEndpoint{
			ID: endpoint.ID, Channel: endpoint.ProviderKey, SoftwareDisplayName: endpoint.SoftwareDisplayName,
			AccountDisplayName: endpoint.AccountDisplayName, ConversationLabel: endpoint.ConversationLabel,
			Recipient:    publicDeliveryRecipient{ID: opaqueRecipientID(principal, endpoint), DisplayName: endpoint.RecipientDisplayName},
			Capabilities: capabilities,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"endpoints": out})
}

func opaqueRecipientID(principal requestPrincipal, endpoint app.MessageEndpoint) string {
	sum := sha256.Sum256([]byte(principal.OwnerID + "\x00" + principal.ActorID + "\x00" + string(endpoint.ID) + "\x00" + endpoint.ExternalUserRef))
	return "recipient:" + hex.EncodeToString(sum[:12])
}

func deliveryHTTPStatus(code string) int {
	switch code {
	case delivery.CodeScopeDenied, delivery.CodeCrossUserDenied:
		return http.StatusForbidden
	case delivery.CodeBindingUnavailable:
		return http.StatusConflict
	case delivery.CodePartUnsupported, delivery.CodeArtifactInvalid:
		return http.StatusUnprocessableEntity
	case delivery.CodePayloadTooLarge:
		return http.StatusRequestEntityTooLarge
	case delivery.CodeIdempotencyConflict:
		return http.StatusConflict
	case delivery.CodeProviderRetryable:
		return http.StatusBadGateway
	case delivery.CodeOutcomeUnknown:
		return http.StatusBadGateway
	default:
		return http.StatusBadRequest
	}
}
