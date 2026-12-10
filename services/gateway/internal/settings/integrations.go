package settings

import (
	"context"
	"errors"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/integrationconfig"
)

// Integrations lists the integrations with the revision of each.
func (s *Service) Integrations(ctx context.Context) ([]integrationconfig.Status, map[string]string, error) {
	if s.integrations == nil {
		return nil, nil, ErrIntegrationUnavailable
	}
	statuses := s.integrations.List(ctx)
	revisions := map[string]string{}
	for _, status := range statuses {
		revisions[status.ID] = integrationconfig.StatusRevision(status)
	}
	return statuses, revisions, nil
}

// Integration reads one integration.
func (s *Service) Integration(ctx context.Context, id string) (integrationconfig.Status, error) {
	if s.integrations == nil {
		return integrationconfig.Status{}, ErrIntegrationUnavailable
	}
	return s.integrations.Get(ctx, id)
}

// CredentialChange names the integration whose credentials change.
type CredentialChange struct {
	IntegrationID string
	// ExpectedRevision, when set, is the revision of the integration the
	// change was made against; any other revision, the empty one included,
	// is a conflict.
	ExpectedRevision *string
}

// begin checks the integration and the revision of a credential change and
// returns the context the change runs in.
func (s *Service) begin(ctx context.Context, change CredentialChange) (context.Context, error) {
	if s.integrations == nil {
		return ctx, ErrIntegrationUnavailable
	}
	id := change.IntegrationID
	if id != integrationconfig.InfoID && id != integrationconfig.LocalMindID {
		return ctx, ErrIntegrationNotFound
	}
	if change.ExpectedRevision == nil {
		return ctx, nil
	}
	current, err := s.integrations.Get(ctx, id)
	if err != nil {
		return ctx, errors.Join(ErrIntegrationUnavailable, err)
	}
	if *change.ExpectedRevision == "" || *change.ExpectedRevision != integrationconfig.StatusRevision(current) {
		return ctx, ErrRevisionConflict
	}
	return integrationconfig.WithStatusPrecondition(ctx, *change.ExpectedRevision), nil
}

// AddCredential adds a credential to the integration; decode reads the
// credential input into the integration's input type.
func (s *Service) AddCredential(ctx context.Context, change CredentialChange, decode func(any) error) (integrationconfig.Status, error) {
	ctx, err := s.begin(ctx, change)
	if err != nil {
		return integrationconfig.Status{}, err
	}
	if change.IntegrationID == integrationconfig.InfoID {
		var credential integrationconfig.AddInfoCredentialInput
		if decode(&credential) != nil {
			return integrationconfig.Status{}, invalid("invalid Info credential request")
		}
		return s.integrations.AddInfoCredential(ctx, credential)
	}
	var credential integrationconfig.AddLocalMindCredentialInput
	if decode(&credential) != nil {
		return integrationconfig.Status{}, invalid("invalid LocalMind credential request")
	}
	return s.integrations.AddLocalMindCredential(ctx, credential)
}

// ActivateCredential makes a credential, or the operator configuration, the
// integration's active one.
func (s *Service) ActivateCredential(ctx context.Context, change CredentialChange, credentialID string, useOperator bool) (integrationconfig.Status, error) {
	ctx, err := s.begin(ctx, change)
	if err != nil {
		return integrationconfig.Status{}, err
	}
	return s.integrations.Activate(ctx, change.IntegrationID, credentialID, useOperator)
}

// CheckCredential checks one credential of the integration.
func (s *Service) CheckCredential(ctx context.Context, change CredentialChange, credentialID string) (integrationconfig.Status, error) {
	ctx, err := s.begin(ctx, change)
	if err != nil {
		return integrationconfig.Status{}, err
	}
	if credentialID == "" {
		return integrationconfig.Status{}, invalid("credential_id is required")
	}
	return s.integrations.Check(ctx, change.IntegrationID, credentialID)
}

// DeleteCredential deletes one credential of the integration.
func (s *Service) DeleteCredential(ctx context.Context, change CredentialChange, credentialID string) (integrationconfig.Status, error) {
	ctx, err := s.begin(ctx, change)
	if err != nil {
		return integrationconfig.Status{}, err
	}
	if credentialID == "" {
		return integrationconfig.Status{}, invalid("credential_id is required")
	}
	return s.integrations.Delete(ctx, change.IntegrationID, credentialID)
}
