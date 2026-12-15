package emailmanagement

import (
	"testing"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
)

// historyThread admits one mail whose provider thread becomes a pending
// thread record; the mail is that thread's only collected member.
func historyThread(t *testing.T, s *Service) (app.EmailMailbox, app.EmailMail) {
	t.Helper()
	box, err := s.repository.BindEmailMailbox(t.Context(), store.EmailBindCommand{EmailCommand: command("email-owner", "history-bind"), Provider: app.EmailProviderGmail, Address: "owner@example.com", Enabled: true, Boundary: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	admitted, err := s.repository.AdmitEmailDiscovery(t.Context(), store.EmailDiscoveryCommand{EmailCommand: command("email-owner", "history-thread"), MailboxID: box.ID, BindingGeneration: box.BindingGeneration, Coverage: "partial", ObservedAt: time.Now(),
		Members: []store.EmailDiscoveryMember{{ProviderMessageID: "standalone", ProviderSelectionID: "standalone", ProviderThreadID: "thread-0", Direction: "inbound", Folder: "inbox"}}})
	if err != nil {
		t.Fatal(err)
	}
	threads, err := s.repository.ListEmailThreads(t.Context(), store.EmailQuery{OwnerID: "email-owner", MailboxID: box.ID})
	if err != nil || len(threads) != 1 || threads[0].Coverage != "pending" {
		t.Fatalf("thread record missing: %+v %v", threads, err)
	}
	return box, admitted.Mails[0]
}
func TestHistoryProjectionKeepsMissingReferencesVisibleWithoutBrowserWork(t *testing.T) {
	repo := store.NewMemoryStore()
	s, _, _ := newFixtureService(t, repo)
	box, _ := historyThread(t, s)
	mail := app.EmailMail{MailboxID: box.ID, MessageID: "<current@test>", ReplyReferences: []string{"<missing@test>"}}
	state, reason, err := s.mailHistory(t.Context(), "email-owner", mail)
	if err != nil || state != "partial" || reason != "reply_source_unavailable" {
		t.Fatalf("missing reference hidden: %s %s %v", state, reason, err)
	}
	_, err = repo.BindEmailMailbox(t.Context(), store.EmailBindCommand{EmailCommand: command("email-owner", "history-projection-pause"), Provider: box.Provider, Address: box.Address, Enabled: false, ExpectedVersion: box.Version, Boundary: box.Boundary})
	if err != nil {
		t.Fatal(err)
	}
	state, reason, err = s.mailHistory(t.Context(), "email-owner", mail)
	if err != nil || state != "paused" || reason != "receiving_disabled" {
		t.Fatalf("pause hidden: %s %s %v", state, reason, err)
	}
}

func TestHistoryProjectionDoesNotInferMissingMessagesFromStandaloneProviderThread(t *testing.T) {
	repo := store.NewMemoryStore()
	s, _, _ := newFixtureService(t, repo)
	_, mail := historyThread(t, s)
	state, reason, err := s.mailHistory(t.Context(), "email-owner", mail)
	if err != nil || state != "complete" || reason != "" {
		t.Fatalf("standalone provider thread fabricated history gap: %s %s %v", state, reason, err)
	}
}
