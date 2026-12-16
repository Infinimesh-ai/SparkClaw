package documents

import (
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolspec"
)

type (
	AgentDocumentRouteGrounding = workflowprofile.DocumentRouteGrounding
	OrderedDocumentEditRule     = workflowprofile.OrderedDocumentEditRule
)

var CanonicalAgentDocumentKey = workflowprofile.CanonicalDocumentKey

func MaterializeDOCXMutationSchemas(definitions []app.ToolDefinition, _ app.DirectoryView, _ []app.ToolDirectoryEntryID) []app.ToolDefinition {
	projected := append([]app.ToolDefinition(nil), definitions...)
	for index := range projected {
		schema := cloneAnyMap(projected[index].InputSchema)
		properties, ok := anyMap(schema["properties"])
		if ok {
			properties = cloneAnyMap(properties)
			delete(properties, app.DocumentSourceSHA256Argument)
			schema["properties"] = properties
		}
		required := toolDefinitionRequiredArgs(schema)
		visibleRequired := make([]string, 0, len(required))
		for _, name := range required {
			if name != app.DocumentSourceSHA256Argument {
				visibleRequired = append(visibleRequired, name)
			}
		}
		schema["required"] = visibleRequired
		projected[index].InputSchema = schema
	}
	return projected
}

func MaterializePPTXMutationSchemas(definitions []app.ToolDefinition, _ app.DirectoryView, _ []app.ToolDirectoryEntryID) []app.ToolDefinition {
	projected := append([]app.ToolDefinition(nil), definitions...)
	for index := range projected {
		schema := cloneAnyMap(projected[index].InputSchema)
		properties, ok := anyMap(schema["properties"])
		if ok {
			properties = cloneAnyMap(properties)
			for _, name := range []string{"path", "output_path", app.DocumentSourceSHA256Argument} {
				delete(properties, name)
			}
			switch projected[index].Name {
			case toolspec.PPTXUpdateSlide, toolspec.PPTXDuplicateSlide, toolspec.PPTXDeleteSlide:
				delete(properties, "slide_index")
			}
			for _, name := range []string{"updates", "template_updates"} {
				if value, exists := properties[name]; exists {
					properties[name] = projectPPTXTextUpdateArraySchema(value)
				}
			}
			if value, exists := properties["slide_updates"]; exists {
				properties["slide_updates"] = projectPPTXSlideUpdatesSchema(value)
			}
			schema["properties"] = properties
			// Recompute required only when properties were actually projected:
			// with a non-map properties value the loop below would see a nil
			// map and silently empty the required list.
			required := toolDefinitionRequiredArgs(schema)
			visibleRequired := make([]string, 0, len(required))
			for _, name := range required {
				if _, visible := properties[name]; visible {
					visibleRequired = append(visibleRequired, name)
				}
			}
			schema["required"] = visibleRequired
		}
		projected[index].InputSchema = schema
	}
	return projected
}

const PPTXModelMaxTextUpdates = 16

func projectPPTXSlideUpdatesSchema(value any) any {
	arraySchema, ok := anyMap(value)
	if !ok {
		return value
	}
	projectedArray := cloneAnyMap(arraySchema)
	itemSchema, ok := anyMap(projectedArray["items"])
	if !ok {
		return projectedArray
	}
	projectedItem := cloneAnyMap(itemSchema)
	properties, ok := anyMap(projectedItem["properties"])
	if !ok {
		return projectedArray
	}
	projectedProperties := cloneAnyMap(properties)
	if updates, exists := projectedProperties["updates"]; exists {
		projectedProperties["updates"] = projectPPTXTextUpdateArraySchema(updates)
	}
	projectedItem["properties"] = projectedProperties
	projectedArray["items"] = projectedItem
	return projectedArray
}

func projectPPTXTextUpdateArraySchema(value any) any {
	arraySchema, ok := anyMap(value)
	if !ok {
		return value
	}
	projectedArray := cloneAnyMap(arraySchema)
	projectedArray["maxItems"] = float64(PPTXModelMaxTextUpdates)
	itemSchema, ok := anyMap(projectedArray["items"])
	if !ok {
		return projectedArray
	}
	projectedItem := cloneAnyMap(itemSchema)
	properties, ok := anyMap(projectedItem["properties"])
	if ok {
		projectedProperties := cloneAnyMap(properties)
		delete(projectedProperties, "old_text")
		delete(projectedProperties, "break_mode")
		if textSchema, exists := anyMap(projectedProperties["text"]); exists {
			textSchema = cloneAnyMap(textSchema)
			textSchema["minLength"] = float64(1)
			projectedProperties["text"] = textSchema
		}
		projectedItem["properties"] = projectedProperties
	}
	required := toolDefinitionRequiredArgs(projectedItem)
	visibleRequired := make([]string, 0, len(required))
	for _, name := range required {
		if name != "old_text" {
			visibleRequired = append(visibleRequired, name)
		}
	}
	projectedItem["required"] = visibleRequired
	projectedArray["items"] = projectedItem
	return projectedArray
}

// CommonDocumentEditRules are the edit step rules shared by every format.
func CommonDocumentEditRules() []OrderedDocumentEditRule {
	return []OrderedDocumentEditRule{
		{Order: 10, Text: "Use the owner's requested content change and the completed structured observation to distinguish replacement, insertion, deletion, append, style, row, cell, slide, and page operations."},
		{Order: 20, Text: "Apply minimum-change semantics when the observation already contains the requested target: modify, improve, polish, complete, update, revise, or rewrite means replace/update that existing target, not insert or append another overlapping block."},
		{Order: 30, Text: "Apply the same semantics across languages: 完善、润色、优化或改写 an existing located paragraph means replace that paragraph, not unsupported and not insertion."},
		{Order: 40, Text: "Choose insert, add, or append only when the owner explicitly requests a new block, row, or slide, or when the structured observation shows that the requested target does not exist."},
		{Order: 100, Text: "Return the typed unsupported outcome when the owner negates an edit, asks only to quote edit instructions, or requests troubleshooting without changing the document."},
	}
}
