package browser

import (
	"testing"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

// Every path into presentation (the finishing step, or an owner-requested
// screenshot first) must name the finished page, so presentation focuses it
// instead of opening its URL again.
func TestBrowserLoopPresentationNamesTheFinishedPage(t *testing.T) {
	state := &app.WorkflowState{Browser: &app.BrowserWorkflowState{Result: &app.BrowserResultEvidence{HiddenPageID: "page_3", HiddenSnapshotID: "snapshot_9"}}}
	refs := browserLoopWithResultTab(state, []app.ResourceRef{{Kind: "browser_result_url", Ref: "https://example.com/done"}})
	if len(refs) != 2 || refs[1].Kind != "browser_tab" || refs[1].Ref != "page_3" {
		t.Fatalf("presentation refs do not name the finished page: %#v", refs)
	}
	again := browserLoopWithResultTab(state, refs)
	if len(again) != 2 {
		t.Fatalf("the finished page was named twice: %#v", again)
	}
	plan := browserInteractionLoopPlan(4, true)
	for _, rule := range plan.Nodes[0].StageCapabilities {
		if rule.Stage == browserStagePresentVisible && (len(rule.Capabilities) != 1 || rule.Capabilities[0] != app.ToolCapabilityBrowserFocus) {
			t.Fatalf("presentation must focus the finished page, not open its URL: %#v", rule)
		}
		if rule.Stage == "assess_goal_visible" {
			t.Fatalf("the handed-back page must not be judged a second time: %#v", rule)
		}
	}
}
