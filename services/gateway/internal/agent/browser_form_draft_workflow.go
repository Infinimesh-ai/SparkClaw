package agent

import (
	"strconv"
	"strings"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	toolbrowser "github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub/browser"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolspec"
)

func completedBrowserDraftControlNames(state *app.WorkflowState) []string {
	if state == nil || state.Browser == nil {
		return nil
	}
	names := []string{}
	seen := map[string]bool{}
	for _, action := range state.Browser.DraftActions {
		name := strings.TrimSpace(action.AccessibleName)
		key := strings.ToLower(name)
		if !action.Completed || name == "" || seen[key] {
			continue
		}
		seen[key] = true
		names = append(names, name)
	}
	return names
}

func browserFormDraftHasRequestedIncompleteControl(state *app.WorkflowState, refs []app.ResourceRef) bool {
	if state == nil || state.Browser == nil {
		return true
	}
	request := strings.ToLower(strings.TrimSpace(state.Route.Slots.Query))
	if request == "" {
		return true
	}
	for _, ref := range currentBrowserSnapshotRefs(refs) {
		name := strings.TrimSpace(ref.Attributes["name"])
		if ref.Kind != "browser_element" || name == "" || !strings.Contains(request, strings.ToLower(name)) {
			continue
		}
		role, container := ref.Attributes["role"], ref.Attributes["container"]
		if !toolbrowser.BrowserDraftControlAllowed(toolspec.BrowserType, role, name, container) &&
			!toolbrowser.BrowserDraftControlAllowed(toolspec.BrowserSelect, role, name, container) {
			continue
		}
		if !browserDraftElementAlreadyCompleted(state.Browser.DraftActions, ref) {
			return true
		}
	}
	return false
}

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
