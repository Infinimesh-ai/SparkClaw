package agent

import (
	"encoding/json"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/modelrouter"
)

// workflowStepSchemaName names the decoding contract for one workflow step.
const workflowStepSchemaName = "workflow_step_v1"

// workflowStepChatOptions constrains a workflow step's output at decoding time.
// The schema is built from the tools this step exposes, not from any model's
// output habits: the model picks either an action on one visible tool, with
// that tool's own argument schema, or a final answer, as equal alternatives.
// Thinking behavior is left to the selected profile, as before.
// parseWorkflowStepOutput and ToolHub validation stay authoritative.
func workflowStepChatOptions(visible []app.ToolDefinition) modelrouter.ChatOptions {
	return workflowStepChatOptionsFor(visible, true)
}

// workflowStepChatOptionsFor drops the final answer text when the Profile
// synthesizes the user-visible answer afterwards (finalAnswer false).
func workflowStepChatOptionsFor(visible []app.ToolDefinition, finalAnswer bool) modelrouter.ChatOptions {
	description := "One workflow step: an action on one visible tool, or a final answer."
	if !finalAnswer {
		description = "One workflow step: an action on one visible tool, or final when the stage is complete."
	}
	return modelrouter.ChatOptions{StrictJSONSchema: &modelrouter.StrictJSONSchema{
		Name:        workflowStepSchemaName,
		Description: description,
		Schema:      workflowStepSchemaFor(visible, finalAnswer),
	}}
}

// workflowStepActionsOnlyChatOptions is the step contract of a stage that
// ends only through one of its tools: an action, never a final.
func workflowStepActionsOnlyChatOptions(visible []app.ToolDefinition) modelrouter.ChatOptions {
	return workflowStepActionsChatOptions(visible, false)
}

// workflowStepActionsChatOptions is the actions-only contract; with
// unsupported it also offers the stage's typed unsupported outcome, and
// still no free final.
func workflowStepActionsChatOptions(visible []app.ToolDefinition, unsupported bool) modelrouter.ChatOptions {
	schema := workflowStepSchemaFor(visible, true)
	variants, _ := schema["anyOf"].([]any)
	variants = variants[:len(variants)-1]
	description := "One workflow step: an action on one visible tool."
	if unsupported {
		variants = append(variants, workflowStepUnsupportedVariant())
		description = "One workflow step: an action on one visible tool, or unsupported when no visible tool implements the request."
	}
	schema["anyOf"] = variants
	return modelrouter.ChatOptions{StrictJSONSchema: &modelrouter.StrictJSONSchema{
		Name:        workflowStepSchemaName,
		Description: description,
		Schema:      schema,
	}}
}

// workflowStepUnsupportedStatus is the status of the typed unsupported
// outcome.
const workflowStepUnsupportedStatus = "unsupported"

// workflowStepUnsupportedVariant is the typed unsupported outcome: a final
// with a fixed status and nothing else.
func workflowStepUnsupportedVariant() map[string]any {
	return map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"required":             []any{"type", "status"},
		"properties": modelrouter.OrderedProperties{
			{Name: "type", Schema: map[string]any{"type": "string", "enum": []any{"final"}}},
			{Name: "status", Schema: map[string]any{"type": "string", "enum": []any{workflowStepUnsupportedStatus}}},
		},
	}
}

// workflowStepChatOptionsForStage is the step contract under the stage's
// decoding constraints.
func workflowStepChatOptionsForStage(visible []app.ToolDefinition, stage workflowprofile.StageContext) modelrouter.ChatOptions {
	unsupported := stage.UnsupportedReasonCode != ""
	if stage.ActionsOnly {
		return workflowStepActionsChatOptions(visible, unsupported)
	}
	options := workflowStepChatOptionsFor(visible, !stage.FinalizedByModel)
	if unsupported {
		variants, _ := options.StrictJSONSchema.Schema["anyOf"].([]any)
		final := variants[len(variants)-1]
		options.StrictJSONSchema.Schema["anyOf"] = append(append(variants[:len(variants)-1:len(variants)-1], workflowStepUnsupportedVariant()), final)
	}
	return options
}

// workflowGatherStepChatOptions is the step contract of a gathering stage:
// the final carries the sufficiency verdict. While the floor is unmet the
// verdict may only be "unavailable", so the model cannot end the loop early
// by claiming enough evidence.
func workflowGatherStepChatOptions(visible []app.ToolDefinition, gather workflowprofile.GatherStage) modelrouter.ChatOptions {
	return modelrouter.ChatOptions{StrictJSONSchema: &modelrouter.StrictJSONSchema{
		Name:        workflowStepSchemaName,
		Description: "One evidence-gathering step: an action on one visible tool, or final with the verdict on the gathered evidence.",
		Schema:      workflowGatherStepSchema(visible, gather),
	}}
}

func workflowGatherStepSchema(visible []app.ToolDefinition, gather workflowprofile.GatherStage) map[string]any {
	schema := workflowStepSchemaFor(visible, false)
	variants := schema["anyOf"].([]any)
	statuses := []any{string(app.GatherUnavailable)}
	if gather.FloorMet {
		statuses = []any{string(app.GatherSufficient), string(app.GatherPartial), string(app.GatherUnavailable)}
	}
	// No maxItems or maxLength here: a grammar that blocks the model makes
	// it emit whitespace up to max_tokens. Runtime bounds the list after
	// parsing.
	variants[len(variants)-1] = map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"required":             []any{"type", "status", "missing"},
		"properties": modelrouter.OrderedProperties{
			{Name: "type", Schema: map[string]any{"type": "string", "enum": []any{"final"}}},
			{Name: "status", Schema: map[string]any{"type": "string", "enum": statuses}},
			{Name: "missing", Schema: map[string]any{"type": "array", "items": map[string]any{"type": "string"}}},
		},
	}
	return schema
}

