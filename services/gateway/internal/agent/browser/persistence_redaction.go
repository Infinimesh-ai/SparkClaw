package browser

import (
	"encoding/json"
	"regexp"
	"strings"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

var browserPersistenceURLPattern = regexp.MustCompile(`https?://[^\s<>"'\]\)]+`)

// PersistenceRedactionApplies reports a browser tool, whose arguments and
// output are redacted before they are persisted.
func PersistenceRedactionApplies(tool string) bool {
	return strings.HasPrefix(strings.TrimSpace(tool), "browser.")
}

// RedactToolPersistence keeps only the persistable form of the URLs in a
// browser tool call's arguments and output, against the run's frozen
// browser target; state is nil when the run is not found.
func RedactToolPersistence(state *app.WorkflowState, arguments map[string]any, output any) (map[string]any, any) {
	target := app.BrowserTargetDescriptor{QueryProvenance: app.BrowserQueryProviderVolatile}
	if state != nil && state.Browser != nil {
		target = state.Browser.Target
	}
	return browserPersistenceMap(target, arguments), browserPersistenceValue(target, "", output)
}

// RedactToolErrorText keeps only the persistable form of the URLs in the
// error text of a failed browser tool call.
func RedactToolErrorText(text string) string {
	return redactBrowserPersistenceText(app.BrowserTargetDescriptor{QueryProvenance: app.BrowserQueryProviderVolatile}, text)
}

func browserPersistenceMap(target app.BrowserTargetDescriptor, value map[string]any) map[string]any {
	if value == nil {
		return nil
	}
	redacted := browserPersistenceValue(target, "", value)
	if mapped, ok := redacted.(map[string]any); ok {
		return mapped
	}
	return map[string]any{}
}

func browserPersistenceValue(target app.BrowserTargetDescriptor, key string, value any) any {
	normalized := value
	if value != nil {
		raw, err := json.Marshal(value)
		if err == nil {
			var decoded any
			if json.Unmarshal(raw, &decoded) == nil {
				normalized = decoded
			}
		}
	}
	return redactBrowserPersistenceJSON(target, key, normalized)
}

func redactBrowserPersistenceJSON(target app.BrowserTargetDescriptor, key string, value any) any {
	switch typed := value.(type) {
	case map[string]any:
		out := make(map[string]any, len(typed))
		for childKey, child := range typed {
			out[childKey] = redactBrowserPersistenceJSON(target, childKey, child)
		}
		return out
	case []any:
		out := make([]any, len(typed))
		for index, child := range typed {
			out[index] = redactBrowserPersistenceJSON(target, key, child)
		}
		return out
	case string:
		if browserPersistenceURLField(key) {
			return BrowserSafePersistenceURL(target, typed)
		}
		return redactBrowserPersistenceText(target, typed)
	default:
		return value
	}
}

func browserPersistenceURLField(key string) bool {
	switch strings.ToLower(strings.TrimSpace(key)) {
	case "url", "final_url", "current_url", "canonical_url", "redacted_url",
		"login_handoff_url", "post_login_url", "expected_url", "target_url",
		"before_url", "after_url":
		return true
	default:
		return false
	}
}

func redactBrowserPersistenceText(target app.BrowserTargetDescriptor, text string) string {
	return browserPersistenceURLPattern.ReplaceAllStringFunc(text, func(raw string) string {
		return BrowserSafePersistenceURL(target, raw)
	})
}
