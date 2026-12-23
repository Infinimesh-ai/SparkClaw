package emailmanagement

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/mailzone"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
)

type zoneFixture struct {
	*testing.T
	service *Service
	mirror  *mailzone.Mirror
	repo    *store.MemoryStore
	browser *intakeFixture
	dir     string
	file    string
	box     app.EmailMailbox
	logs    *bytes.Buffer
}

func newZoneFixture(t *testing.T, address string) *zoneFixture {
	t.Helper()
	root := t.TempDir()
	f := &zoneFixture{T: t, dir: filepath.Join(root, "v1/spaces/space-1/mail"), file: filepath.Join(root, "mail-zone.json"), repo: store.NewMemoryStore(), logs: &bytes.Buffer{}}
	before := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(f.logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(before) })
	f.manifest()
	raw, _ := json.Marshal(map[string]any{"schema_version": 1, "mailboxes": []map[string]string{{"address": address, "directory": f.dir}}})
	if err := os.WriteFile(f.file, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	// The fixture service is built first to get its workspace.
	plain, browser, analyzer := newFixtureService(t, f.repo)
	mirror, err := mailzone.NewMirror(f.repo, f.file, browser.root)
	if err != nil {
		t.Fatal(err)
	}
	f.service, err = New(mirror, browser, plain.registry, analyzer, nil, plain.opts)
	if err != nil {
		t.Fatal(err)
	}
	f.browser, f.mirror = browser, mirror
	if f.box, err = f.service.Configure(t.Context(), "email-owner", app.EmailProviderGmail, true, 0); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *zoneFixture) manifest() {
	path := filepath.Join(filepath.Dir(filepath.Dir(filepath.Dir(f.dir))), "MANIFEST.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		f.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"layout_version":1,"writer":"jingsi"}`), 0o600); err != nil {
		f.Fatal(err)
	}
}

// run starts a mirror and returns the function that stops it and waits.
func (f *zoneFixture) run(mirror *mailzone.Mirror) func() {
	ctx, cancel := context.WithCancel(f.Context())
	done := make(chan struct{})
	go func() { defer close(done); mirror.Run(ctx) }()
	stop := func() { cancel(); <-done }
	f.Cleanup(stop)
	return stop
}

func (f *zoneFixture) restarted() *mailzone.Mirror {
	f.Helper()
	mirror, err := mailzone.NewMirror(f.repo, f.file, f.browser.root)
	if err != nil {
		f.Fatal(err)
	}
	return mirror
}

func (f *zoneFixture) work(kinds ...string) {
	f.Helper()
	for {
		worked, err := f.service.workOne(f.Context(), kinds)
		if err != nil {
			f.Fatal(err)
		}
		if !worked {
			return
		}
	}
}

func (f *zoneFixture) lines(pattern string) []map[string]any {
	f.Helper()
	names, _ := filepath.Glob(filepath.Join(f.dir, pattern))
	out := []map[string]any{}
	for _, name := range names {
		raw, err := os.ReadFile(name)
		if err != nil {
			f.Fatal(err)
		}
		// A reader takes only whole lines: the last one may be half written.
		whole := string(raw[:bytes.LastIndexByte(raw, '\n')+1])
		for _, line := range strings.Split(strings.TrimSuffix(whole, "\n"), "\n") {
			if line == "" {
				continue
			}
			var value map[string]any
			if err := json.Unmarshal([]byte(line), &value); err != nil {
				f.Fatalf("%s: %v", pattern, err)
			}
			out = append(out, value)
		}
	}
	return out
}

const zoneIndex = "mailboxes/*/index/*.jsonl"

func (f *zoneFixture) until(what string, ok func() bool) {
	f.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if ok() {
			return
		}
	}
	f.Fatalf("%s did not happen; index %v; logs %s", what, f.lines(zoneIndex), f.logs)
}

