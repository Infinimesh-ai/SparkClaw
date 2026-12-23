package store

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

func TestDeleteEmailConversationCascadesAcrossBackends(t *testing.T) {
	emailManagementBackends(t, func(t *testing.T, repo EmailRepository) {
		f := emailFixture(t, repo)
		_, err := repo.ActivateEmailEventPolicy(t.Context(), f.command())
		f.must(err)
		mail := f.parse(f.capture(f.admit("delete-source", time.Now())), "<delete-source@example.com>")
		capture, found, err := repo.GetEmailCapture(t.Context(), f.owner, mail.CaptureID)
		f.must(err)
		if !found {
			t.Fatal("capture was not created")
		}
		preview, err := repo.PublishEmailRenderPreview(t.Context(), EmailRenderPreviewCommand{
			EmailCommand: f.command(),
			Preview: app.EmailRenderPreview{
				MailID: mail.ID, CaptureID: capture.ID, RepresentationID: mail.RepresentationID,
				SourceSHA256: capture.OriginalSHA256, SanitizerVersion: "safe-mail-v1", State: app.EmailRenderReady,
				ArtifactPath: "email/render/content.json", ArtifactSHA256: "sha256:" + strings.Repeat("a", 64), ArtifactBytes: 128,
			},
		})
		f.must(err)
		mail = manualEvent(t, f, mail, "", "Conversation to delete")
		conversation, ok, err := repo.GetEmailConversation(t.Context(), f.owner, mail.ConversationID)
		f.must(err)
		if !ok {
			t.Fatal("conversation was not created")
		}
		hidden := app.EmailMail{ID: "superseded-member", OwnerID: f.owner, MailboxID: f.box.ID, ConversationID: conversation.ID, SupersededByMailID: mail.ID, SourceTime: mail.SourceTime.Add(-time.Second), DiscoveredAt: time.Now(), InputVersion: 1}
		seedSupersededMember(t, repo, f.owner, hidden)
		draft := EmailDraft{ID: "delete-draft", MailboxID: f.box.ID, Mode: "reply", ReplyMailID: mail.ID, ConversationID: conversation.ID, To: []string{"supplier@example.com"}, Subject: "Re: purchase", Body: "Reply body"}
		_, err = repo.ChangeEmailDraft(t.Context(), EmailDraftCommand{OwnerID: f.owner, Action: "save", Draft: draft})
		f.must(err)

		stale := EmailConversationDelete{EmailCommand: f.command(), ConversationID: conversation.ID, ExpectedVersion: conversation.InputVersion - 1}
		if _, err = repo.DeleteEmailConversation(t.Context(), stale); StoreErrorCodeOf(err) != StoreErrorConflict {
			t.Fatalf("stale delete accepted: %v", err)
		}
		command := EmailConversationDelete{EmailCommand: f.command(), ConversationID: conversation.ID, ExpectedVersion: conversation.InputVersion}
		deleted, err := repo.DeleteEmailConversation(t.Context(), command)
		f.must(err)
		replay, err := repo.DeleteEmailConversation(t.Context(), command)
		f.must(err)
		if deleted.DeletedMails != 2 || !reflect.DeepEqual(replay, deleted) {
			t.Fatalf("delete result is not stable: %+v %+v", deleted, replay)
		}
		if _, found, err := repo.GetEmailConversation(t.Context(), f.owner, conversation.ID); err != nil || found {
			t.Fatalf("conversation survived deletion: found=%v err=%v", found, err)
		}
		if _, found, err := repo.GetEmailMail(t.Context(), f.owner, mail.ID); err != nil || found {
			t.Fatalf("mail survived deletion: found=%v err=%v", found, err)
		}
		if _, found, err := repo.GetEmailMail(t.Context(), f.owner, hidden.ID); err != nil || found {
			t.Fatalf("superseded mail survived deletion: found=%v err=%v", found, err)
		}
		if _, found, err := repo.GetEmailCapture(t.Context(), f.owner, mail.CaptureID); err != nil || found {
			t.Fatalf("capture survived deletion: found=%v err=%v", found, err)
		}
		if _, found, err := repo.GetEmailRepresentation(t.Context(), f.owner, mail.RepresentationID); err != nil || found {
			t.Fatalf("representation survived deletion: found=%v err=%v", found, err)
		}
		if _, found, err := repo.GetEmailRenderPreview(t.Context(), f.owner, mail.RepresentationID, preview.SanitizerVersion); err != nil || found {
			t.Fatalf("render preview survived deletion: found=%v err=%v", found, err)
		}
		if _, err := repo.ListEmailDrafts(t.Context(), f.owner, draft.ID); StoreErrorCodeOf(err) != StoreErrorNotFound {
			t.Fatalf("draft survived deletion: %v", err)
		}
		jobs, err := repo.ListEmailJobs(t.Context(), EmailQuery{OwnerID: f.owner, Limit: 100})
		f.must(err)
		for _, job := range jobs {
			if job.TargetID == mail.ID || job.TargetID == conversation.ID {
				t.Fatalf("conversation job survived deletion: %+v", job)
			}
		}
	})
}

