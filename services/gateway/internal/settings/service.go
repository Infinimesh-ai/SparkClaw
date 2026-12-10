// Package settings owns the settings rules shared by every entry point: the
// owner profile, the messaging connectors, the integration credentials, and
// the checks on the inputs of the binding and MCP access settings. Entry
// points (the host WebChat's HTTP routes, the link's settings domain) only
// map their protocol onto the Service and its typed errors back.
package settings

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/execution"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/integrationconfig"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
)

// Connectors is the messaging connector control.
type Connectors interface {
	ListStatus(context.Context, string) ([]app.ConnectorStatus, error)
	Status(context.Context, string, string) (app.ConnectorStatus, error)
	SetEnabled(ctx context.Context, ownerID, actorID, channel string, enabled bool, expectedVersion int64) (app.ConnectorStatus, error)
}

// Integrations is the integration credential control.
type Integrations interface {
	List(context.Context) []integrationconfig.Status
	Get(context.Context, string) (integrationconfig.Status, error)
	AddInfoCredential(context.Context, integrationconfig.AddInfoCredentialInput) (integrationconfig.Status, error)
	AddLocalMindCredential(context.Context, integrationconfig.AddLocalMindCredentialInput) (integrationconfig.Status, error)
	Activate(context.Context, string, string, bool) (integrationconfig.Status, error)
	Check(context.Context, string, string) (integrationconfig.Status, error)
	Delete(context.Context, string, string) (integrationconfig.Status, error)
}

// Principal is who reads or changes settings.
type Principal struct {
	OwnerID string
	ActorID string
	// Host is the host WebChat's own session without a paired client; it
	// reads and changes the default owner profile.
	Host bool
}

// Typed failures. Entry points map them onto their protocol; the store or
// controller failure behind an unavailable or unknown outcome is joined to
// the sentinel.
var (
	ErrOwnerUnavailable        = errors.New("owner profiles are temporarily unavailable")
	ErrOwnerOutcomeUnknown     = errors.New("the owner profile change may not have been saved")
	ErrConnectorUnavailable    = errors.New("connector control is unavailable")
	ErrConnectorNotFound       = errors.New("connector not found")
	ErrConnectorOutcomeUnknown = errors.New("the connector change may not have been saved")
	ErrIntegrationUnavailable  = errors.New("integration configuration is unavailable")
	ErrIntegrationNotFound     = errors.New("integration was not found")
	// ErrRevisionConflict refuses a change made against a revision that is
	// no longer current.
	ErrRevisionConflict = errors.New("the setting changed since it was read")
)

// InvalidError reports input that fails the settings validation.
type InvalidError struct{ Reason string }

func (e *InvalidError) Error() string { return e.Reason }

// ErrorCode is the code every entry reports for invalid settings input.
func (e *InvalidError) ErrorCode() string { return "invalid_input" }

func invalid(reason string) error { return &InvalidError{Reason: reason} }

// IsInvalid reports whether err is invalid input.
func IsInvalid(err error) bool {
	var target *InvalidError
	return errors.As(err, &target)
}

// Cause is the store or controller failure joined to a typed failure, or
// err itself when nothing is joined.
func Cause(err error) error {
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		if errs := joined.Unwrap(); len(errs) > 0 {
			return errs[len(errs)-1]
		}
	}
	return err
}

// Revision is the revision of a settings value: the digest of its JSON. A
// change names the revision it was made against, so a change made from a
// stale screen is refused.
func Revision(value any) string {
	raw, _ := json.Marshal(value)
	return execution.Digest(raw)
}

// Service applies the settings rules.
type Service struct {
	owners       store.OwnerRepository
	connectors   Connectors
	integrations Integrations
}

// New returns the settings service. connectors and integrations may be nil
// when the Gateway runs without them.
func New(owners store.OwnerRepository, connectors Connectors, integrations Integrations) *Service {
	return &Service{owners: owners, connectors: connectors, integrations: integrations}
}
