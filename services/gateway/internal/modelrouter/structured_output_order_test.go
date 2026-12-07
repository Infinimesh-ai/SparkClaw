package modelrouter

import (
	"encoding/json"
	"testing"
)

func TestOrderedPropertiesMarshalInDeclarationOrder(t *testing.T) {
	schema := map[string]any{"type": "object", "properties": OrderedProperties{
		{Name: "type", Schema: map[string]any{"enum": []any{"action"}}},
		{Name: "tool", Schema: map[string]any{"type": "string"}},
		{Name: "arguments", Schema: map[string]any{"type": "object"}},
	}}
	raw, err := json.Marshal(schema)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"properties":{"type":{"enum":["action"]},"tool":{"type":"string"},"arguments":{"type":"object"}},"type":"object"}`
	if string(raw) != want {
		t.Fatalf("schema = %s\nwant     %s", raw, want)
	}
	if got, err := json.Marshal(OrderedProperties{}); err != nil || string(got) != "{}" {
		t.Fatalf("empty = %s, %v", got, err)
	}
}
