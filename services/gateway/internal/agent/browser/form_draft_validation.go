package browser

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	toolbrowser "github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub/browser"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolspec"
)

// ValidateToolPlan validates a planned form action (browser.type or
// browser.select) of the interaction (workflowprofile.ToolPlanProfile).
func (BrowserInteractionProfile) ValidateToolPlan(state *app.WorkflowState, plan workflowprofile.ToolPlan) error {
	if plan.Capability != app.ToolCapabilityBrowserFormType && plan.Capability != app.ToolCapabilityBrowserFormSelect {
		return nil
	}
	return ValidateFormActionPlan(state, plan)
}

// MaterializeToolSchemas narrows the form action schemas of the
// interaction (workflowprofile.ToolSchemaProfile).
func (BrowserInteractionProfile) MaterializeToolSchemas(definitions []app.ToolDefinition, state *app.WorkflowState, nodeID app.WorkflowNodeID) []app.ToolDefinition {
	return MaterializeFormDraftSchemas(definitions, state, nodeID)
}

// ValidateFormActionPlan checks a planned form action (browser.type or
// browser.select) of a form action workflow against the current snapshot
// generation, the draft boundary and the owner-supplied values.
func ValidateFormActionPlan(state *app.WorkflowState, plan workflowprofile.ToolPlan) error {
	if state == nil || state.Browser == nil || !workflowprofile.BrowserFormActionWorkflow(state) {
		return errors.New("browser form action is outside a browser form workflow")
	}
	if IsBrowserInteractionR4(state) {
		if BrowserInteractionActionCount(state) >= BrowserInteractionR4ActionCap(state) {
			return errors.New("browser interaction action limit reached")
		}
	} else if len(state.Browser.DraftActions) >= app.BrowserFormDraftMaxActions {
		return errors.New("browser form draft action limit reached")
	}
	node, ok := state.Nodes[plan.WorkflowNodeID]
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
	if IsBrowserInteractionR4(state) && !browserElementAcceptsAction(element, plan.Name) {
		optionCount, _ := strconv.Atoi(element.Attributes["option_count"])
		return toolbrowser.BrowserActionTargetMismatchError(plan.Name, element.Attributes["short_ref"], element.Attributes["role"], element.Attributes["name"], optionCount)
	}
	if !toolbrowser.BrowserDraftControlAllowed(plan.Name, element.Attributes["role"], element.Attributes["name"], element.Attributes["container"]) {
		return fmt.Errorf("browser form control %q is outside the reversible draft boundary", element.Attributes["name"])
	}
	if BrowserDraftElementAlreadyCompleted(state.Browser.DraftActions, element) {
		return fmt.Errorf("browser form control %q already has a completed draft action", element.Attributes["name"])
	}
	valueKey := "text"
	if plan.Name == toolspec.BrowserSelect {
		valueKey = "value"
	}
	if !toolbrowser.BrowserDraftValueAllowed(state.Route.Slots.Query, stringValue(plan.Args[valueKey])) {
		return errors.New("browser form value is not an exact owner-supplied value")
	}
	return nil
}

// MaterializeFormDraftSchemas narrows the uid of browser.type and
// browser.select to the current snapshot elements a form action may fill.
func MaterializeFormDraftSchemas(definitions []app.ToolDefinition, state *app.WorkflowState, nodeID app.WorkflowNodeID) []app.ToolDefinition {
	if !workflowprofile.BrowserFormActionWorkflow(state) {
		return definitions
	}
	node, ok := state.Nodes[nodeID]
	if !ok || node.Stage != BrowserStageChooseAndAct {
		return definitions
	}
	refs := CurrentBrowserSnapshotRefs(node.OutcomeRefs)
	out := make([]app.ToolDefinition, 0, len(definitions))
	for _, definition := range definitions {
		if definition.Name != toolspec.BrowserType && definition.Name != toolspec.BrowserSelect {
			out = append(out, definition)
			continue
		}
		allowed := []any{}
		for _, ref := range refs {
			if ref.Kind == "browser_element" &&
				browserElementAcceptsAction(ref, definition.Name) &&
				toolbrowser.BrowserDraftControlAllowed(definition.Name, ref.Attributes["role"], ref.Attributes["name"], ref.Attributes["container"]) &&
				!BrowserDraftElementAlreadyCompleted(state.Browser.DraftActions, ref) {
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
	return toolbrowser.BrowserActionFitsControl(tool, element.Attributes["role"], optionCount)
}

var cloneAnyMap = workflowprofile.CloneAnyMap
