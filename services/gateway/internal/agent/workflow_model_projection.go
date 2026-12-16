package agent

import (
	"slices"
	"sort"
	"strings"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolspec"
)

// workflowModelToolProjection removes arguments that Runtime can restore from
// the frozen Workflow state. ToolHub's registered definition remains the
// execution authority and validates the fully rebound arguments later.
func workflowModelToolProjection(run app.AgentRun, selectedEntries []app.ToolDirectoryEntryID, definitions []app.ToolDefinition) []app.ToolDefinition {
	if run.Workflow == nil || len(run.Workflow.ActiveNodeIDs) != 1 {
		return definitions
	}
	nodeID := run.Workflow.ActiveNodeIDs[0]
	node, ok := workflowprofile.PlanNode(run.Workflow.Plan, nodeID)
	if !ok {
		return definitions
	}
	state, ok := run.Workflow.Nodes[nodeID]
	if !ok {
		return definitions
	}

	projected := make([]app.ToolDefinition, len(definitions))
	copy(projected, definitions)
	for index := range projected {
		bound := runtimeBoundModelArguments(run, node, state, selectedEntries, projected[index])
		documentBound, documentRequired := scopedRead.BoundModelArguments(run, projected[index])
		for name := range documentBound {
			bound[name] = true
		}
		if len(bound) > 0 {
			projected[index].InputSchema = projectToolSchemaWithoutArguments(projected[index].InputSchema, bound)
		}
		if required := append(modelRequiredWorkflowArguments(selectedEntries, projected[index]), documentRequired...); len(required) > 0 {
			projected[index].InputSchema = requireToolSchemaArguments(projected[index].InputSchema, required)
		}
	}
	return projected
}

func workflowModelSemanticVariables(definitions []app.ToolDefinition) []string {
	variables := []string{}
	if len(definitions) > 1 {
		variables = append(variables, "eligible_tool")
	}
	for _, definition := range definitions {
		names := toolSchemaPropertyNames(definition.InputSchema)
		for _, name := range names {
			variables = append(variables, definition.Name+"."+name)
		}
	}
	if len(variables) == 0 && len(definitions) > 0 {
		variables = append(variables, "tool_invocation")
	}
	return uniqueWorkflowArgumentValues(variables)
}

// toolSchemaPropertyNames are the sorted argument names a tool schema
// declares, across its variants.
func toolSchemaPropertyNames(schema map[string]any) []string {
	names := []string{}
	properties, _ := workflowprofile.AnyMap(schema["properties"])
	for name := range properties {
		names = append(names, name)
	}
	variants, _ := toolSchemaVariants(schema)
	for _, raw := range variants {
		if variant, ok := workflowprofile.AnyMap(raw); ok {
			names = append(names, toolSchemaPropertyNames(variant)...)
		}
	}
	sort.Strings(names)
	return slices.Compact(names)
}

func modelRequiredWorkflowArguments(selectedEntries []app.ToolDirectoryEntryID, definition app.ToolDefinition) []string {
	required := []string{}
	for _, capability := range selectedWorkflowCapabilities(selectedEntries, definition) {
		if capability.Name != app.ToolCapabilityDocumentEdit {
			continue
		}
		policy, ok := registeredAgentDocumentFormatPolicies().Operation(
			capability.Qualifiers[app.CapabilityQualifierFormat],
			capability.Qualifiers[app.CapabilityQualifierOperation],
		)
		if ok {
			required = append(required, policy.ModelRequiredArguments...)
		}
	}
	return uniqueWorkflowArgumentValues(required)
}