func seedSupersededMember(t *testing.T, repo EmailRepository, owner string, mail app.EmailMail) {
	t.Helper()
	seed := func(e *emailEngine) (struct{}, error) {
		emailSaveMail(e, mail)
		return struct{}{}, e.err
	}
	var err error
	switch backend := repo.(type) {
	case *MemoryStore:
		_, err = emailMemoryRun(backend, t.Context(), OperationChangeEmailAssignment, owner, "", nil, true, seed)
	case *PostgresStore:
		_, err = emailPostgresRun(backend, t.Context(), OperationChangeEmailAssignment, owner, "", nil, true, seed)
	default:
		t.Fatalf("unsupported backend %T", repo)
	}
	if err != nil {
		t.Fatal(err)
	}
}

func TestDeleteEmailConversationRejectsUncertainSend(t *testing.T) {
	repo := NewMemoryStore()
	f := emailFixture(t, repo)
	_, err := repo.ActivateEmailEventPolicy(t.Context(), f.command())
	f.must(err)
	mail := f.parse(f.capture(f.admit("active-send", time.Now())), "<active-send@example.com>")
	mail = manualEvent(t, f, mail, "", "Active send")
	conversation, _, err := repo.GetEmailConversation(t.Context(), f.owner, mail.ConversationID)
	f.must(err)
	draft := EmailDraft{ID: "active-draft", MailboxID: f.box.ID, Mode: "reply", ReplyMailID: mail.ID, ConversationID: conversation.ID, To: []string{"supplier@example.com"}, Subject: "Re: purchase", Body: "Reply body"}
	saved, err := repo.ChangeEmailDraft(t.Context(), EmailDraftCommand{OwnerID: f.owner, Action: "save", Draft: draft})
	f.must(err)
	_, err = repo.ChangeEmailDraft(t.Context(), EmailDraftCommand{OwnerID: f.owner, Action: "begin", Draft: saved.Draft, ExpectedVersion: saved.Draft.Version, SendKey: "send-once"})
	f.must(err)
	_, err = repo.DeleteEmailConversation(t.Context(), EmailConversationDelete{EmailCommand: f.command(), ConversationID: conversation.ID, ExpectedVersion: conversation.InputVersion})
	if StoreErrorCodeOf(err) != StoreErrorConflict {
		t.Fatalf("active send delete was not rejected: %v", err)
	}
	if _, found, err := repo.GetEmailMail(t.Context(), f.owner, mail.ID); err != nil || !found {
		t.Fatalf("failed delete changed conversation: found=%v err=%v", found, err)
	}
}

