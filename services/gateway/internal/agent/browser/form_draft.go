package browser

import (
	"strconv"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

func recordBrowserDraftAction(state *app.WorkflowState, refs []app.ResourceRef) {
	for _, ref := range refs {
		if ref.Kind != "browser_draft" {
			continue
		}
		sessionGeneration, _ := strconv.ParseUint(ref.Attributes["session_generation"], 10, 64)
		pageGeneration, _ := strconv.ParseUint(ref.Attributes["page_generation"], 10, 64)
		state.Browser.DraftActions = append(state.Browser.DraftActions, app.BrowserDraftAction{
			ActionID: ref.Attributes["action_id"], SessionGeneration: sessionGeneration, PageGeneration: pageGeneration,
			PageID: ref.Attributes["page_id"], SnapshotID: ref.Attributes["snapshot_id"], SnapshotDigest: ref.Attributes["snapshot_digest"],
			ElementRef: ref.Ref, Role: ref.Attributes["role"], AccessibleName: ref.Attributes["name"], FormContext: ref.Attributes["container"],
			Operation: ref.Attributes["operation"], ValueSource: ref.Attributes["value_source"], ValueDigest: ref.Attributes["value_digest"], Completed: true,
		})
		return
	}
}