func runtimeBoundModelArguments(run app.AgentRun, node app.WorkflowNode, state app.WorkflowNodeState, selectedEntries []app.ToolDirectoryEntryID, definition app.ToolDefinition) map[string]bool {
	bound := map[string]bool{}
	// Chat's existing read workflow is synchronization-only. The explicit
	// selector is available through the authenticated manual tool surface.
	if run.Workflow != nil && run.Workflow.Plan.ProfileID == app.WorkflowBrowserEmail && definition.Name == toolspec.EmailRead {
		bound["sent_match"] = true
	}
	capabilities := selectedWorkflowCapabilities(selectedEntries, definition)
	for _, capability := range capabilities {
		for qualifier := range capability.Qualifiers {
			if _, unique := uniqueSelectedQualifier(capabilities, capability.Name, qualifier); unique && toolDefinitionDeclaresArgument(definition, qualifier) {
				bound[qualifier] = true
			}
		}
		for _, binding := range node.ArgumentBindings {
			if binding.Capability != capability.Name || !runtimeOwnedWorkflowBinding(binding) || !toolDefinitionDeclaresArgument(definition, binding.Argument) {
				continue
			}
			if _, repeated := workflowIterationBinding(binding, node, state); repeated {
				// The iteration item is always the runtime's, even when the
				// first page has no cursor yet.
				bound[binding.Argument] = true
				continue
			}
			if _, resolved := runtimeBoundWorkflowArgument(run, node, state, binding); resolved {
				bound[binding.Argument] = true
			}
		}
		if capability.Name == app.ToolCapabilityDocumentEdit {
			policy, ok := registeredAgentDocumentFormatPolicies().Operation(
				capability.Qualifiers[app.CapabilityQualifierFormat],
				capability.Qualifiers[app.CapabilityQualifierOperation],
			)
			if ok {
				for _, argument := range policy.RuntimeBoundArguments {
					if toolDefinitionDeclaresArgument(definition, argument) {
						bound[argument] = true
					}
				}
			}
		}
	}
	return bound
}

func selectedWorkflowCapabilities(selectedEntries []app.ToolDirectoryEntryID, definition app.ToolDefinition) []app.CapabilityDescriptor {
	selected := make([]app.CapabilityDescriptor, 0, len(definition.Capabilities))
	for _, capability := range definition.Capabilities {
		if containsDirectoryEntryID(selectedEntries, directoryEntryID(definition, capability)) {
			selected = append(selected, capability)
		}
	}
	return selected
}

func runtimeOwnedWorkflowBinding(binding app.ArgumentBinding) bool {
	if binding.ResourceKind == "browser_element" {
		return false
	}
	return materializedWorkflowResourceKind(binding.ResourceKind)
}

func runtimeBoundWorkflowArgument(run app.AgentRun, node app.WorkflowNode, state app.WorkflowNodeState, binding app.ArgumentBinding) (string, bool) {
	if run.Workflow == nil {
		return "", false
	}
	if workflowprofile.IsBrowserInteraction(run.Workflow) &&
		(binding.Capability == app.ToolCapabilityBrowserFormType || binding.Capability == app.ToolCapabilityBrowserFormSelect) {
		if snapshot, ok := workflowprofile.CurrentBrowserSnapshot(state.OutcomeRefs); ok {
			var value string
			switch binding.Argument {
			case "page_id":
				value = snapshot.Attributes["page_id"]
			case "snapshot_id":
				value = snapshot.Ref
			case "session_generation", "page_generation":
				value = snapshot.Attributes[binding.Argument]
			}
			if strings.TrimSpace(value) != "" {
				return value, true
			}
		}
	}
	if binding.ResourceKind == "browser_snapshot" && browserWorkflowProfile(run.Workflow.Plan.ProfileID) {
		if snapshot, ok := workflowprofile.CurrentBrowserSnapshot(state.OutcomeRefs); ok {
			value := snapshot.Ref
			if binding.SourceKey != "" {
				value = snapshot.Attributes[binding.SourceKey]
			} else if binding.Argument != "snapshot_id" {
				value = snapshot.Attributes[binding.Argument]
			}
			if strings.TrimSpace(value) != "" {
				return value, true
			}
		}
	}
	values := workflowBoundArgumentValues(binding, node, run.Workflow.Intent, run.Workflow.Route, state)
	if len(values) != 1 || strings.TrimSpace(values[0]) == "" {
		return "", false
	}
	return values[0], true
}

func browserWorkflowProfile(profileID app.WorkflowID) bool {
	return profileID == app.WorkflowBrowserAutomation || profileID == app.WorkflowBrowserInteraction
}

