package emailmanagement

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/emailautomation"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
)

func composeDiagnosticsFixture(t *testing.T) (*store.MemoryStore, *Service, *composeFixture, app.EmailMailbox) {
	t.Helper()
	repo := store.NewMemoryStore()
	box, err := repo.BindEmailMailbox(t.Context(), store.EmailBindCommand{EmailCommand: store.EmailCommand{OwnerID: "owner", CommandKey: "bind"}, Provider: "gmail", Address: "owner@example.test", Boundary: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	browser := &composeFixture{intakeFixture: &intakeFixture{}, address: "owner@example.test"}
	return repo, &Service{repository: repo, browser: browser}, browser, box
}

func diagnosticRows(raw string) []map[string]any {
	var rows []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(raw), "\n") {
		var row map[string]any
		if json.Unmarshal([]byte(line), &row) == nil {
			rows = append(rows, row)
		}
	}
	return rows
}

func TestComposeDiagnosticIdentityAndUnknownCauseDoNotAlterSend(t *testing.T) {
	output := captureJobDiagnostics(t)
	_, s, b, box := composeDiagnosticsFixture(t)
	b.resultError = &emailautomation.Error{Code: app.ToolErrorEmailScriptTimeout, Message: "secret@example.test body credential https://private"}
	d, err := s.SaveDraft(t.Context(), "owner", store.EmailDraft{ID: "private-draft-subject", MailboxID: box.ID, To: []string{"sink@example.test"}, Subject: "private-subject", Body: "private-body"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	out, err := s.SendDraft(t.Context(), "owner", d.ID, d.Version, "private-send-key")
	if err != nil || out.State != "unknown" || out.ErrorCode != "email_send_outcome_unknown" {
		t.Fatalf("result=%+v err=%v", out, err)
	}
	if _, err := s.SendDraft(t.Context(), "owner", d.ID, out.Version, "private-send-key"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SendDraft(t.Context(), "owner", d.ID, out.Version, "different"); err == nil {
		t.Fatal("unknown resent")
	}
	if b.sends != 1 {
		t.Fatalf("dispatches=%d", b.sends)
	}
	rows := map[string]map[string]any{}
	for _, row := range diagnosticRows(output.String()) {
		if stage, ok := row["stage"].(string); ok {
			rows[stage] = row
		}
	}
	identity := rows["identity"]
	if identity["identity_mode"] != "gateway_ledger" || identity["operation_id"] != out.Snapshot.InvocationID || out.Snapshot.InvocationID == "" {
		t.Fatalf("identity missing/misbound: %s", output.String())
	}
	failed := rows["send_result"]
	if failed["cause_code"] != string(app.ToolErrorEmailScriptTimeout) || failed["business_outcome"] != "unknown" || failed["operation_id"] != out.Snapshot.InvocationID {
		t.Fatalf("send cause missing: %s", output.String())
	}
	for _, secret := range []string{"secret@", "private-", "private/", "credential", "https://", "sink@"} {
		if strings.Contains(output.String(), secret) {
			t.Fatalf("leaked %q", secret)
		}
	}
}

type failingBeginRepository struct{ Repository }

func (r failingBeginRepository) ChangeEmailDraft(ctx context.Context, c store.EmailDraftCommand) (store.EmailDraftResult, error) {
	if c.Action == "begin" {
		return store.EmailDraftResult{}, &store.StoreError{Code: store.StoreErrorUnavailable}
	}
	return r.Repository.ChangeEmailDraft(ctx, c)
}

// A new attempt that never began must not report the identity of the
// attempt before it.
func TestFailedBeginNeverBorrowsPreviousOperation(t *testing.T) {
	output := captureJobDiagnostics(t)
	repo, s, b, box := composeDiagnosticsFixture(t)
	b.resultError = &emailautomation.Error{Code: app.ToolErrorEmailInvalidInput}
	d, err := s.SaveDraft(t.Context(), "owner", store.EmailDraft{ID: "draft", MailboxID: box.ID, To: []string{"sink@example.test"}, Subject: "s", Body: "b"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	failed, err := s.SendDraft(t.Context(), "owner", d.ID, d.Version, "first")
	if err != nil || failed.State != "failed" || failed.Snapshot == nil || failed.Snapshot.InvocationID == "" {
		t.Fatal(failed, err)
	}
	output.Reset()
	s.repository = failingBeginRepository{repo}
	if _, err := s.SendDraft(t.Context(), "owner", d.ID, failed.Version, "second"); store.StoreErrorCodeOf(err) != store.StoreErrorUnavailable {
		t.Fatal(err)
	}
	if b.sends != 1 {
		t.Fatal("failed begin dispatched")
	}
	found := false
	for _, row := range diagnosticRows(output.String()) {
		if row["stage"] == "begin" {
			found = true
			if row["operation_id"] != "" || row["identity_mode"] != "gateway_ledger" || row["business_outcome"] != "not_started" {
				t.Fatal("new failure borrowed old operation", row)
			}
		}
	}
	if !found {
		t.Fatalf("begin failure missing: %s", output.String())
	}
}

type failingFinishRepository struct{ Repository }

func (r failingFinishRepository) ChangeEmailDraft(ctx context.Context, c store.EmailDraftCommand) (store.EmailDraftResult, error) {
	if c.Action == "finish" {
		return store.EmailDraftResult{}, &store.StoreError{Code: store.StoreErrorDurability}
	}
	return r.Repository.ChangeEmailDraft(ctx, c)
}

func TestSendObservationCannotClaimFailedPersistenceAsBusinessCompletion(t *testing.T) {
	output := captureJobDiagnostics(t)
	repo, s, b, box := composeDiagnosticsFixture(t)
	s.repository = failingFinishRepository{repo}
	d, err := s.SaveDraft(t.Context(), "owner", store.EmailDraft{ID: "draft", MailboxID: box.ID, To: []string{"sink@example.test"}, Subject: "s", Body: "b"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	out, err := s.SendDraft(t.Context(), "owner", d.ID, d.Version, "review")
	if err == nil || out.State != "sending" {
		t.Fatal(out, err)
	}
	if _, err := s.SendDraft(t.Context(), "owner", d.ID, out.Version, "review"); err != nil {
		t.Fatal(err)
	}
	if b.sends != 1 {
		t.Fatal("persistence failure resent")
	}
	seen := false
	for _, row := range diagnosticRows(output.String()) {
		if row["business_persisted"] == true {
			t.Fatal("uncommitted result claimed persisted", row)
		}
		if row["stage"] == "persist_result" {
			seen = true
			if row["business_outcome"] != "uncommitted" || row["cause_code"] != "store_"+string(store.StoreErrorDurability) || row["cause_source"] != "store" {
				t.Fatal(row)
			}
		}
	}
	if !seen {
		t.Fatal("missing persistence boundary")
	}
}
