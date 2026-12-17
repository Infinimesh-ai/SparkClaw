package agent

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	documentworkflow "github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/documents"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/integrationrun"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/storetest"
)

func testSHA256(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

// askFileClarification stores two same-named conversation files and asks to
// have "the file" sent, which the router can only settle with the owner.
func askFileClarification(t *testing.T) (Runtime, *store.MemoryStore, app.Session, string, Result) {
	t.Helper()
	root := t.TempDir()
	r, st, session, closeRuntime := newDocumentDispatchRuntime(t, root)
	t.Cleanup(closeRuntime)
	attachments := make([]app.MessageAttachment, 0, 2)
	for _, id := range []string{"file_a", "file_b"} {
		rel := "conversation-files/" + id + "/report.md"
		if err := os.MkdirAll(filepath.Dir(filepath.Join(root, rel)), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, rel), []byte(id), 0400); err != nil {
			t.Fatal(err)
		}
		attachments = append(attachments, app.MessageAttachment{ArtifactID: id, Name: "report.md", RelPath: rel, Source: "conversation_result", SHA256: testSHA256(id), Bytes: len(id), ContentType: "text/markdown"})
	}
	if _, err := st.AddMessage(t.Context(), app.Message{ID: "files", SessionID: session.ID, Role: "assistant", Content: "两个文件。", CreatedAt: time.Now().Add(-time.Minute), Attachments: attachments}); err != nil {
		t.Fatal(err)
	}
	asked, err := r.HandleMessageWithAttachmentsIdempotent(t.Context(), session.ID, "original_request", "run_clarify", "把刚才的文件发给我", nil)
	if err != nil {
		t.Fatal(err)
	}
	return r, st, session, root, asked
}

func TestClarificationCardRunsOriginalRequestWithTheChosenFile(t *testing.T) {
	r, st, session, root, asked := askFileClarification(t)
	if asked.Run.State != "approval_pending" || len(asked.Approvals) != 1 || asked.Approvals[0].InputForm == nil {
		t.Fatalf("no clarification card: state=%s approvals=%+v %s", asked.Run.State, asked.Approvals, asked.Message.Content)
	}
	card := asked.Approvals[0]
	field := card.InputForm.Entries[0].Fields[0]
	if field.Type != app.ApprovalInputSelect || len(field.Options) != 2 || field.Options[1].Value != "2" || !strings.HasPrefix(field.Options[0].Label, "report.md (") {
		t.Fatalf("card choices=%+v", field.Options)
	}
	if strings.Contains(asked.Message.Content, "1.") || asked.Message.Content != card.Summary {
		t.Fatalf("question text=%q summary=%q", asked.Message.Content, card.Summary)
	}
	if _, err := os.Stat(filepath.Join(root, "report.md")); !os.IsNotExist(err) {
		t.Fatal("the question published a file")
	}
	result := answerOwnerForm(t, r, st, asked.Run, card, app.ApprovalInputValues{clarificationFormEntry: {clarificationFormField: "2"}})
	if result.Run.ID != asked.Run.ID || result.Run.State != "completed" || len(result.Message.Attachments) != 1 {
		t.Fatalf("choice did not run the original request: %s %s %+v", result.Run.State, result.Message.Content, result.RouteDecision)
	}
	got, _ := os.ReadFile(filepath.Join(root, result.Message.Attachments[0].RelPath))
	if string(got) != "file_b" {
		t.Fatalf("published %q, want the chosen file_b", got)
	}
	users := 0
	for _, m := range storetest.MustListMessages(t, st, session.ID) {
		if m.Role == "user" {
			users++
		}
	}
	if users != 1 {
		t.Fatalf("the replay stored another owner message: %d", users)
	}
	if _, resumed, err := r.ResumeRunAfterApproval(t.Context(), session.ID, asked.Run.ID); err != nil || resumed {
		t.Fatalf("an answered card ran again: resumed=%v err=%v", resumed, err)
	}
}

// Production binds every run to the integration registry; the chosen
// request re-enters the run's handling under that binding and must not
// cancel itself.
func TestClarificationCardRunsUnderTheIntegrationRegistry(t *testing.T) {
	r, _, _, root, asked := askFileClarification(t)
	r = r.WithIntegrationRuns(integrationrun.New())
	st := r.store.(*store.MemoryStore)
	result := answerOwnerForm(t, r, st, asked.Run, asked.Approvals[0], app.ApprovalInputValues{clarificationFormEntry: {clarificationFormField: "1"}})
	if result.Run.State != "completed" || len(result.Message.Attachments) != 1 {
		t.Fatalf("choice did not run the original request: %s %q", result.Run.State, result.Message.Content)
	}
	if got, _ := os.ReadFile(filepath.Join(root, result.Message.Attachments[0].RelPath)); string(got) != "file_a" {
		t.Fatalf("published %q, want the chosen file_a", got)
	}
}

func TestNewMessageWithdrawsAnUnansweredClarificationCard(t *testing.T) {
	r, st, session, _, asked := askFileClarification(t)
	if _, err := r.HandleMessage(t.Context(), session.ID, "算了，今天天气怎么样"); err != nil {
		t.Fatal(err)
	}
	card, ok, err := st.GetApproval(t.Context(), asked.Approvals[0].ID)
	if err != nil || !ok || card.Status != app.ApprovalStatusResolvedElsewhere {
		t.Fatalf("card still answerable: %+v %v", card.Status, err)
	}
	run, _, _ := st.GetRun(t.Context(), asked.Run.ID)
	if run.State != "cancelled" {
		t.Fatalf("questioning run state=%s", run.State)
	}
}

