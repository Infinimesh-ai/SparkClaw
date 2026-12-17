package modelrouter

import (
	"encoding/json"
	"testing"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/config"
)

// The request carries no string length bound, keeps every other rule and the
// property order, and leaves the caller's schema as it was.
func TestRequestSchemaHasNoStringLengthBounds(t *testing.T) {
	bounded := map[string]any{"type": "string", "minLength": 1, "maxLength": 8}
	schema := map[string]any{"type": "object", "additionalProperties": false, "required": []string{"z", "a", "maxLength"}, "properties": OrderedProperties{
		{Name: "z", Schema: bounded},
		{Name: "a", Schema: map[string]any{"anyOf": []any{map[string]any{"type": "array", "minItems": 1, "items": bounded}, map[string]any{"type": "null"}}}},
		{Name: "maxLength", Schema: map[string]any{"type": "object", "properties": map[string]any{"minLength": map[string]any{"type": "string", "pattern": "^x$", "enum": []any{"x"}}}}},
	}}
	body := map[string]any{}
	if err := (ChatOptions{StrictJSONSchema: &StrictJSONSchema{Name: "x", Schema: schema}}).applyToRequest(body, config.ModelProfile{}); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(body["response_format"].(map[string]any)["json_schema"].(map[string]any)["schema"])
	if err != nil {
		t.Fatal(err)
	}
	want := `{"additionalProperties":false,"properties":{"z":{"type":"string"},"a":{"anyOf":[{"items":{"type":"string"},"minItems":1,"type":"array"},{"type":"null"}]},"maxLength":{"properties":{"minLength":{"enum":["x"],"pattern":"^x$","type":"string"}},"type":"object"}},"required":["z","a","maxLength"],"type":"object"}`
	if string(raw) != want {
		t.Fatalf("schema = %s\nwant     %s", raw, want)
	}
	if bounded["minLength"] != 1 || bounded["maxLength"] != 8 {
		t.Fatal("the caller's schema was changed")
	}
}
