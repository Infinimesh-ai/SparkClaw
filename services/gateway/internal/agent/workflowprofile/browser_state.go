package workflowprofile

import "github.com/Chiiz0/SparkClaw/services/gateway/internal/app"

// The browser Workflow state readers shared by the stage loop's argument
// binding and the browser Profiles of agent/browser.

// BrowserStageAssessGoalPrefix matches every assess_goal_* stage.
const BrowserStageAssessGoalPrefix = "assess_goal"

// BrowserActiveStage is the stage of the single active node, or "".
func BrowserActiveStage(state *app.WorkflowState) string {
	if state == nil || len(state.ActiveNodeIDs) != 1 {
		return ""
	}
	return state.Nodes[state.ActiveNodeIDs[0]].Stage
}

// CurrentBrowserSnapshotRefs are the pages, the latest snapshot and that
// snapshot's elements among refs.
func CurrentBrowserSnapshotRefs(refs []app.ResourceRef) []app.ResourceRef {
	currentSnapshot := ""
	for index := len(refs) - 1; index >= 0; index-- {
		if refs[index].Kind == "browser_snapshot" {
			currentSnapshot = refs[index].Ref
			break
		}
	}
	out := []app.ResourceRef{}
	for _, ref := range refs {
		switch ref.Kind {
		case "browser_page", "browser_snapshot":
			if ref.Kind == "browser_snapshot" && ref.Ref != currentSnapshot {
				continue
			}
			out = append(out, ref)
		case "browser_element":
			if ref.Attributes["snapshot_id"] == currentSnapshot {
				out = append(out, ref)
			}
		}
	}
	return out
}

// CurrentBrowserSnapshot is the latest snapshot among refs.
func CurrentBrowserSnapshot(refs []app.ResourceRef) (app.ResourceRef, bool) {
	for _, ref := range CurrentBrowserSnapshotRefs(refs) {
		if ref.Kind == "browser_snapshot" {
			return ref, true
		}
	}
	return app.ResourceRef{}, false
}

// IsBrowserInteractionR4 reports a browser.interaction Workflow of
// revision 4 or later.
func IsBrowserInteractionR4(state *app.WorkflowState) bool {
	return state != nil && state.Plan.ProfileID == app.WorkflowBrowserInteraction && state.Plan.ProfileRevision >= app.BrowserWorkflowRevision4
}

// BrowserFormActionWorkflow reports a workflow whose action stage may type
// and select: browser.interaction revision 4.
func BrowserFormActionWorkflow(state *app.WorkflowState) bool {
	return IsBrowserInteractionR4(state)
}