func workflowStepSchema(visible []app.ToolDefinition) map[string]any {
	return workflowStepSchemaFor(visible, true)
}

func workflowStepSchemaFor(visible []app.ToolDefinition, finalAnswer bool) map[string]any {
	variants := make([]any, 0, len(visible)+1)
	seen := make(map[string]bool, len(visible))
	for _, tool := range visible {
		if tool.Name == "" || seen[tool.Name] {
			continue
		}
		seen[tool.Name] = true
		// Decoding follows property order: decide action, then the tool, then
		// its arguments, then the reason.
		variants = append(variants, map[string]any{
			"type":                 "object",
			"additionalProperties": false,
			"required":             []any{"type", "tool", "arguments", "reason"},
			"properties": modelrouter.OrderedProperties{
				{Name: "type", Schema: map[string]any{"type": "string", "enum": []any{"action"}}},
				{Name: "tool", Schema: map[string]any{"type": "string", "enum": []any{tool.Name}}},
				{Name: "arguments", Schema: workflowToolArgumentsSchema(tool.InputSchema)},
				{Name: "reason", Schema: map[string]any{"type": "string"}},
			},
		})
	}
	final := map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"required":             []any{"type", "answer"},
		"properties": modelrouter.OrderedProperties{
			{Name: "type", Schema: map[string]any{"type": "string", "enum": []any{"final"}}},
			{Name: "answer", Schema: map[string]any{"type": "string", "minLength": 1}},
		},
	}
	if !finalAnswer {
		final["required"] = []any{"type"}
		final["properties"] = modelrouter.OrderedProperties{
			{Name: "type", Schema: map[string]any{"type": "string", "enum": []any{"final"}}},
		}
	}
	variants = append(variants, final)
	return map[string]any{"anyOf": variants}
}

// decodingUnsupportedKeywords are JSON Schema keywords that only validate a
// finished value and that xgrammar rejects. They are removed from the decoding
// copy only.
var decodingUnsupportedKeywords = map[string]bool{
	"uniqueItems":   true,
	"minProperties": true,
	"maxProperties": true,
}

// workflowToolArgumentsSchema returns a private decoding copy of a tool's input
// schema, or an open object when the tool declares none. ToolHub's own
// validation of the executed arguments is unchanged.
func workflowToolArgumentsSchema(input map[string]any) map[string]any {
	if len(input) == 0 {
		return map[string]any{"type": "object"}
	}
	raw, err := json.Marshal(input)
	if err != nil {
		return map[string]any{"type": "object"}
	}
	var copied map[string]any
	if err := json.Unmarshal(raw, &copied); err != nil {
		return map[string]any{"type": "object"}
	}
	return closeDeclaredObjects(copied).(map[string]any)
}

// closeDeclaredObjects prepares a ToolHub schema for constrained decoding:
//   - null keywords are dropped (a nil required list marshals to null, which
//     grammar compilers reject);
//   - an object that declares properties may only carry those properties.
//     ToolHub's schema helper marks every object open by default, and an open
//     object lets the decoder invent fields until it runs out of tokens.
//
// Objects without declared properties stay open, and an explicit
// additionalProperties schema is kept. Validation-only keywords that grammar
// backends do not all support are dropped; ToolHub still enforces them.
func closeDeclaredObjects(node any) any {
	switch value := node.(type) {
	case map[string]any:
		for key, child := range value {
			if child == nil || decodingUnsupportedKeywords[key] {
				delete(value, key)
				continue
			}
			if key == "properties" {
				if props, ok := child.(map[string]any); ok {
					for name, prop := range props {
						props[name] = closeDeclaredObjects(prop)
					}
				}
				continue
			}
			value[key] = closeDeclaredObjects(child)
		}
		if _, declared := value["properties"].(map[string]any); declared {
			if open, isBool := value["additionalProperties"].(bool); open || !isBool {
				if _, isSchema := value["additionalProperties"].(map[string]any); !isSchema {
					value["additionalProperties"] = false
				}
			}
		}
		return value
	case []any:
		for index, child := range value {
			value[index] = closeDeclaredObjects(child)
		}
		return value
	default:
		return node
	}
}

// workflowToolsWithDecodingEnums is the decoding copy of the visible tools:
// each argument named in enums is narrowed to its allowed values. The
// prompt was rendered from the plain tools; only the grammar sees the
// enums, so a long list is not printed into the prompt.
func workflowToolsWithDecodingEnums(visible []app.ToolDefinition, enums map[string]map[string][]string) []app.ToolDefinition {
	if len(enums) == 0 {
		return visible
	}
	out := make([]app.ToolDefinition, len(visible))
	copy(out, visible)
	for index, tool := range out {
		arguments, ok := enums[tool.Name]
		if !ok || len(arguments) == 0 {
			continue
		}
		schema := workflowprofile.CloneAnyMap(tool.InputSchema)
		properties, _ := workflowprofile.AnyMap(schema["properties"])
		properties = workflowprofile.CloneAnyMap(properties)
		for argument, values := range arguments {
			property, declared := workflowprofile.AnyMap(properties[argument])
			if !declared || len(values) == 0 {
				continue
			}
			property = workflowprofile.CloneAnyMap(property)
			allowed := make([]any, 0, len(values))
			for _, value := range values {
				allowed = append(allowed, value)
			}
			property["enum"] = allowed
			properties[argument] = property
		}
		schema["properties"] = properties
		out[index].InputSchema = schema
	}
	return out
}