func TestClarificationCardRefusesAStaleAnswer(t *testing.T) {
	for name, age := range map[string]func(*store.MemoryStore, app.Session, app.Approval){
		"later owner message": func(st *store.MemoryStore, session app.Session, _ app.Approval) {
			if _, err := st.AddMessage(t.Context(), app.Message{ID: "later", SessionID: session.ID, Role: "user", Content: "另一个问题", CreatedAt: time.Now()}); err != nil {
				t.Fatal(err)
			}
		},
		"expired": func(*store.MemoryStore, app.Session, app.Approval) {
			clarificationNow = func() time.Time { return time.Now().Add(clarificationLifetime + time.Minute) }
			t.Cleanup(func() { clarificationNow = time.Now })
		},
	} {
		t.Run(name, func(t *testing.T) {
			r, st, session, root, asked := askFileClarification(t)
			card := asked.Approvals[0]
			age(st, session, card)
			result := answerOwnerForm(t, r, st, asked.Run, card, app.ApprovalInputValues{clarificationFormEntry: {clarificationFormField: "1"}})
			if result.Run.State != "blocked" || !strings.Contains(result.Message.Content, "失效") {
				t.Fatalf("stale answer ran: %s %q", result.Run.State, result.Message.Content)
			}
			if _, err := os.Stat(filepath.Join(root, "report.md")); !os.IsNotExist(err) {
				t.Fatal("a stale answer published a file")
			}
		})
	}
}

func TestChosenClarificationReadsOnlyAnOfferedChoice(t *testing.T) {
	card := app.Approval{Tool: "notify.ask_approval", Status: app.ApprovalStatusApproved, Arguments: map[string]any{"input_context": map[string]any{
		"kind": "owner_form", "question": clarificationQuestion, "source_message_id": "m1",
		"choices": []any{map[string]any{"kind": "route", "candidate_id": "document.read#read"}},
	}}}
	for value, want := range map[string]bool{"1": true, "2": false, "0": false, "x": false} {
		card.InputValues = app.ApprovalInputValues{clarificationFormEntry: {clarificationFormField: value}}
		choice, source, ok := chosenClarification(card)
		if ok != want || ok && (choice.CandidateID != "document.read#read" || source != "m1") {
			t.Fatalf("value %s: %+v %s %v", value, choice, source, ok)
		}
	}
	card.Status = app.ApprovalStatusRejected
	card.InputValues = app.ApprovalInputValues{clarificationFormEntry: {clarificationFormField: "1"}}
	if _, _, ok := chosenClarification(card); ok {
		t.Fatal("a rejected card was read as a choice")
	}
}

// A run that read two uploaded files, one tool call each, leaves both as
// the session's latest documents: a later "send me the file" must ask which
// one instead of sending the last one read.
func TestFileClarificationAfterARunReadSeveralFiles(t *testing.T) {
	root := t.TempDir()
	r, st, session, closeRuntime := newDocumentDispatchRuntime(t, root)
	t.Cleanup(closeRuntime)
	uploaded := time.Now().Add(-2 * time.Minute)
	attachments := make([]app.MessageAttachment, 0, 2)
	for _, name := range []string{"apple-plan.txt", "bike-plan.txt"} {
		rel := "conversation-files/" + strings.TrimSuffix(name, ".txt") + "/" + name
		if err := os.MkdirAll(filepath.Dir(filepath.Join(root, rel)), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, rel), []byte(name), 0400); err != nil {
			t.Fatal(err)
		}
		attachments = append(attachments, app.MessageAttachment{ArtifactID: name, Name: name, RelPath: rel, Source: "conversation_attachment", SHA256: testSHA256(name), Bytes: len(name), ContentType: "text/plain"})
	}
	upload, err := st.AddMessage(t.Context(), app.Message{ID: "upload", SessionID: session.ID, Role: "user", Content: "这是两个计划", CreatedAt: uploaded, Attachments: attachments})
	if err != nil {
		t.Fatal(err)
	}
	if err := documentworkflow.RecordMessageDocuments(t.Context(), r, session, upload); err != nil {
		t.Fatal(err)
	}
	for index, attachment := range attachments {
		done := uploaded.Add(time.Duration(index+1) * time.Second)
		call := app.ToolCall{ID: "tc_read_" + attachment.Name, SessionID: session.ID, RunID: "run_read", Tool: "files.read",
			Capability: app.ToolCapabilityDocumentRead, Arguments: map[string]any{"path": attachment.RelPath},
			Status: app.ToolCallStatusCompleted, StartedAt: done, CompletedAt: &done}
		if err := documentworkflow.RecordDocumentToolActivity(t.Context(), r, call); err != nil {
			t.Fatal(err)
		}
	}
	asked, err := r.HandleMessageWithAttachmentsIdempotent(t.Context(), session.ID, "send_request", "run_send", "把文件发给我", nil)
	if err != nil {
		t.Fatal(err)
	}
	if asked.Run.State != "approval_pending" || len(asked.Approvals) != 1 || asked.Approvals[0].InputForm == nil {
		t.Fatalf("no clarification card: state=%s attachments=%d %q", asked.Run.State, len(asked.Message.Attachments), asked.Message.Content)
	}
	options := asked.Approvals[0].InputForm.Entries[0].Fields[0].Options
	if len(options) != 2 || !strings.HasPrefix(options[0].Label, "bike-plan.txt") && !strings.HasPrefix(options[1].Label, "bike-plan.txt") {
		t.Fatalf("card choices=%+v", options)
	}
}
