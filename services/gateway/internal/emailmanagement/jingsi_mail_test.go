package emailmanagement

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/jingsiruntime"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/mailzone"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
)

func jingSiRegistration(version int64, enabled bool) jingsiruntime.MailRegistration {
	return jingsiruntime.MailRegistration{Version: version, Mailboxes: []jingsiruntime.RegisteredMailbox{
		{Provider: app.EmailProviderGmail, Directory: "spaces/space-1/mail", Enabled: enabled}}}
}

func (f *zoneFixture) root() string {
	return filepath.Dir(filepath.Dir(filepath.Dir(filepath.Dir(f.dir))))
}

func (f *zoneFixture) control() (*JingSiMail, *mailzone.Mirror) {
	f.Helper()
	mirror, err := mailzone.NewMirror(f.repo, "", f.browser.root)
	if err == nil {
		err = mirror.AcceptAssignments(f.root())
	}
	if err != nil {
		f.Fatal(err)
	}
	service, err := New(mirror, f.browser, f.service.registry, f.service.analyzer, nil, f.service.opts)
	if err != nil {
		f.Fatal(err)
	}
	f.service = service
	return NewJingSiMail(service, mirror, "email-owner"), mirror
}

func (f *zoneFixture) apply(control *JingSiMail, value jingsiruntime.MailRegistration, applied bool, version int64) {
	f.Helper()
	got, err := control.ApplyMailRegistration(f.Context(), value)
	if err != nil || got.Applied != applied || got.Version != version {
		f.Fatalf("apply %+v = %+v, %v", value, got, err)
	}
}

func (f *zoneFixture) state(control *JingSiMail) (string, string) {
	f.Helper()
	status, err := control.MailStatus(f.Context())
	if err != nil || len(status.Registrations) != 1 {
		f.Fatalf("status %+v, %v", status, err)
	}
	return status.Registrations[0].State, status.Registrations[0].Code
}

func TestJingSiRegistersAMailboxAtRunTime(t *testing.T) {
	f := newZoneFixture(t, "nobody@example.com")
	if _, err := f.service.Configure(t.Context(), "email-owner", app.EmailProviderGmail, false, f.box.Version); err != nil {
		t.Fatal(err)
	}
	control, mirror := f.control()
	stop := f.run(mirror)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go control.Run(ctx)

	f.apply(control, jingSiRegistration(3, true), true, 3)
	f.until("receiving", func() bool { state, _ := f.state(control); return state == "applied" })
	f.collect()
	f.work(app.EmailJobParse)
	f.until("a ready row", func() bool { return f.last()["body_state"] == "ready" })
	recordID := f.last()["record_id"].(string)

	// An older version, and other content under the same version, change nothing.
	f.apply(control, jingSiRegistration(2, false), false, 3)
	f.apply(control, jingSiRegistration(3, false), false, 3)
	f.apply(control, jingSiRegistration(3, true), true, 3)
	for _, bad := range []string{"/etc", "spaces/../mail", "spaces/a/b/mail", "spaces/a/conversations"} {
		value := jingSiRegistration(9, true)
		value.Mailboxes[0].Directory = bad
		if _, err := control.ApplyMailRegistration(t.Context(), value); !errors.Is(err, jingsiruntime.ErrMailInvalid) {
			t.Fatalf("directory %q: %v", bad, err)
		}
	}

	// Revoking stops receiving at once and keeps the mail.
	f.apply(control, jingSiRegistration(4, false), true, 4)
	if state, _ := f.state(control); state != "applied" {
		t.Fatalf("after revoking: %s", state)
	}
	if _, err := control.SyncMail(t.Context(), ""); !errors.Is(err, jingsiruntime.ErrMailPaused) {
		t.Fatalf("sync of a revoked mailbox: %v", err)
	}
	if len(f.lines("tombstones.jsonl")) != 0 {
		t.Fatal("revoking deleted mail")
	}

	// The registration holds after a restart, and a delete still reaches the zone.
	stop()
	cancel()
	control, mirror = f.control()
	if value, ok := mirror.Assigned(); !ok || value.Version != 4 || value.Mailboxes[0].Enabled {
		t.Fatalf("after the restart %+v %v", value, ok)
	}
	f.run(mirror)
	mailID := strings.TrimPrefix(recordID, "mail_")
	removed, err := control.DeleteMails(t.Context(), "operation-1", []string{mailID})
	if err != nil || removed.DeletedMails != 1 || removed.FreedBytes == 0 {
		t.Fatalf("delete %+v %v", removed, err)
	}
	if again, err := control.DeleteMails(t.Context(), "operation-1", []string{mailID}); err != nil || again.DeletedMails != 1 {
		t.Fatalf("the same delete again %+v %v", again, err)
	}
	f.until("the tombstone", func() bool {
		rows := f.lines("tombstones.jsonl")
		return len(rows) == 1 && rows[0]["target_record_id"] == recordID
	})
	if strings.Contains(strings.ToLower(f.logs.String()), "example.com") {
		t.Fatalf("an address was logged: %s", f.logs)
	}
}

