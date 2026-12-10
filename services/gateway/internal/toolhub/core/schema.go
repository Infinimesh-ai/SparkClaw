package core

// JSON Schema constructors shared by every tool definition.

func Schema(kind string, required []string, properties map[string]any) map[string]any {
	return map[string]any{
		"type":                 kind,
		"required":             required,
		"properties":           properties,
		"additionalProperties": true,
	}
}

func ObjectSchema(required []string, properties map[string]any) map[string]any {
	return Schema("object", required, properties)
}

func StrictObjectSchema(required []string, properties map[string]any) map[string]any {
	out := Schema("object", required, properties)
	out["additionalProperties"] = false
	return out
}

func StringSchema() map[string]any {
	return map[string]any{"type": "string"}
}

func IntegerSchema() map[string]any {
	return map[string]any{"type": "integer"}
}

func BooleanSchema() map[string]any {
	return map[string]any{"type": "boolean"}
}

func ObjectValueSchema() map[string]any {
	return map[string]any{"type": "object"}
}

func ArraySchema(item map[string]any) map[string]any {
	return map[string]any{"type": "array", "items": item}
}

func StringArraySchema() map[string]any {
	return ArraySchema(StringSchema())
}

func ScalarValueSchema() map[string]any {
	return map[string]any{"type": []any{"string", "number", "integer", "boolean", "null"}}
}
