package settings

import (
	"context"
	"errors"
	"strings"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
)

// Connectors lists the owner's messaging connectors.
func (s *Service) Connectors(ctx context.Context, ownerID string) ([]app.ConnectorStatus, error) {
	if s.connectors == nil {
		return nil, ErrConnectorUnavailable
	}
	statuses, err := s.connectors.ListStatus(ctx, ownerID)
	if err != nil {
		return nil, errors.Join(ErrConnectorUnavailable, err)
	}
	return statuses, nil
}

// ConnectorChange turns one connector on or off.
type ConnectorChange struct {
	Channel         string
	Enabled         *bool
	ExpectedVersion *int64
	// ExpectedRevision, when not empty, is the revision of the connector
	// status the change was made against.
	ExpectedRevision string
}

// SetConnector validates and applies a connector change.
func (s *Service) SetConnector(ctx context.Context, p Principal, change ConnectorChange) (app.ConnectorStatus, error) {
	if s.connectors == nil {
		return app.ConnectorStatus{}, ErrConnectorUnavailable
	}
	if change.Channel == "" || strings.TrimSpace(change.Channel) != change.Channel || change.Enabled == nil || change.ExpectedVersion == nil || *change.ExpectedVersion < 0 {
		return app.ConnectorStatus{}, invalid("channel, enabled and a non-negative expected_version are required")
	}
	current, err := s.connectors.Status(ctx, p.OwnerID, change.Channel)
	if err != nil {
		return app.ConnectorStatus{}, errors.Join(ErrConnectorNotFound, err)
	}
	if change.ExpectedRevision != "" && change.ExpectedRevision != Revision(current) {
		return app.ConnectorStatus{}, ErrRevisionConflict
	}
	updated, err := s.connectors.SetEnabled(ctx, p.OwnerID, p.ActorID, change.Channel, *change.Enabled, *change.ExpectedVersion)
	if errors.Is(err, store.ErrConnectorSettingConflict) {
		return app.ConnectorStatus{}, ErrRevisionConflict
	}
	if err != nil {
		return app.ConnectorStatus{}, errors.Join(ErrConnectorOutcomeUnknown, err)
	}
	return updated, nil
}
