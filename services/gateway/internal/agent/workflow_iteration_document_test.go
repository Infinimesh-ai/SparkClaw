package agent

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	documentworkflow "github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/documents"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

func TestDocumentReadIteratesEveryNamedFile(t *testing.T) {
	runtime, st, session, closeRuntime := newWorkflowE2ERuntime(t, nil)
	defer closeRuntime()
	names := []string{"a.md", "b.txt", "c.md"}
	for index, name := range names {
		body := fmt.Sprintf("# File %d\n\nThe file %s records fact number %d.\n", index+1, name, index+1)
		if err := os.WriteFile(filepath.Join(session.WorkspaceRoot, name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	result, err := runtime.HandleMessage(t.Context(), session.ID, "Summarize a.md, b.txt and c.md")
	if err != nil {
		t.Fatal(err)
	}
	if result.RouteDecision == nil || !slices.Equal(result.RouteDecision.Slots.TargetRefs, names) {
		t.Fatalf("all three files should be grounded in order: %#v", result.RouteDecision)
	}
	read := []string{}
	for _, call := range testListToolCalls(st, session.ID) {
		if call.RunID == result.Run.ID && call.Tool != "" {
			read = append(read, call.Tool+":"+fmt.Sprint(call.Arguments["path"]))
		}
	}
	if len(read) != 3 || !strings.HasSuffix(read[0], ":a.md") || !strings.HasSuffix(read[1], ":b.txt") || !strings.HasSuffix(read[2], ":c.md") {
		t.Fatalf("each file should be read once in order: %q", read)
	}
	workflow := result.Run.Workflow
	if workflow == nil || workflow.Status != app.WorkflowStatusSucceeded || workflow.Plan.ProfileRevision != 13 {
		t.Fatalf("multi-file read should succeed: %#v", workflow)
	}
	it := workflow.Nodes[documentworkflow.DocumentReadNodeID].Iteration
	if it == nil || len(it.Items) != 3 {
		t.Fatalf("coverage missing: %#v", it)
	}
	for _, item := range it.Items {
		if item.Status != app.IterationItemSucceeded || item.Facts["document_format"] == "" {
			t.Fatalf("every file should be covered with its own format: %#v", it.Items)
		}
	}
	if strings.TrimSpace(result.Message.Content) == "" {
		t.Fatal("final synthesis should answer")
	}
}

func TestDocumentEditKeepsOneTarget(t *testing.T) {
	runtime, _, session, closeRuntime := newWorkflowE2ERuntime(t, nil)
	defer closeRuntime()
	for _, name := range []string{"a.md", "b.md"} {
		if err := os.WriteFile(filepath.Join(session.WorkspaceRoot, name), []byte("# x\n\nbody\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	result, err := runtime.HandleMessage(t.Context(), session.ID, "Edit a.md and b.md: replace body with text")
	if err != nil {
		t.Fatal(err)
	}
	if result.RouteDecision != nil && len(result.RouteDecision.Slots.TargetRefs) > 0 {
		t.Fatalf("edits must not iterate several documents: %#v", result.RouteDecision)
	}
}
