package emailmanagement

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/emailautomation"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/jingsiruntime"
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

type scriptedMail struct {
	ID, Subject, Body string
	// Thread is the provider's thread; File adds a text attachment.
	Thread, File string
}

func (m scriptedMail) original() []byte {
	head := "From: sender@example.com\r\nTo: owner@example.com\r\nSubject: " + m.Subject + "\r\nMIME-Version: 1.0\r\n"
	if m.File == "" {
		return []byte(head + "Content-Type: text/plain; charset=utf-8\r\n\r\n" + m.Body)
	}
	return []byte(head + "Content-Type: multipart/mixed; boundary=part\r\n\r\n--part\r\nContent-Type: text/plain; charset=utf-8\r\n\r\n" + m.Body +
		"\r\n--part\r\nContent-Type: text/plain; charset=utf-8\r\nContent-Disposition: attachment; filename=\"note.txt\"\r\n\r\n" + m.File + "\r\n--part--\r\n")
}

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
		out.Candidates = append(out.Candidates, app.EmailCaptureTarget{AccountAddress: "owner@example.com", ProviderMessageID: mail.ID, ProviderSelectionID: mail.ID, ProviderThreadID: mail.Thread, Folder: "inbox"})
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
			capture, err := fixtureCaptureOriginal(ctx, "cap_"+sourceHash([]byte(mail.ID))[7:39], f.root, owner, r.InvocationID, "fixture-box", "fixture-"+ownerScope(r.InvocationID), mail.ID, "2026/09/07", app.EmailProviderGmail, "owner@example.com", mail.Subject, mail.Body, mail.original())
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
//
// With SPARKCLAW_MAIL_RUNTIME_INTEGRATION (the data zone's root) JingSi
// registers the mailbox instead: the first answer is the address of the Runtime
// v1 actions, nothing is received before a registration, the analysis is off,
// and the commands are:
//
//	{"offer": {...}}           puts a mail into the inbox and does not wait
//	{"calls": true}            answers how often the model was asked
func TestMailZoneProcess(t *testing.T) {
	registration, zoneRoot := os.Getenv("SPARKCLAW_MAIL_ZONE_INTEGRATION"), os.Getenv("SPARKCLAW_MAIL_RUNTIME_INTEGRATION")
	if zoneRoot != "" {
		runMailRuntime(t, zoneRoot)
		return
	}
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

type noExecutor struct{}

func (noExecutor) Execute(context.Context, jingsiruntime.ExecutionInput) (jingsiruntime.ExecutionOutput, error) {
	return jingsiruntime.ExecutionOutput{}, errors.New("this process runs no executions")
}

func runMailRuntime(t *testing.T, zoneRoot string) {
	repo := store.NewMemoryStore()
	if _, err := repo.SaveOwnerProfile(t.Context(), app.OwnerProfile{ID: "email-owner"}); err != nil {
		t.Fatal(err)
	}
	inbox := &scriptedInbox{root: t.TempDir(), captured: map[string]app.EmailCaptureReceipt{}}
	mirror, err := mailzone.NewMirror(repo, "", inbox.root)
	if err != nil {
		t.Fatal(err)
	}
	if err = mirror.AcceptAssignments(zoneRoot); err != nil {
		t.Fatal(err)
	}
	model := &analyzerFixture{}
	service, err := New(mirror, inbox, emailautomation.DefaultRegistry(), model, nil, Options{WorkspaceRoot: inbox.root, ScanInterval: time.Second, AnalysisOff: true, QualifiedProviderModes: map[string]string{app.EmailProviderGmail: app.EmailProviderModeTimeRange}})
	if err != nil {
		t.Fatal(err)
	}
	provider, err := jingsiruntime.New(jingsiruntime.Config{StateDir: t.TempDir(), BearerToken: os.Getenv("SPARKCLAW_MAIL_RUNTIME_TOKEN"), MaxConcurrent: 1}, noExecutor{})
	if err != nil {
		t.Fatal(err)
	}
	control := NewJingSiMail(service, mirror, "email-owner")
	provider.BindMail(control)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	provider.Start(ctx)
	service.Start(ctx)
	go mirror.Run(ctx)
	go control.Run(ctx)
	server := httptest.NewServer(provider)
	defer server.Close()
	answer := func(value any) { raw, _ := json.Marshal(value); fmt.Printf("MAILZONE %s\n", raw) }
	answer(server.URL)
	commands := bufio.NewScanner(os.Stdin)
	for commands.Scan() {
		var command struct {
			Offer *scriptedMail `json:"offer"`
		}
		if err := json.Unmarshal(commands.Bytes(), &command); err != nil {
			t.Fatal(err)
		}
		if command.Offer != nil {
			inbox.mu.Lock()
			inbox.mails = append(inbox.mails, *command.Offer)
			inbox.mu.Unlock()
			answer("offered")
			continue
		}
		model.mu.Lock()
		answer(fmt.Sprint(model.calls))
		model.mu.Unlock()
	}
}