func (f *zoneFixture) last() map[string]any {
	rows := f.lines(zoneIndex)
	if len(rows) == 0 {
		return map[string]any{}
	}
	return rows[len(rows)-1]
}

func (f *zoneFixture) collect() {
	f.Helper()
	if err := seedFixtureCollection(f.Context(), f.service); err != nil {
		f.Fatal(err)
	}
}

func TestMailZoneListsFirstThenAddsTheBodyAndSurvivesARestart(t *testing.T) {
	f := newZoneFixture(t, "Owner@Example.com")
	f.browser.subject, f.browser.body = "Zone subject marker", "Zone body marker"
	stop := f.run(f.mirror)
	f.collect()
	f.until("a pending row", func() bool { return f.last()["body_state"] == "pending" })
	f.work(app.EmailJobParse)
	f.until("a ready row", func() bool { return f.last()["body_state"] == "ready" })
	row := f.last()
	dir := filepath.Join(f.dir, "mailboxes", f.box.ID, "messages", row["record_id"].(string))
	var body map[string]any
	raw, err := os.ReadFile(filepath.Join(dir, "body.json"))
	if err != nil || json.Unmarshal(raw, &body) != nil {
		t.Fatalf("body.json: %v", err)
	}
	if row["subject"] != "Zone subject marker" || row["original"] != "available" || row["revision"] != float64(2) ||
		body["body_version"] != row["body_version"] || !strings.Contains(body["body_text"].(string), "Zone body marker") {
		t.Fatalf("row %v body %v", row, body)
	}
	if raw, err = os.ReadFile(filepath.Join(dir, "message.eml")); err != nil || !strings.Contains(string(raw), "Zone body marker") {
		t.Fatalf("message.eml: %v", err)
	}
	f.work(app.EmailJobMessageSummary, app.EmailJobClassification, app.EmailJobAssignment)
	f.until("the conversation", func() bool { return f.last()["conversation_id"] != nil })
	stop()

	// A half-written line and a lost file are what a crash leaves.
	count := len(f.lines(zoneIndex))
	month, _ := filepath.Glob(filepath.Join(f.dir, zoneIndex))
	file, err := os.OpenFile(month[0], os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = file.WriteString(`{"record_id":"mail_half`)
	file.Close()
	f.run(f.restarted())
	mail, _, _ := f.repo.GetEmailMail(t.Context(), "email-owner", strings.TrimPrefix(row["record_id"].(string), "mail_"))
	time.Sleep(200 * time.Millisecond)
	raw, _ = os.ReadFile(month[0])
	if got := strings.Count(string(raw), "\n"); got != count || mail.ID == "" {
		t.Fatalf("restart wrote %d rows, had %d", got, count)
	}
	for _, private := range []string{"Zone subject marker", "Zone body marker", "example.com", f.dir} {
		if strings.Contains(strings.ToLower(f.logs.String()), strings.ToLower(private)) {
			t.Fatalf("logs contain %q: %s", private, f.logs)
		}
	}
	info, _ := os.Stat(filepath.Join(dir, "body.json"))
	parent, _ := os.Stat(dir)
	if info.Mode().Perm() != 0o600 || parent.Mode().Perm() != 0o700 {
		t.Fatalf("modes %v %v", info.Mode(), parent.Mode())
	}
}

func TestMailZoneCatchesUpAfterItWasUnavailable(t *testing.T) {
	f := newZoneFixture(t, "*")
	manifest := filepath.Join(filepath.Dir(filepath.Dir(filepath.Dir(f.dir))), "MANIFEST.json")
	if err := os.Remove(manifest); err != nil {
		t.Fatal(err)
	}
	stop := f.run(f.mirror)
	f.collect() // the sync itself does not notice
	f.work(app.EmailJobParse)
	f.until("the warning", func() bool { return strings.Contains(f.logs.String(), "zone_unavailable") })
	stop()
	if _, err := os.Stat(f.dir); !os.IsNotExist(err) {
		t.Fatal("wrote into a zone that is not mounted")
	}
	f.manifest()
	f.run(f.restarted())
	f.until("the backlog", func() bool { return f.last()["body_state"] == "ready" })
}

func TestMailZoneSkipsUnregisteredMailboxes(t *testing.T) {
	f := newZoneFixture(t, "someone-else@example.com")
	f.run(f.mirror)
	f.collect()
	f.work(app.EmailJobParse)
	time.Sleep(200 * time.Millisecond)
	if _, err := os.Stat(f.dir); !os.IsNotExist(err) {
		t.Fatal("an unregistered mailbox was copied")
	}
}

func TestMailZoneCleanupKeepsTheTextAndDeleteRemovesTheMail(t *testing.T) {
	f := newZoneFixture(t, "*")
	stop := f.run(f.mirror)
	f.collect()
	f.work(app.EmailJobParse, app.EmailJobMessageSummary, app.EmailJobClassification, app.EmailJobAssignment)
	f.until("the conversation", func() bool { return f.last()["conversation_id"] != nil })
	row := f.last()
	dir := filepath.Join(f.dir, "mailboxes", f.box.ID, "messages", row["record_id"].(string))
	if _, err := f.service.CleanupSource(t.Context(), "email-owner", CleanupRequest{Scope: store.EmailPurgeScopeAll, CommandKey: "clean"}); err != nil {
		t.Fatal(err)
	}
	f.until("the cleanup", func() bool { return f.last()["original"] == "purged" })
	if f.last()["body_version"] != row["body_version"] {
		t.Fatal("cleanup changed the body version")
	}
	if _, err := os.Stat(filepath.Join(dir, "message.eml")); !os.IsNotExist(err) {
		t.Fatal("cleanup left the original")
	}
	if _, err := os.Stat(filepath.Join(dir, "body.json")); err != nil {
		t.Fatal("cleanup removed the text")
	}

	// The process dies between the store's delete and the tombstone.
	stop()
	conversation, _, err := f.repo.GetEmailConversation(t.Context(), "email-owner", row["conversation_id"].(string))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.service.DeleteConversation(t.Context(), store.EmailConversationDelete{EmailCommand: store.EmailCommand{OwnerID: "email-owner", CommandKey: "delete"}, ConversationID: conversation.ID, ExpectedVersion: conversation.InputVersion}); err != nil {
		t.Fatal(err)
	}
	f.run(f.restarted())
	f.until("the tombstone", func() bool {
		_, statErr := os.Stat(dir)
		rows := f.lines("tombstones.jsonl")
		return len(rows) == 1 && rows[0]["target_record_id"] == row["record_id"] && rows[0]["reason"] == "user_deleted" && os.IsNotExist(statErr)
	})
	if left, _ := filepath.Glob(filepath.Join(f.browser.root, "email/.mail-zone-deletes/*.json")); len(left) != 0 {
		f.until("the delete note to go", func() bool {
			left, _ = filepath.Glob(filepath.Join(f.browser.root, "email/.mail-zone-deletes/*.json"))
			return len(left) == 0
		})
	}
}

func TestMailZoneIgnoresAnEmptyStore(t *testing.T) {
	f := newZoneFixture(t, "*")
	stop := f.run(f.mirror)
	f.collect()
	f.work(app.EmailJobParse)
	f.until("a ready row", func() bool { return f.last()["body_state"] == "ready" })
	stop()
	before := len(f.lines(zoneIndex))
	f.repo = store.NewMemoryStore()
	plain, browser, _ := newFixtureService(t, f.repo)
	f.browser = browser
	if _, err := plain.Configure(t.Context(), "email-owner", app.EmailProviderGmail, true, 0); err != nil {
		t.Fatal(err)
	}
	f.run(f.restarted())
	time.Sleep(300 * time.Millisecond)
	if len(f.lines(zoneIndex)) != before || len(f.lines("tombstones.jsonl")) != 0 {
		t.Fatal("a new store changed the mail already in the zone")
	}
}