// toolSchemaVariants are the alternative object schemas of a tool whose
// input is one of several shapes (anyOf), such as pdf.transform with one
// variant per materialized operation. An anyOf beside top-level properties
// only constrains those properties and is not a variant union.
func toolSchemaVariants(schema map[string]any) ([]any, bool) {
	if _, hasProperties := schema["properties"]; hasProperties {
		return nil, false
	}
	variants, ok := schema["anyOf"].([]any)
	return variants, ok && len(variants) > 0
}

// projectToolSchemaVariants applies project to every variant of a
// variant schema.
func projectToolSchemaVariants(schema map[string]any, project func(map[string]any) map[string]any) (map[string]any, bool) {
	variants, ok := toolSchemaVariants(schema)
	if !ok {
		return nil, false
	}
	projected := workflowprofile.CloneAnyMap(schema)
	out := make([]any, 0, len(variants))
	for _, raw := range variants {
		variant, isMap := workflowprofile.AnyMap(raw)
		if !isMap {
			out = append(out, raw)
			continue
		}
		out = append(out, project(variant))
	}
	projected["anyOf"] = out
	return projected, true
}

func projectToolSchemaWithoutArguments(schema map[string]any, removed map[string]bool) map[string]any {
	if projected, ok := projectToolSchemaVariants(schema, func(variant map[string]any) map[string]any {
		return projectToolSchemaWithoutArguments(variant, removed)
	}); ok {
		return projected
	}
	projected := workflowprofile.CloneAnyMap(schema)
	properties, ok := workflowprofile.AnyMap(projected["properties"])
	if !ok {
		return projected
	}
	properties = workflowprofile.CloneAnyMap(properties)
	for argument := range removed {
		delete(properties, argument)
	}
	projected["properties"] = properties

	required := workflowprofile.ToolDefinitionRequiredArgs(projected)
	visibleRequired := make([]string, 0, len(required))
	for _, argument := range required {
		if !removed[argument] {
			visibleRequired = append(visibleRequired, argument)
		}
	}
	sort.Strings(visibleRequired)
	projected["required"] = visibleRequired
	return projected
}

func requireToolSchemaArguments(schema map[string]any, required []string) map[string]any {
	if projected, ok := projectToolSchemaVariants(schema, func(variant map[string]any) map[string]any {
		return requireToolSchemaArguments(variant, required)
	}); ok {
		return projected
	}
	projected := workflowprofile.CloneAnyMap(schema)
	properties, ok := workflowprofile.AnyMap(projected["properties"])
	if !ok {
		return projected
	}
	visibleRequired := workflowprofile.ToolDefinitionRequiredArgs(projected)
	for _, argument := range required {
		if _, visible := properties[argument]; visible && !containsString(visibleRequired, argument) {
			visibleRequired = append(visibleRequired, argument)
		}
	}
	sort.Strings(visibleRequired)
	projected["required"] = visibleRequired
	return projected
}

func bindSelectedCapabilityQualifiers(state app.WorkflowNodeState, definition app.ToolDefinition, capabilityName string, args map[string]any) bool {
	changed := false
	capabilities := selectedWorkflowCapabilities(state.SelectedEntries, definition)
	for _, capability := range capabilities {
		if capability.Name != capabilityName {
			continue
		}
		for qualifier := range capability.Qualifiers {
			value, unique := uniqueSelectedQualifier(capabilities, capabilityName, qualifier)
			if !unique || !toolDefinitionDeclaresArgument(definition, qualifier) {
				continue
			}
			args[qualifier] = value
			changed = true
		}
	}
	return changed
}

// uniqueSelectedQualifier is the one value a qualifier takes across the
// selected capabilities named capabilityName. A qualifier with several
// values, such as the operation of pdf.transform when every PDF operation is
// materialized, is the model's to write.
func uniqueSelectedQualifier(capabilities []app.CapabilityDescriptor, capabilityName, qualifier string) (string, bool) {
	value := ""
	for _, capability := range capabilities {
		if capability.Name != capabilityName {
			continue
		}
		current := strings.TrimSpace(capability.Qualifiers[qualifier])
		if current == "" || value != "" && current != value {
			return "", false
		}
		value = current
	}
	return value, value != ""
}
