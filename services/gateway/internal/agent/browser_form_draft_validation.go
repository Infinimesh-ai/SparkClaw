package agent

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	browserworkflow "github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/browser"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	toolbrowser "github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub/browser"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolspec"
)

func validateBrowserFormDraftPlan(run app.AgentRun, plan toolPlan) error {
	if run.Workflow == nil || run.Workflow.Browser == nil || !browserFormActionWorkflow(run.Workflow) {
		return errors.New("browser form action is outside a browser form workflow")
	}
	if browserworkflow.IsBrowserInteractionR4(run.Workflow) {
		if browserworkflow.BrowserInteractionActionCount(run.Workflow) >= browserworkflow.BrowserInteractionR4ActionCap(run.Workflow) {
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
	if browserworkflow.IsBrowserInteractionR4(run.Workflow) && !browserElementAcceptsAction(element, plan.Name) {
		optionCount, _ := strconv.Atoi(element.Attributes["option_count"])
		return toolbrowser.BrowserActionTargetMismatchError(plan.Name, element.Attributes["short_ref"], element.Attributes["role"], element.Attributes["name"], optionCount)
	}
	if !toolbrowser.BrowserDraftControlAllowed(plan.Name, element.Attributes["role"], element.Attributes["name"], element.Attributes["container"]) {
		return fmt.Errorf("browser form control %q is outside the reversible draft boundary", element.Attributes["name"])
	}
	if browserworkflow.BrowserDraftElementAlreadyCompleted(run.Workflow.Browser.DraftActions, element) {
		return fmt.Errorf("browser form control %q already has a completed draft action", element.Attributes["name"])
	}
	valueKey := "text"
	if plan.Name == toolspec.BrowserSelect {
		valueKey = "value"
	}
	if !toolbrowser.BrowserDraftValueAllowed(run.Workflow.Route.Slots.Query, stringValue(plan.Args[valueKey])) {
		return errors.New("browser form value is not an exact owner-supplied value")
	}
	return nil
}

// browserFormActionWorkflow reports a workflow whose action stage may type
// and select: browser.interaction revision 4.
func browserFormActionWorkflow(state *app.WorkflowState) bool {
	return browserworkflow.IsBrowserInteractionR4(state)
}

func materializeBrowserFormDraftSchemas(definitions []app.ToolDefinition, run app.AgentRun, nodeID app.WorkflowNodeID) []app.ToolDefinition {
	if !browserFormActionWorkflow(run.Workflow) {
		return definitions
	}
	node, ok := run.Workflow.Nodes[nodeID]
	if !ok || node.Stage != browserworkflow.BrowserStageChooseAndAct {
		return definitions
	}
	refs := browserworkflow.CurrentBrowserSnapshotRefs(node.OutcomeRefs)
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
				!browserworkflow.BrowserDraftElementAlreadyCompleted(run.Workflow.Browser.DraftActions, ref) {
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
