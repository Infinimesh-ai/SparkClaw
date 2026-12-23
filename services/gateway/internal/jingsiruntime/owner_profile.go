package jingsiruntime

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"unicode"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

// The owner's name, address and preferences belong to JingSi (InfiniCenter
// decision 0056, draft). A submit carries the name for its own task; the
// action gives JingSi the copy kept here, which it imports once and from which
// it shows the fields that stay with SparkClaw.

// CapabilityOwnerProfile covers context_package.owner.
const CapabilityOwnerProfile = "owner_profile"

const maxOwnerNameRunes = 80

// ContextOwner is who the task is done for.
type ContextOwner struct {
	DisplayName string `json:"display_name"`
}

func validateContextOwner(value *ContextPackage, capabilities []string) error {
	if value == nil || value.Owner == nil {
		return nil
	}
	if !slices.Contains(capabilities, CapabilityOwnerProfile) {
		return errors.New("context owner needs its capability")
	}
	name := value.Owner.DisplayName
	if strings.TrimSpace(name) == "" || !boundedText(name, maxOwnerNameRunes) || strings.ContainsFunc(name, unicode.IsControl) {
		return errors.New("context owner is invalid")
	}
	return nil
}

// OwnerProfiles reads the profile of the owner JingSi works for. found is
// false when none was saved.
type OwnerProfiles interface {
	OwnerProfile(ctx context.Context) (profile app.OwnerProfile, found bool, err error)
}

type ownerProfileRequest struct {
	Protocol      string        `json:"protocol"`
	Kind          string        `json:"kind"`
	RequestID     string        `json:"request_id"`
	Authorization Authorization `json:"authorization"`
	Payload       struct{}      `json:"payload"`
}

// BindOwnerProfiles enables owner-profile:get. Without it the action does not
// exist.
func (p *Provider) BindOwnerProfiles(profiles OwnerProfiles) {
	if p != nil && profiles != nil {
		p.owners.Store(&profiles)
	}
}

func (p *Provider) ownerProfile(w http.ResponseWriter, request *http.Request) {
	bound := p.owners.Load()
	if bound == nil {
		writeProblem(w, http.StatusNotFound, "request_route", "not_found", false, 0)
		return
	}
	var value ownerProfileRequest
	if err := decodeRequest(request, &value); err != nil ||
		validateCommon(value.Protocol, value.Kind, "owner_profile.get.request", value.RequestID, value.Authorization) != nil {
		writeProblem(w, http.StatusBadRequest, safeRequestID(value.RequestID), "invalid_request", false, 0)
		return
	}
	if !value.Authorization.DeadlineAt.After(p.now().UTC()) {
		writeProblem(w, http.StatusForbidden, value.RequestID, "permission_denied", false, 0)
		return
	}
	profile, found, err := (*bound).OwnerProfile(request.Context())
	if err != nil {
		// The error may quote what was read, so only the failure is logged.
		p.logger.Error("jingsi runtime owner profile not read", "request_id", value.RequestID)
		writeProblem(w, http.StatusServiceUnavailable, value.RequestID, "runtime_unavailable", true, 1000)
		return
	}
	payload := map[string]any{"found": found}
	if found {
		payload["profile"] = profile
	}
	// A profile may be larger than the bound of an execution's answer.
	writeBounded(w, http.StatusOK, map[string]any{
		"protocol": Protocol, "kind": "owner_profile.get.result", "request_id": value.RequestID, "payload": payload,
	}, maxGoalRunBytes)
}
