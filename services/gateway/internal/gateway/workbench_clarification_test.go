package gateway

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/storetest"
)

// An ambiguous request waits on a clarification card. Choosing on the card
// runs the original request once, in the same run, with the chosen file.
func TestWorkbenchClarificationCardChoiceRunsTheOriginalRequestOnce(t *testing.T) {
	root := t.TempDir()
	s, st := admissionServer(t, root)
	session, err := st.CreateSessionWithScope(t.Context(), "clarification card", app.DefaultOwnerID, root, "webchat", false)
	if err != nil {
		t.Fatal(err)
	}
	var attachments []app.MessageAttachment
	for _, id := range []string{"file_a", "file_b"} {
		rel := "conversation-files/" + id + "/report.md"
		if err := os.MkdirAll(filepath.Dir(filepath.Join(root, rel)), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, rel), []byte(id), 0400); err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256([]byte(id))
		attachments = append(attachments, app.MessageAttachment{ArtifactID: id, Name: "report.md", RelPath: rel, Source: "conversation_result", SHA256: hex.EncodeToString(sum[:]), Bytes: len(id), ContentType: "text/markdown"})
	}
	if _, err = st.AddMessage(t.Context(), app.Message{ID: "source_files", SessionID: session.ID, Role: "assistant", Content: "两个文件。", CreatedAt: time.Now().Add(-time.Minute), Attachments: attachments}); err != nil {
		t.Fatal(err)
	}
	asked := admissionHTTP(s, "POST", "/api/sessions/"+session.ID+"/messages", admissionToken, `{"request_id":"`+testWorkbenchRequestID()+`","content":"把刚才的文件发给我"}`)
	var question agent.Result
	if asked.Code != 201 || json.Unmarshal(asked.Body.Bytes(), &question) != nil || question.Run.State != "approval_pending" || len(question.Approvals) != 1 {
		t.Fatalf("question=%d %s", asked.Code, asked.Body.String())
	}
	card := question.Approvals[0]
	if card.InputForm == nil || len(card.InputForm.Entries[0].Fields[0].Options) != 2 {
		t.Fatalf("card=%+v", card)
	}
	if _, err := os.Stat(filepath.Join(root, "report.md")); !os.IsNotExist(err) {
		t.Fatal("the question published a file")
	}
	body := `{"digest":"` + card.InputFormDigest + `","input_schema_version":1,"inputs":{"clarification":{"choice":"2"}}}`
	answered := admissionHTTP(s, "POST", "/api/approvals/"+card.ID+"/approve", admissionToken, body)
	if answered.Code != 200 {
		t.Fatalf("answer=%d %s", answered.Code, answered.Body.String())
	}
	run, _, _ := st.GetRun(t.Context(), question.Run.ID)
	if run.State != "completed" {
		t.Fatalf("run state=%s", run.State)
	}
	var published []app.Message
	for _, m := range storetest.MustListMessages(t, st, session.ID) {
		if m.RunID == run.ID && len(m.Attachments) == 1 {
			published = append(published, m)
		}
	}
	if len(published) != 1 {
		t.Fatalf("published %d messages", len(published))
	}
	got, err := os.ReadFile(filepath.Join(root, published[0].Attachments[0].RelPath))
	if err != nil || string(got) != "file_b" {
		t.Fatalf("published %q %v, want the chosen file_b", got, err)
	}
	again := admissionHTTP(s, "POST", "/api/approvals/"+card.ID+"/approve", admissionToken, body)
	if again.Code != 200 {
		t.Fatalf("replayed answer=%d %s", again.Code, again.Body.String())
	}
	count := 0
	for _, m := range storetest.MustListMessages(t, st, session.ID) {
		if m.RunID == run.ID && len(m.Attachments) == 1 {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("a replayed answer published again: %d", count)
	}
}
