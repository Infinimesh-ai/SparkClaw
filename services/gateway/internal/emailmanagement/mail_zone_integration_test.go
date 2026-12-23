package emailmanagement

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/emailautomation"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/mailzone"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
)

// scriptedInbox stands in for the browser scripts: every discovery reports the
// mails delivered so far.
type scriptedInbox struct {
	root  string
	mu    sync.Mutex
	mails []scriptedMail
	// Like the real reader, a mail that was captured once is not captured again.
	captured map[string]app.EmailCaptureReceipt
}

type scriptedMail struct{ ID, Subject, Body string }

func (f *scriptedInbox) AdmitIntake(context.Context, string, string) (app.EmailAdmissionBinding, error) {
	return app.EmailAdmissionBinding{Provider: app.EmailProviderGmail, Account: app.EmailAccountDefault}, nil
}

func (f *scriptedInbox) DiscoverForOwner(_ context.Context, _ string, r app.EmailReadRequest) (app.EmailDiscoveryResult, error) {
	out := app.EmailDiscoveryResult{Provider: app.EmailProviderGmail, AccountAddress: "owner@example.com", ObservedAt: time.Now().UTC()}
	if r.Discovery == nil {
		return out, nil
	}
	out.Coverage = app.EmailDiscoveryCoverage{Lane: r.Discovery.Lane, ScanComplete: true, BoundaryQualified: true}
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, mail := range f.mails {
		out.Candidates = append(out.Candidates, app.EmailCaptureTarget{AccountAddress: "owner@example.com", ProviderMessageID: mail.ID, ProviderSelectionID: mail.ID, Folder: "inbox"})
	}
	return out, nil
}

func (f *scriptedInbox) CaptureForOwner(ctx context.Context, owner string, r app.EmailReadRequest) (app.EmailReadResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, mail := range f.mails {
		if capture, ok := f.captured[mail.ID]; ok && mail.ID == r.Target.ProviderMessageID {
			return app.EmailReadResult{Status: "collected", Capture: &capture}, nil
		}
		if mail.ID == r.Target.ProviderMessageID {
			capture, err := fixtureCaptureAs(ctx, "cap_"+sourceHash([]byte(mail.ID))[7:39], f.root, owner, r.InvocationID, "fixture-box", "fixture-"+ownerScope(r.InvocationID), mail.ID, "2026/09/07", app.EmailProviderGmail, "owner@example.com", mail.Subject, mail.Body)
			if err == nil {
				f.captured[mail.ID] = capture
			}
			return app.EmailReadResult{Status: "collected", Capture: &capture}, err
		}
	}
	return app.EmailReadResult{}, os.ErrNotExist
}

func (f *scriptedInbox) CollectPageForOwner(ctx context.Context, owner string, r app.EmailReadRequest) (app.EmailPageResult, error) {
	return fixtureCollectPage(ctx, owner, r, f.DiscoverForOwner, f.CaptureForOwner)
}

// TestMailZoneProcess is the SparkClaw side of JingSi's integration-app-chain:
// the real mail service and zone copy with a stand-in for the browser scripts.
// It reads one JSON command per line and answers each with one line:
//
//	{"deliver": {"ID": "...", "Subject": "...", "Body": "..."}}
//	{"delete": "<subject>"}    deletes the conversation of that mail
func TestMailZoneProcess(t *testing.T) {
	registration := os.Getenv("SPARKCLAW_MAIL_ZONE_INTEGRATION")
	if registration == "" {
		t.Skip("run by JingSi's integration-app-chain")
	}
	repo := store.NewMemoryStore()
	if _, err := repo.SaveOwnerProfile(t.Context(), app.OwnerProfile{ID: "email-owner"}); err != nil {
		t.Fatal(err)
	}
	inbox := &scriptedInbox{root: t.TempDir(), captured: map[string]app.EmailCaptureReceipt{}}
	mirror, err := mailzone.NewMirror(repo, registration, inbox.root)
	if err != nil {
		t.Fatal(err)
	}
	service, err := New(mirror, inbox, emailautomation.DefaultRegistry(), &analyzerFixture{}, nil, Options{WorkspaceRoot: inbox.root, ScanInterval: time.Second, QualifiedProviderModes: map[string]string{app.EmailProviderGmail: app.EmailProviderModeTimeRange}})
	if err != nil {
		t.Fatal(err)
	}
	box, err := service.Configure(t.Context(), "email-owner", app.EmailProviderGmail, true, 0)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	service.Start(ctx)
	go mirror.Run(ctx)
	answer := func(value any) { raw, _ := json.Marshal(value); fmt.Printf("MAILZONE %s\n", raw) }
	answer("ready")
	commands := bufio.NewScanner(os.Stdin)
	for commands.Scan() {
		var command struct {
			Deliver *scriptedMail `json:"deliver"`
			Delete  string        `json:"delete"`
		}
		if err := json.Unmarshal(commands.Bytes(), &command); err != nil {
			t.Fatal(err)
		}
		subject := command.Delete
		if command.Deliver != nil {
			subject = command.Deliver.Subject
			inbox.mu.Lock()
			inbox.mails = append(inbox.mails, *command.Deliver)
			inbox.mu.Unlock()
			if _, err := service.Sync(ctx, "email-owner", box.ID); err != nil {
				t.Fatal(err)
			}
		}
		mail := waitForMail(t, repo, subject, command.Delete != "")
		if command.Delete != "" {
			conversation, _, err := repo.GetEmailConversation(ctx, "email-owner", mail.ConversationID)
			if err == nil {
				_, err = service.DeleteConversation(ctx, store.EmailConversationDelete{EmailCommand: store.EmailCommand{OwnerID: "email-owner", CommandKey: "delete-" + mail.ID}, ConversationID: conversation.ID, ExpectedVersion: conversation.InputVersion})
			}
			if err != nil {
				t.Fatal(err)
			}
		}
		answer("mail_" + mail.ID)
	}
}

// waitForMail waits until the mail is parsed and, if wanted, in a conversation;
// a verification mail never is.
func waitForMail(t *testing.T, repo *store.MemoryStore, subject string, conversation bool) app.EmailMail {
	t.Helper()
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		page, err := repo.ListEmailMails(t.Context(), store.EmailQuery{OwnerID: "email-owner", Limit: 100})
		if err != nil {
			t.Fatal(err)
		}
		for _, mail := range page.Items {
			if strings.Contains(mail.Subject, subject) && mail.RepresentationID != "" && (!conversation || mail.ConversationID != "") {
				return mail
			}
		}
	}
	t.Fatal("the mail was not synchronized")
	return app.EmailMail{}
}
