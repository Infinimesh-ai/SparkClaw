package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	documentworkflow "github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/documents"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

func TestPureDeliveryHistoricalFileBypassesScoringAndVersionsOutput(t *testing.T) {
	root := t.TempDir()
	input := []byte("original file\n")
	rel := "conversation-files/original/report.md"
	if err := os.MkdirAll(filepath.Dir(filepath.Join(root, rel)), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, rel), input, 0400); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "report.md"), []byte("existing output"), 0600); err != nil {
		t.Fatal(err)
	}
	r, st, session, closeRuntime := newDocumentDispatchRuntime(t, root)
	defer closeRuntime()
	_, err := st.AddMessage(t.Context(), app.Message{ID: "prior", SessionID: session.ID, Role: "assistant", Content: "文件已准备好。", CreatedAt: time.Now().Add(-time.Minute), Attachments: []app.MessageAttachment{{ArtifactID: "original", Name: "report.md", RelPath: rel, Source: "conversation_result", SHA256: testSHA256(string(input)), Bytes: len(input), ContentType: "text/markdown"}}})
	if err != nil {
		t.Fatal(err)
	}
	result, err := r.HandleMessage(t.Context(), session.ID, "把刚才的文件发给我")
	if err != nil {
		t.Fatal(err)
	}
	if result.Run.State != "completed" || result.RouteDecision == nil || result.RouteDecision.Slots.Operation != app.RouteOperationPublish {
		t.Fatalf("pure delivery did not complete: %+v %s", result.RouteDecision, result.Message.Content)
	}
	if result.WorkflowResult == nil || len(result.WorkflowResult.Content.Parts) != 1 || result.WorkflowResult.Content.Parts[0].Resource.Ref != "report-2.md" {
		t.Fatalf("output=%+v", result.WorkflowResult)
	}
	for _, call := range testListModelCalls(st, session.ID, result.Run.ID) {
		if call.Operation == "intent_decision" {
			t.Fatalf("pure delivery called the routing decision: %+v", call)
		}
	}
	preserved, _ := os.ReadFile(filepath.Join(root, rel))
	copy, _ := os.ReadFile(filepath.Join(root, "report-2.md"))
	if string(preserved) != string(input) || string(copy) != string(input) {
		t.Fatal("publication did not preserve input bytes")
	}
}
func TestPureDeliveryCurrentAttachmentCreatesIndependentOutput(t *testing.T) {
	for _, query := range []string{"把这个文件发给我", "把刚才的文件发给我"} {
		t.Run(query, func(t *testing.T) {
			root := t.TempDir()
			data := []byte("current original")
			if err := os.WriteFile(filepath.Join(root, "note.md"), data, 0600); err != nil {
				t.Fatal(err)
			}
			r, _, session, closeRuntime := newDocumentDispatchRuntime(t, root)
			defer closeRuntime()
			result, err := r.HandleMessageWithAttachments(t.Context(), session.ID, query, []app.MessageAttachment{{ArtifactID: "input", Name: "note.md", RelPath: "note.md", ContentType: "text/markdown", SHA256: testSHA256(string(data)), Bytes: len(data)}})
			if err != nil {
				t.Fatal(err)
			}
			if result.Run.State != "completed" || len(result.Message.Attachments) != 1 || result.Message.Attachments[0].RelPath != "note-2.md" {
				t.Fatalf("current input disappeared from outputs: %+v", result)
			}
			original, _ := os.ReadFile(filepath.Join(root, "note.md"))
			copy, _ := os.ReadFile(filepath.Join(root, "note-2.md"))
			if string(original) != string(data) || string(copy) != string(data) {
				t.Fatal("current file publication changed bytes")
			}
		})
	}
}

func TestPureDeliveryIncompleteCurrentFileSetCannotSelectSurvivingPeer(t *testing.T) {
	root := t.TempDir()
	data := []byte("surviving original")
	if err := os.WriteFile(filepath.Join(root, "note.md"), data, 0600); err != nil {
		t.Fatal(err)
	}
	r, _, session, closeRuntime := newDocumentDispatchRuntime(t, root)
	defer closeRuntime()
	ctx := WithSourceMessageFilesUnavailable(t.Context(), true)
	result, err := r.HandleMessageWithAttachments(ctx, session.ID, "把这个文件发给我", []app.MessageAttachment{{ArtifactID: "input", Name: "note.md", RelPath: "note.md", ContentType: "text/markdown", SHA256: testSHA256(string(data)), Bytes: len(data)}})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Message.Attachments) != 0 || !strings.Contains(result.Message.Content, "重新附加") {
		t.Fatalf("incomplete group silently selected surviving peer: %+v", result)
	}
	if _, err := os.Stat(filepath.Join(root, "note-2.md")); !os.IsNotExist(err) {
		t.Fatal("incomplete file set created a delivery copy")
	}
}

func TestConversationFileSplitCopiesAnExplicitCurrentAttachment(t *testing.T) {
	root := t.TempDir()
	data := []byte("reattached current file")
	if err := os.WriteFile(filepath.Join(root, "note.md"), data, 0600); err != nil {
		t.Fatal(err)
	}
	r, _, session, closeRuntime := newDocumentDispatchRuntime(t, root)
	defer closeRuntime()
	run := app.AgentRun{SessionID: session.ID}
	documents := documentworkflow.DocumentContextResolution{References: []documentworkflow.DocumentContextReference{{HandleID: "reattached", Name: "note.md", Ref: "note.md", SHA256: testSHA256(string(data)), Size: len(data)}}}
	routing, err := r.routePureDelivery(t.Context(), run, "把这个文件发给我", requestSplit{DeliveryMode: "current_route", DeliveryObjectKind: "conversation_file"}, DeliveryDirective{}, nil, nil, app.MessageSourceWeb, invocationHistory{}, documents, nil, "")
	if err != nil || routing.Publication == nil || len(routing.Publication.Parts) != 1 {
		t.Fatalf("current file was not bound: %+v %v", routing, err)
	}
	part, err := r.governWorkflowRequestPart(t.Context(), run, routing.Publication.Parts[0])
	if err != nil || part.Resource.Ref != "note-2.md" {
		t.Fatalf("conversation_file split reused an input excluded from result collection: %+v %v", part, err)
	}
	copy, err := os.ReadFile(filepath.Join(root, part.Resource.Ref))
	if err != nil || string(copy) != string(data) {
		t.Fatalf("independent result bytes differ: %v", err)
	}
}
