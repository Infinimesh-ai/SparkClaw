package workflowprofile

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Value helpers the stage loop and the domain packages share: coercing
// decoded tool arguments and results, bounding text and naming grounded
// target facts.

func AnySlice(v any) []any {
	switch value := v.(type) {
	case []any:
		return value
	case nil:
		return nil
	default:
		raw, err := json.Marshal(value)
		if err != nil {
			return nil
		}
		var out []any
		if err := json.Unmarshal(raw, &out); err != nil {
			return nil
		}
		return out
	}
}

func AnySliceFromAny(value any) []any {
	switch v := value.(type) {
	case []any:
		return v
	case []map[string]any:
		out := make([]any, 0, len(v))
		for _, item := range v {
			out = append(out, item)
		}
		return out
	default:
		return nil
	}
}

func FirstNonNil(values ...any) any {
	for _, value := range values {
		if value == nil {
			continue
		}
		if text, ok := value.(string); ok && strings.TrimSpace(text) == "" {
			continue
		}
		return value
	}
	return nil
}

func CleanOptionalString(value any) string {
	text := strings.TrimSpace(StringValue(value))
	if text == "<nil>" {
		return ""
	}
	return text
}

func BoundedUTF8Prefix(raw []byte, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(raw) > maxBytes {
		raw = raw[:maxBytes]
	}
	for len(raw) > 0 && !utf8.Valid(raw) {
		raw = raw[:len(raw)-1]
	}
	return string(raw)
}

func UsefulStructuredValue(value any) bool {
	switch v := value.(type) {
	case nil:
		return false
	case string:
		return strings.TrimSpace(v) != "" && strings.TrimSpace(v) != "<nil>"
	case []any:
		return len(v) > 0
	case []string:
		return len(v) > 0
	default:
		return true
	}
}

func BoolLikeValue(v any) bool {
	switch value := v.(type) {
	case bool:
		return value
	case string:
		return strings.EqualFold(strings.TrimSpace(value), "true")
	default:
		return false
	}
}

func BoolValue(value any) bool {
	switch v := value.(type) {
	case bool:
		return v
	case string:
		return strings.EqualFold(strings.TrimSpace(v), "true")
	default:
		return false
	}
}

func CloneAnyMap(source map[string]any) map[string]any {
	if source == nil {
		return map[string]any{}
	}
	cloned := make(map[string]any, len(source))
	for key, value := range source {
		cloned[key] = value
	}
	return cloned
}

func StringListValue(value any) []string {
	switch v := value.(type) {
	case []string:
		out := []string{}
		for _, item := range v {
			if text := strings.TrimSpace(item); text != "" && text != "<nil>" {
				out = append(out, text)
			}
		}
		return out
	case []any:
		out := []string{}
		for _, item := range v {
			if text := strings.TrimSpace(StringValue(item)); text != "" && text != "<nil>" {
				out = append(out, text)
			}
		}
		return out
	case string:
		if strings.TrimSpace(v) == "" {
			return nil
		}
		return []string{strings.TrimSpace(v)}
	default:
		return nil
	}
}

func StringSliceValue(v any) []string {
	switch values := v.(type) {
	case []string:
		return values
	case []any:
		out := []string{}
		for _, value := range values {
			if s, ok := value.(string); ok && s != "" {
				out = append(out, s)
			}
		}
		return out
	default:
		if text := strings.TrimSpace(fmt.Sprint(v)); text != "" && text != "<nil>" {
			return []string{text}
		}
		return nil
	}
}

func ToolDefinitionRequiredArgs(schema map[string]any) []string {
	values, ok := schema["required"].([]any)
	if !ok {
		if stringValues, ok := schema["required"].([]string); ok {
			return stringValues
		}
		return nil
	}
	out := []string{}
	for _, value := range values {
		text := strings.TrimSpace(StringValue(value))
		if text != "" && text != "<nil>" {
			out = append(out, text)
		}
	}
	return out
}

func QuoteInline(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return "\"\""
	}
	value = strings.ReplaceAll(value, "\"", "\\\"")
	return "\"" + value + "\""
}

func PackWholeEvidenceLines(lines []string, maxBytes int) string {
	selected := []string{}
	used := 0
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		cost := len([]byte(line))
		if len(selected) > 0 {
			cost++
		}
		if cost > maxBytes-used {
			continue
		}
		selected = append(selected, line)
		used += cost
	}
	return strings.Join(selected, "\n")
}

// groundedTargetFactKey names a per-target fact of a multi-target route.
func GroundedTargetFactKey(index int, key string) string {
	return "target." + strconv.Itoa(index) + "." + key
}
