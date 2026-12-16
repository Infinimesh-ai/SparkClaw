package browser

import (
	"testing"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

// Every browser Workflow hands a takeover to the owner, not only the step
// loop.
func TestBrowserHandoffRunCoversEveryBrowserWorkflow(t *testing.T) {
	for _, id := range []app.WorkflowID{app.WorkflowBrowserInteraction, app.WorkflowBrowserAutomation, app.WorkflowBrowserPageRead} {
		if !browserHandoffRun(app.AgentRun{Workflow: &app.WorkflowState{Plan: app.WorkflowPlan{ProfileID: id}}}) {
			t.Fatalf("%s does not hand a takeover to the owner", id)
		}
	}
	if browserHandoffRun(app.AgentRun{Workflow: &app.WorkflowState{Plan: app.WorkflowPlan{ProfileID: app.WorkflowDocumentRead}}}) || browserHandoffRun(app.AgentRun{}) {
		t.Fatal("a run outside the browser Workflows handed a takeover to the owner")
	}
}

// A run with no snapshot yet (a page read, or an open taken over before its
// first snapshot) names the page its last completed open reached.
func TestLatestBrowserRunPageReadsTheSelectedOpenedPage(t *testing.T) {
	calls := []app.ToolCall{
		{RunID: "run_1", Tool: "browser.open", Status: app.ToolCallStatusCompleted, Result: map[string]any{
			"output": map[string]any{"pages": []any{
				map[string]any{"page_id": "page_1", "url": "https://other.example/"},
				map[string]any{"page_id": "page_2", "url": "https://example.com/article", "selected": true},
			}},
		}},
		{RunID: "run_1", Tool: "browser.read", Status: app.ToolCallStatusFailed},
		{RunID: "run_2", Tool: "browser.open", Status: app.ToolCallStatusCompleted, Result: map[string]any{"url": "https://elsewhere.example/"}},
	}
	pageID, url := latestBrowserRunPage(calls, "run_1")
	if pageID != "page_2" || url != "https://example.com/article" {
		t.Fatalf("latest run page = %q %q", pageID, url)
	}
	if _, url := latestBrowserRunPage(calls, "run_3"); url != "" {
		t.Fatalf("a run with no opened page named %q", url)
	}
}
