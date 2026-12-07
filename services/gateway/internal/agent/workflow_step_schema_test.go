package agent

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

// wireSchema returns the schema exactly as it is sent to the model server.
func wireSchema(t *testing.T, schema map[string]any) (string, map[string]any) {
	t.Helper()
	raw, err := json.Marshal(schema)
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	return string(raw), decoded
}

func variantProps(variant any) map[string]any {
	return variant.(map[string]any)["properties"].(map[string]any)
}

func TestWorkflowStepSchemaOffersEachVisibleToolAndFinal(t *testing.T) {
	readSchema := map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"required":             []any{"path"},
		"properties":           map[string]any{"path": map[string]any{"type": "string"}},
	}
	visible := []app.ToolDefinition{
		{Name: "files.read", InputSchema: readSchema},
		{Name: "browser.read"},
		{Name: "files.read", InputSchema: readSchema},
	}
	options := workflowStepChatOptions(visible)
	if options.StrictJSONSchema == nil || options.StrictJSONSchema.Name != workflowStepSchemaName {
		t.Fatalf("options = %#v, want strict schema %s", options, workflowStepSchemaName)
	}
	if options.ForceDisableThinking {
		t.Fatal("workflow step schema must not change the profile's thinking behavior")
	}
	_, schema := wireSchema(t, options.StrictJSONSchema.Schema)
	variants := schema["anyOf"].([]any)
	if len(variants) != 3 {
		t.Fatalf("variants = %d, want files.read, browser.read, final", len(variants))
	}
	tools := []string{}
	for _, variant := range variants[:2] {
		props := variantProps(variant)
		if got := props["type"].(map[string]any)["enum"]; !reflect.DeepEqual(got, []any{"action"}) {
			t.Fatalf("action type enum = %#v", got)
		}
		tools = append(tools, props["tool"].(map[string]any)["enum"].([]any)[0].(string))
	}
	if !reflect.DeepEqual(tools, []string{"files.read", "browser.read"}) {
		t.Fatalf("action tools = %v", tools)
	}
	if got := variantProps(variants[0])["arguments"]; !reflect.DeepEqual(got, readSchema) {
		t.Fatalf("files.read arguments = %#v, want the tool's input schema", got)
	}
	if got := variantProps(variants[1])["arguments"]; !reflect.DeepEqual(got, map[string]any{"type": "object"}) {
		t.Fatalf("browser.read arguments = %#v, want an open object", got)
	}
	if got := variantProps(variants[2])["type"].(map[string]any)["enum"]; !reflect.DeepEqual(got, []any{"final"}) {
		t.Fatalf("final type enum = %#v", got)
	}
}

func TestWorkflowStepSchemaSendsDecisionFieldsFirst(t *testing.T) {
	raw, _ := wireSchema(t, workflowStepSchema([]app.ToolDefinition{{Name: "files.read"}}))
	order := func(names ...string) {
		t.Helper()
		last := -1
		for _, name := range names {
			at := strings.Index(raw[last+1:], `"`+name+`":`)
			if at < 0 {
				t.Fatalf("%q not after previous field in %s", name, raw)
			}
			last += 1 + at
		}
	}
	order("type", "tool", "arguments", "reason", "type", "answer")
}

func TestWorkflowStepSchemaCopiesToolSchemas(t *testing.T) {
	input := map[string]any{"type": "object", "properties": map[string]any{"path": map[string]any{"type": "string"}}}
	args := workflowToolArgumentsSchema(input)
	args["properties"].(map[string]any)["path"].(map[string]any)["type"] = "integer"
	if input["properties"].(map[string]any)["path"].(map[string]any)["type"] != "string" {
		t.Fatal("schema construction must not share the ToolHub definition's maps")
	}
}

func TestWorkflowToolArgumentsSchemaClosesDeclaredObjectsForDecoding(t *testing.T) {
	input := map[string]any{
		"type": "object", "required": nil, "additionalProperties": true,
		"properties": map[string]any{
			"path":    map[string]any{"type": "string"},
			"options": map[string]any{"type": "object", "properties": map[string]any{"mode": map[string]any{"type": "string"}}},
			"payload": map[string]any{"type": "object"},
			"labels":  map[string]any{"type": "object", "properties": map[string]any{}, "additionalProperties": map[string]any{"type": "string"}},
			"rows":    map[string]any{"type": "array", "items": map[string]any{"type": "object", "properties": map[string]any{"id": map[string]any{"type": "integer"}}, "additionalProperties": true}},
			"pages":   map[string]any{"type": "array", "uniqueItems": true, "minItems": 1, "items": map[string]any{"type": "integer"}},
			"filters": map[string]any{"type": "object", "minProperties": 1},
			// A property may be named like a keyword; only keywords are dropped.
			"uniqueItems": map[string]any{"type": "boolean"},
		},
	}
	got := workflowToolArgumentsSchema(input)
	if _, ok := got["required"]; ok {
		t.Fatalf("null required must be dropped: %#v", got)
	}
	if got["additionalProperties"] != false {
		t.Fatalf("root additionalProperties = %#v, want false", got["additionalProperties"])
	}
	props := got["properties"].(map[string]any)
	if props["options"].(map[string]any)["additionalProperties"] != false {
		t.Fatal("nested declared object must be closed")
	}
	if _, ok := props["payload"].(map[string]any)["additionalProperties"]; ok {
		t.Fatal("object without declared properties must stay open")
	}
	if _, ok := props["labels"].(map[string]any)["additionalProperties"].(map[string]any); !ok {
		t.Fatal("explicit additionalProperties schema must be kept")
	}
	if props["rows"].(map[string]any)["items"].(map[string]any)["additionalProperties"] != false {
		t.Fatal("array item objects with declared properties must be closed")
	}
	pages := props["pages"].(map[string]any)
	if _, ok := pages["uniqueItems"]; ok || pages["minItems"] != float64(1) {
		t.Fatalf("pages = %#v, want uniqueItems dropped and minItems kept", pages)
	}
	if _, ok := props["filters"].(map[string]any)["minProperties"]; ok {
		t.Fatal("minProperties must be dropped from the decoding copy")
	}
	if _, ok := props["uniqueItems"]; !ok {
		t.Fatal("a property named uniqueItems must be kept")
	}
	if input["additionalProperties"] != true {
		t.Fatal("the ToolHub definition must not be modified")
	}
	if _, ok := input["properties"].(map[string]any)["pages"].(map[string]any)["uniqueItems"]; !ok {
		t.Fatal("the ToolHub definition must keep its validation keywords")
	}
}

func TestWorkflowStepSchemaWithoutToolsAllowsOnlyFinal(t *testing.T) {
	_, schema := wireSchema(t, workflowStepSchema(nil))
	variants := schema["anyOf"].([]any)
	if len(variants) != 1 {
		t.Fatalf("variants = %d, want final only", len(variants))
	}
	if _, ok := variantProps(variants[0])["answer"]; !ok {
		t.Fatalf("final variant = %#v", variants[0])
	}
}

func TestWorkflowStepSchemaOutputsParse(t *testing.T) {
	visible := []app.ToolDefinition{{Name: "files.read"}}
	for _, content := range []string{
		`{"type":"action","tool":"files.read","arguments":{"path":"a.txt"},"reason":"read it"}`,
		`{"type":"final","answer":"done"}`,
	} {
		if _, err := parseWorkflowStepOutput(content, visible); err != nil {
			t.Fatalf("parse %s: %v", content, err)
		}
	}
}