func TestDeleteEmailMailsKeepsTheRestOfTheConversation(t *testing.T) {
	emailManagementBackends(t, func(t *testing.T, repo EmailRepository) {
		f := emailFixture(t, repo)
		_, err := repo.ActivateEmailEventPolicy(t.Context(), f.command())
		f.must(err)
		first := f.parse(f.capture(f.admit("mails-first", time.Now().Add(-time.Hour))), "<mails-first@example.com>")
		second := f.parse(f.capture(f.admit("mails-second", time.Now())), "<mails-second@example.com>")
		loose := f.parse(f.capture(f.admit("mails-loose", time.Now())), "<mails-loose@example.com>")
		first = manualEvent(t, f, first, "", "Two mails")
		second = manualEvent(t, f, second, first.ConversationID, "")
		hidden := app.EmailMail{ID: "superseded-by-first", OwnerID: f.owner, MailboxID: f.box.ID, SupersededByMailID: first.ID, SourceTime: first.SourceTime, DiscoveredAt: time.Now(), InputVersion: 1}
		seedSupersededMember(t, repo, f.owner, hidden)
		draft := EmailDraft{ID: "mails-draft", MailboxID: f.box.ID, Mode: "reply", ReplyMailID: first.ID, ConversationID: first.ConversationID, To: []string{"supplier@example.com"}, Subject: "Re", Body: "Quoted"}
		saved, err := repo.ChangeEmailDraft(t.Context(), EmailDraftCommand{OwnerID: f.owner, Action: "save", Draft: draft})
		f.must(err)

		// The unknown id is no error, and a repeated command answers the same.
		command := EmailMailsDelete{EmailCommand: f.command(), MailIDs: []string{first.ID, loose.ID, "nobody"}}
		deleted, err := repo.DeleteEmailMails(t.Context(), command)
		f.must(err)
		replay, err := repo.DeleteEmailMails(t.Context(), command)
		f.must(err)
		if deleted.DeletedMails != 3 || !reflect.DeepEqual(replay, deleted) {
			t.Fatalf("deleted %+v, then %+v", deleted, replay)
		}
		for _, id := range []string{first.ID, loose.ID, hidden.ID} {
			if _, found, err := repo.GetEmailMail(t.Context(), f.owner, id); err != nil || found {
				t.Fatalf("%s survived: %v %v", id, found, err)
			}
		}
		if _, found, err := repo.GetEmailRepresentation(t.Context(), f.owner, first.RepresentationID); err != nil || found {
			t.Fatalf("the text survived: %v %v", found, err)
		}
		if _, err := repo.ListEmailDrafts(t.Context(), f.owner, saved.Draft.ID); StoreErrorCodeOf(err) != StoreErrorNotFound {
			t.Fatalf("the reply draft survived: %v", err)
		}
		conversation, found, err := repo.GetEmailConversation(t.Context(), f.owner, second.ConversationID)
		if err != nil || !found || conversation.MemberCount != 1 {
			t.Fatalf("the conversation is %+v %v %v", conversation, found, err)
		}
		// The last member takes the conversation along.
		if _, err = repo.DeleteEmailMails(t.Context(), EmailMailsDelete{EmailCommand: f.command(), MailIDs: []string{second.ID}}); err != nil {
			t.Fatal(err)
		}
		if _, found, err = repo.GetEmailConversation(t.Context(), f.owner, second.ConversationID); err != nil || found {
			t.Fatalf("an empty conversation survived: %v %v", found, err)
		}
	})
}

func TestDeleteEmailMailsRejectsUncertainSend(t *testing.T) {
	repo := NewMemoryStore()
	f := emailFixture(t, repo)
	mail := f.parse(f.capture(f.admit("mails-send", time.Now())), "<mails-send@example.com>")
	saved, err := repo.ChangeEmailDraft(t.Context(), EmailDraftCommand{OwnerID: f.owner, Action: "save", Draft: EmailDraft{ID: "mails-active", MailboxID: f.box.ID, Mode: "reply", ReplyMailID: mail.ID, Body: "Reply"}})
	f.must(err)
	_, err = repo.ChangeEmailDraft(t.Context(), EmailDraftCommand{OwnerID: f.owner, Action: "begin", Draft: saved.Draft, ExpectedVersion: saved.Draft.Version, SendKey: "once"})
	f.must(err)
	if _, err = repo.DeleteEmailMails(t.Context(), EmailMailsDelete{EmailCommand: f.command(), MailIDs: []string{mail.ID}}); StoreErrorCodeOf(err) != StoreErrorConflict {
		t.Fatalf("deleted during a send: %v", err)
	}
	if _, found, err := repo.GetEmailMail(t.Context(), f.owner, mail.ID); err != nil || !found {
		t.Fatalf("a refused delete changed the mail: %v %v", found, err)
	}
}
