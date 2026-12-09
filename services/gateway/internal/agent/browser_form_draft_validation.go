package agent

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub"
)

func validateBrowserFormDraftPlan(run app.AgentRun, plan toolPlan) error {
	if run.Workflow == nil || run.Workflow.Browser == nil || !browserFormActionWorkflow(run.Workflow) {
		return errors.New("browser form action is outside a browser form workflow")
	}
	if isBrowserInteractionR4(run.Workflow) {
		if browserInteractionActionCount(run.Workflow) >= browserInteractionR4ActionCap(run.Workflow) {
			return errors.New("browser interaction action limit reached")
		}
	} else if len(run.Workflow.Browser.DraftActions) >= app.BrowserFormDraftMaxActions {
		return errors.New("browser form draft action limit reached")
	}
	node, ok := run.Workflow.Nodes[plan.WorkflowNodeID]
	if !ok || node.Status != app.WorkflowNodeActive {
		return errors.New("browser form action has no active workflow node")
	}
	snapshotID := strings.TrimSpace(stringValue(plan.Args["snapshot_id"]))
	pageID := strings.TrimSpace(stringValue(plan.Args["page_id"]))
	elementRef := strings.TrimSpace(stringValue(plan.Args["uid"]))
	var snapshot, element app.ResourceRef
	for _, ref := range node.OutcomeRefs {
		if ref.Kind == "browser_snapshot" && ref.Ref == snapshotID {
			snapshot = ref
		}
		if ref.Kind == "browser_element" && ref.Ref == elementRef && ref.Attributes["snapshot_id"] == snapshotID {
			element = ref
		}
	}
	if snapshot.Ref == "" || element.Ref == "" || snapshot.Attributes["page_id"] != pageID || element.Attributes["page_id"] != pageID ||
		intLikeValue(plan.Args["session_generation"]) != intLikeValue(snapshot.Attributes["session_generation"]) ||
		intLikeValue(plan.Args["page_generation"]) != intLikeValue(snapshot.Attributes["page_generation"]) {
		return errors.New("browser form action is not bound to the current snapshot generation")
	}
	if isBrowserInteractionR4(run.Workflow) && !browserElementAcceptsAction(element, plan.Name) {
		optionCount, _ := strconv.Atoi(element.Attributes["option_count"])
		return toolhub.BrowserActionTargetMismatchError(plan.Name, element.Attributes["short_ref"], element.Attributes["role"], element.Attributes["name"], optionCount)
	}
	if !toolhub.BrowserDraftControlAllowed(plan.Name, element.Attributes["role"], element.Attributes["name"], element.Attributes["container"]) {
		return fmt.Errorf("browser form control %q is outside the reversible draft boundary", element.Attributes["name"])
	}
	if browserDraftElementAlreadyCompleted(run.Workflow.Browser.DraftActions, element) {
		return fmt.Errorf("browser form control %q already has a completed draft action", element.Attributes["name"])
	}
	valueKey := "text"
	if plan.Name == "browser.select" {
		valueKey = "value"
	}
	if !toolhub.BrowserDraftValueAllowed(run.Workflow.Route.Slots.Query, stringValue(plan.Args[valueKey])) {
		return errors.New("browser form value is not an exact owner-supplied value")
	}
	return nil
}

// browserFormActionWorkflow reports a workflow whose action stage may type
// and select: the retired browser.form_draft (resume only) and the merged
// browser.interaction revision 4.
func browserFormActionWorkflow(state *app.WorkflowState) bool {
	return state != nil && (state.Plan.ProfileID == app.WorkflowBrowserFormDraft || isBrowserInteractionR4(state))
}

func materializeBrowserFormDraftSchemas(definitions []app.ToolDefinition, run app.AgentRun, nodeID app.WorkflowNodeID) []app.ToolDefinition {
	if !browserFormActionWorkflow(run.Workflow) {
		return definitions
	}
	node, ok := run.Workflow.Nodes[nodeID]
	if !ok || node.Stage != browserStageChooseAndDraft && node.Stage != browserStageChooseAndAct {
		return definitions
	}
	refs := currentBrowserSnapshotRefs(node.OutcomeRefs)
	out := make([]app.ToolDefinition, 0, len(definitions))
	for _, definition := range definitions {
		if definition.Name != "browser.type" && definition.Name != "browser.select" {
			out = append(out, definition)
			continue
		}
		allowed := []any{}
		for _, ref := range refs {
			if ref.Kind == "browser_element" &&
				browserElementAcceptsAction(ref, definition.Name) &&
				toolhub.BrowserDraftControlAllowed(definition.Name, ref.Attributes["role"], ref.Attributes["name"], ref.Attributes["container"]) &&
				!browserDraftElementAlreadyCompleted(run.Workflow.Browser.DraftActions, ref) {
				allowed = append(allowed, ref.Ref)
			}
		}
		if len(allowed) == 0 {
			continue
		}
		schema := cloneAnyMap(definition.InputSchema)
		properties, _ := anyMap(schema["properties"])
		properties = cloneAnyMap(properties)
		uid, _ := anyMap(properties["uid"])
		uid = cloneAnyMap(uid)
		uid["enum"] = allowed
		uid["description"] = "Copy one exact current snapshot ref from this enum; aliases and older refs are invalid."
		properties["uid"] = uid
		schema["properties"] = properties
		definition.InputSchema = schema
		out = append(out, definition)
	}
	return out
}

// browserElementAcceptsAction applies the role/option-list fit recorded on a
// snapshot element. Elements persisted before the record carried it are
// judged by the role allowlist alone, as before.
func browserElementAcceptsAction(element app.ResourceRef, tool string) bool {
	raw, recorded := element.Attributes["option_count"]
	if !recorded {
		return true
	}
	optionCount, err := strconv.Atoi(raw)
	if err != nil {
		return true
	}
	return toolhub.BrowserActionFitsControl(tool, element.Attributes["role"], optionCount)
}

func currentBrowserFormDraftSnapshot(refs []app.ResourceRef) (app.ResourceRef, bool) {
	for _, ref := range currentBrowserSnapshotRefs(refs) {
		if ref.Kind == "browser_snapshot" {
			return ref, true
		}
	}
	return app.ResourceRef{}, false
}

func browserDraftElementAlreadyCompleted(actions []app.BrowserDraftAction, ref app.ResourceRef) bool {
	fingerprint := browserDraftElementFingerprint(ref.Ref)
	for _, action := range actions {
		if !action.Completed || !strings.EqualFold(strings.TrimSpace(action.Role), strings.TrimSpace(ref.Attributes["role"])) ||
			!strings.EqualFold(strings.TrimSpace(action.AccessibleName), strings.TrimSpace(ref.Attributes["name"])) ||
			strings.TrimSpace(action.FormContext) != strings.TrimSpace(ref.Attributes["container"]) {
			continue
		}
		actionFingerprint := browserDraftElementFingerprint(action.ElementRef)
		if fingerprint == "" || actionFingerprint == "" || fingerprint == actionFingerprint {
			return true
		}
	}
	return false
}

func browserDraftElementFingerprint(ref string) string {
	index := strings.LastIndex(strings.TrimSpace(ref), ":")
	if index < 0 || index == len(ref)-1 {
		return ""
	}
	return ref[index+1:]
}

func cloneAnyMap(source map[string]any) map[string]any {
	if source == nil {
		return map[string]any{}
	}
	cloned := make(map[string]any, len(source))
	for key, value := range source {
		cloned[key] = value
	}
	return cloned
}
