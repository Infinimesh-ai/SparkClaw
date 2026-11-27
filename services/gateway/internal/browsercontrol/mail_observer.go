package browsercontrol

import (
	"context"
	"regexp"
	"time"
)

// Candidate targets are the provider's own arrival identifiers, forwarded by
// the Controller in one bounded shape. They are evidence, not capture targets.
type MailObserverTarget struct {
	ProviderMessageID string     `json:"provider_message_id,omitempty"`
	ProviderItemID    string     `json:"provider_item_id,omitempty"`
	ReceivedAt        *time.Time `json:"received_at,omitempty"`
}

const maxMailObserverTargets = 16

var mailObserverTargetID = regexp.MustCompile(`^[A-Za-z0-9_+=:./~-]{1,512}$`)

func ValidMailObserverTargets(kind string, targets []MailObserverTarget) bool {
	if len(targets) == 0 {
		return true
	}
	if kind != "mailbox_changed" || len(targets) > maxMailObserverTargets {
		return false
	}
	for _, target := range targets {
		if target.ProviderMessageID == "" && target.ProviderItemID == "" {
			return false
		}
		for _, id := range []string{target.ProviderMessageID, target.ProviderItemID} {
			if id != "" && !mailObserverTargetID.MatchString(id) {
				return false
			}
		}
		if target.ReceivedAt != nil && target.ReceivedAt.IsZero() {
			return false
		}
	}
	return true
}

type MailObserverBinding struct {
	Provider          string `json:"provider"`
	OwnerScope        string `json:"owner_scope"`
	MailboxID         string `json:"mailbox_id"`
	AccountAddress    string `json:"account_address"`
	BindingGeneration int64  `json:"binding_generation"`
}
type MailObserverLease struct {
	Watches              []MailObserverWatch `json:"watches"`
	SchemaVersion        int                 `json:"schema_version"`
	Epoch                string              `json:"epoch"`
	CredentialGeneration int64               `json:"credential_generation"`
	LeaseMS              int64               `json:"lease_ms"`
}
type MailObserverWatch struct {
	Provider          string `json:"provider"`
	MailboxID         string `json:"mailbox_id"`
	BindingGeneration int64  `json:"binding_generation"`
	WatchEpoch        string `json:"watch_epoch"`
	State             string `json:"state"`
	Sequence          int64  `json:"sequence"`
}
type MailObserverEvent struct {
	Epoch                string    `json:"epoch"`
	Sequence             int64     `json:"sequence"`
	Provider             string    `json:"provider"`
	OwnerScope           string    `json:"owner_scope"`
	MailboxID            string    `json:"mailbox_id"`
	BindingGeneration    int64     `json:"binding_generation"`
	CredentialGeneration int64     `json:"credential_generation"`
	WatchEpoch           string    `json:"watch_epoch"`
	Kind                 string    `json:"kind"`
	Reason               string    `json:"reason"`
	State                string    `json:"state"`
	ObservedAt           time.Time `json:"observed_at"`
	// Optional candidates on mailbox_changed; older Controllers omit them.
	Targets []MailObserverTarget `json:"targets,omitempty"`
}
type MailObserverBatch struct {
	SchemaVersion int                 `json:"schema_version"`
	Epoch         string              `json:"epoch"`
	Events        []MailObserverEvent `json:"events"`
}

type MailObserverTransport interface {
	ReconcileMailObservers(context.Context, []MailObserverBinding) (MailObserverLease, error)
	PollMailObservers(context.Context, MailObserverLease) (MailObserverBatch, error)
	AckMailObservers(context.Context, MailObserverLease, int64) error
}
