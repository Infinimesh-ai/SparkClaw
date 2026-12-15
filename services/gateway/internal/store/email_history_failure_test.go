package store

import (
	"testing"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

func TestEmailEventsSupersededSendCannotKeepAnEmptyEventVisible(t *testing.T) {
	emailManagementBackends(t, func(t *testing.T, repo EmailRepository) {
		f := emailFixture(t, repo)
		activateEvents(t, f)
		saved, err := repo.ChangeEmailDraft(t.Context(), EmailDraftCommand{OwnerID: f.owner, Action: "save", Draft: EmailDraft{ID: "unknown-send", MailboxID: f.box.ID, Subject: "Confirm order", Body: "Please confirm", To: []string{"recipient@example.test"}}})
		f.must(err)
		_, err = repo.ChangeEmailDraft(t.Context(), EmailDraftCommand{OwnerID: f.owner, Action: "begin", Draft: EmailDraft{ID: saved.Draft.ID}, ExpectedVersion: saved.Draft.Version, SendKey: "click"})
		f.must(err)
		sent, err := repo.ChangeEmailDraft(t.Context(), EmailDraftCommand{OwnerID: f.owner, Action: "finish", Draft: EmailDraft{ID: saved.Draft.ID, State: "sent"}, SendKey: "click", Receipt: &app.EmailSendResult{Provider: f.box.Provider, Status: "sent"}})
		f.must(err)
		admitted, err := repo.AdmitEmailDiscovery(t.Context(), EmailDiscoveryCommand{EmailCommand: f.command(), MailboxID: f.box.ID, BindingGeneration: f.box.BindingGeneration, ObservedAt: time.Now(), Coverage: "partial", Members: []EmailDiscoveryMember{{ProviderMessageID: "sent-source", ProviderSelectionID: "sent-source", Direction: "sent", Folder: "sent"}}})
		f.must(err)
		source := f.capture(admitted.Mails[0])
		_, err = repo.ChangeEmailDraft(t.Context(), EmailDraftCommand{OwnerID: f.owner, Action: "confirm_source", Draft: EmailDraft{ID: sent.Draft.ID, SentMailID: source.ID}})
		f.must(err)
		source, _, err = repo.GetEmailMail(t.Context(), f.owner, source.ID)
		f.must(err)
		moved := manualEvent(t, f, source, "", "Coordinate delivery")
		rows, err := repo.ListEmailConversations(t.Context(), EmailQuery{OwnerID: f.owner, Entry: "interaction"})
		f.must(err)
		if len(rows.Items) != 1 || rows.Items[0].ID != moved.ConversationID {
			t.Fatalf("superseded send retained old event: %+v", rows.Items)
		}
		notices, err := repo.ListEmailConversations(t.Context(), EmailQuery{OwnerID: f.owner, Entry: "notification"})
		f.must(err)
		if len(notices.Items) != 0 {
			t.Fatal("empty old event leaked into notification category")
		}
	})
}
