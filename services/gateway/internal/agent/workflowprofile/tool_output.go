package workflowprofile

import (
	"encoding/json"
	"strings"
)

// FileReadComplete reports whether a file read output covers the whole
// source.
func FileReadComplete(output map[string]any) bool {
	if BoolValue(output["truncated"]) {
		return false
	}
	if value, exists := output["read_complete"]; exists {
		return BoolValue(value)
	}
	document, ok := AnyMap(output["document"])
	if !ok {
		return true
	}
	if strategy, ok := AnyMap(document["strategy"]); ok {
		if value, exists := strategy["complete"]; exists {
			return BoolValue(value)
		}
	}
	if scope, ok := AnyMap(document["content_scope"]); ok {
		if value, exists := scope["complete"]; exists {
			return BoolValue(value)
		}
	}
	if pipeline, ok := AnyMap(document["pipeline"]); ok {
		status := strings.TrimSpace(StringValue(pipeline["status"]))
		if status == "partial" || status == "failed" {
			return false
		}
	}
	return true
}

// OutputAsMap is a tool output as a JSON object.
func OutputAsMap(output any) (map[string]any, bool) {
	if outputMap, ok := AnyMap(output); ok {
		return outputMap, true
	}
	raw, err := json.Marshal(output)
	if err != nil {
		return nil, false
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, false
	}
	return out, len(out) > 0
}