// Mail that only the zone still has is deleted there.
func TestJingSiDeletesMailTheStoreForgot(t *testing.T) {
	f := newZoneFixture(t, "*")
	stop := f.run(f.mirror)
	f.collect()
	f.work(app.EmailJobParse)
	f.until("a ready row", func() bool { return f.last()["body_state"] == "ready" })
	stop()
	recordID := f.last()["record_id"].(string)
	f.repo = store.NewMemoryStore()
	if _, err := f.repo.SaveOwnerProfile(t.Context(), app.OwnerProfile{ID: "email-owner"}); err != nil {
		t.Fatal(err)
	}
	control, mirror := f.control()
	f.apply(control, jingSiRegistration(1, false), true, 1)
	f.run(mirror)
	if removed, err := control.DeleteMails(t.Context(), "operation-2", []string{strings.TrimPrefix(recordID, "mail_")}); err != nil || removed.DeletedMails != 0 {
		t.Fatalf("delete %+v %v", removed, err)
	}
	f.until("the tombstone", func() bool { return len(f.lines("tombstones.jsonl")) == 1 })
}

type signedOutBrowser struct{ *intakeFixture }

func (signedOutBrowser) AdmitIntake(context.Context, string, string) (app.EmailAdmissionBinding, error) {
	return app.EmailAdmissionBinding{}, errors.New("email_login_required")
}

func TestJingSiSeesWhyAMailboxIsNotReceived(t *testing.T) {
	f := newZoneFixture(t, "nobody@example.com")
	f.repo = store.NewMemoryStore()
	if _, err := f.repo.SaveOwnerProfile(t.Context(), app.OwnerProfile{ID: "email-owner"}); err != nil {
		t.Fatal(err)
	}
	control, _ := f.control()
	control.service.browser = signedOutBrowser{f.browser}
	f.apply(control, jingSiRegistration(1, true), true, 1)
	if state, _ := f.state(control); state != "applying" {
		t.Fatalf("before the browser was asked: %s", state)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go control.Run(ctx)
	f.until("the reason", func() bool {
		state, code := f.state(control)
		return state == "failed" && code == "email_login_required"
	})
}

func TestAnalysisOffAsksNoModel(t *testing.T) {
	repo := store.NewMemoryStore()
	plain, browser, model := newFixtureService(t, repo)
	opts := plain.opts
	opts.AnalysisOff = true
	service, err := New(repo, browser, plain.registry, model, nil, opts)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.Configure(t.Context(), "email-owner", app.EmailProviderGmail, true, 0); err != nil {
		t.Fatal(err)
	}
	service.Start(t.Context())
	t.Cleanup(func() { _ = service.Close(context.Background()) })
	var mail app.EmailMail
	for deadline := time.Now().Add(10 * time.Second); mail.RepresentationID == "" && time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		page, err := repo.ListEmailMails(t.Context(), store.EmailQuery{OwnerID: "email-owner", Limit: 10})
		if err != nil {
			t.Fatal(err)
		}
		if len(page.Items) > 0 {
			mail = page.Items[0]
		}
	}
	if mail.RepresentationID == "" {
		t.Fatal("mail was not received and parsed")
	}
	time.Sleep(1500 * time.Millisecond) // longer than an idle worker sleeps
	if _, err = service.PolishReply(t.Context(), "email-owner", ReplyPolishRequest{MailID: mail.ID, DraftID: "d", OutputLanguage: "en", Instruction: "x"}); !errors.Is(err, ErrReplyPolishUnavailable) {
		t.Fatalf("polish: %v", err)
	}
	model.mu.Lock()
	defer model.mu.Unlock()
	if current, _, _ := repo.GetEmailMail(t.Context(), "email-owner", mail.ID); model.calls != 0 || current.ConversationID != "" || current.Classification != nil {
		t.Fatalf("%d model calls; mail %+v", model.calls, current)
	}
}
