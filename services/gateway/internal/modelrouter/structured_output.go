package modelrouter

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/config"
)

// StrictJSONSchema describes one OpenAI-compatible strict structured-output
// contract. Runtime validation remains authoritative after model generation.
type StrictJSONSchema struct {
	Name        string
	Description string
	Schema      map[string]any
}

// ChatOptions applies to one chat invocation without changing the selected
// profile's behavior for other model consumers. Model traits such as the
// thinking switch are not options: they come from the capacity profile.
type ChatOptions struct {
	StrictJSONSchema *StrictJSONSchema
}

func (options ChatOptions) validate() error {
	if options.StrictJSONSchema == nil {
		return nil
	}
	return validateStrictJSONSchema(*options.StrictJSONSchema)
}

// applyThinking writes the profile's thinking switch into a chat request.
func applyThinking(body map[string]any, profile config.ModelProfile) {
	switch profile.Thinking {
	case config.ThinkingOff:
		body["chat_template_kwargs"] = map[string]any{"enable_thinking": false}
	case config.ThinkingOn:
		body["chat_template_kwargs"] = map[string]any{"enable_thinking": true}
	}
}

func (options ChatOptions) applyToRequest(body map[string]any, profile config.ModelProfile) error {
	applyThinking(body, profile)
	if options.StrictJSONSchema == nil {
		return nil
	}
	if err := options.validate(); err != nil {
		return err
	}
	jsonSchema := map[string]any{
		"name":   strings.TrimSpace(options.StrictJSONSchema.Name),
		"strict": true,
		"schema": decodingSchema(options.StrictJSONSchema.Schema),
	}
	if description := strings.TrimSpace(options.StrictJSONSchema.Description); description != "" {
		jsonSchema["description"] = description
	}
	body["response_format"] = map[string]any{
		"type":        "json_schema",
		"json_schema": jsonSchema,
	}
	return nil
}

// decodingSchema is the copy of a schema the decoder enforces, without string
// length bounds. Guided decoders compile a bounded string to a character run
// that has no escapes, so the model cannot write a line break, a double quote
// or a backslash in it: a mail body loses its paragraphs and a quotation is
// cut off. The caller checks lengths on the finished value.
func decodingSchema(schema map[string]any) map[string]any {
	out := make(map[string]any, len(schema))
	for key, value := range schema {
		switch key {
		case "minLength", "maxLength":
			continue
		case "properties", "$defs", "definitions":
			if named, ok := value.(map[string]any); ok {
				// The keys are names, not keywords.
				properties := make(map[string]any, len(named))
				for name, property := range named {
					properties[name] = decodingSchemaValue(property)
				}
				out[key] = properties
				continue
			}
		case "enum", "const", "default", "examples":
			out[key] = value
			continue
		}
		out[key] = decodingSchemaValue(value)
	}
	return out
}

func decodingSchemaValue(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		return decodingSchema(typed)
	case OrderedProperties:
		out := make(OrderedProperties, len(typed))
		for i, property := range typed {
			out[i] = SchemaProperty{Name: property.Name, Schema: decodingSchemaValue(property.Schema)}
		}
		return out
	case []any:
		out := make([]any, len(typed))
		for i, item := range typed {
			out[i] = decodingSchemaValue(item)
		}
		return out
	case []map[string]any:
		out := make([]map[string]any, len(typed))
		for i, item := range typed {
			out[i] = decodingSchema(item)
		}
		return out
	}
	return value
}

func validateStrictJSONSchema(schema StrictJSONSchema) error {
	name := strings.TrimSpace(schema.Name)
	if name == "" {
		return errors.New("strict JSON schema name is required")
	}
	if len(name) > 64 {
		return errors.New("strict JSON schema name exceeds 64 bytes")
	}
	for _, char := range name {
		if char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z' || char >= '0' && char <= '9' || char == '_' || char == '-' {
			continue
		}
		return fmt.Errorf("strict JSON schema name contains invalid character %q", char)
	}
	if len(schema.Schema) == 0 {
		return errors.New("strict JSON schema body is required")
	}
	return nil
}

// SchemaProperty is one named property of an OrderedProperties value.
type SchemaProperty struct {
	Name   string
	Schema any
}

// OrderedProperties is a JSON Schema "properties" value that marshals in
// declaration order. Constrained decoders emit object properties in the order
// the schema lists them, while a Go map marshals its keys alphabetically; use
// this where the order of decisions matters (e.g. choose the tool before
// writing its arguments).
type OrderedProperties []SchemaProperty

// MarshalJSON writes the properties as one JSON object in slice order.
func (properties OrderedProperties) MarshalJSON() ([]byte, error) {
	var buffer bytes.Buffer
	buffer.WriteByte('{')
	for index, property := range properties {
		if index > 0 {
			buffer.WriteByte(',')
		}
		name, err := json.Marshal(property.Name)
		if err != nil {
			return nil, err
		}
		value, err := json.Marshal(property.Schema)
		if err != nil {
			return nil, err
		}
		buffer.Write(name)
		buffer.WriteByte(':')
		buffer.Write(value)
	}
	buffer.WriteByte('}')
	return buffer.Bytes(), nil
}
