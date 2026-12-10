package emailautomation

import (
	"context"
	"errors"
	"testing"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
)

type failingMailboxStore struct{ *store.MemoryStore }

func (failingMailboxStore) ListEmailMailboxes(context.Context, string) ([]app.EmailMailbox, error) {
	return nil, errors.New("mailbox state unavailable")
}

// An unreadable mailbox state must never admit a send as usable.
func TestMailboxSignalsFailClosedWhenStateIsUnreadable(t *testing.T) {
	c := NewController(failingMailboxStore{store.NewMemoryStore()}, DefaultRegistry(), nil, nil)
	if _, usable := c.mailboxSignals(t.Context(), intakeProbeKey{ownerID: "owner", providerID: app.EmailProviderGmail}); usable {
		t.Fatal("unreadable mailbox state reported usable")
	}
}
