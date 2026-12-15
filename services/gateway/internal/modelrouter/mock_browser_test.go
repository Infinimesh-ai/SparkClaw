package modelrouter

import (
	"encoding/json"
	"testing"
)

func TestMockBrowserUsesProjectedControlAndRuntimeBoundArguments(t *testing.T) {
	prompt := "PROVISIONED_EVIDENCE\n" + `{"controls":[{"ref":"f1e4","role":"textbox","accessible_name":"Name"},{"ref":"e5","role":"paragraph"}]}`
	var action struct {
		Tool      string         `json:"tool"`
		Arguments map[string]any `json:"arguments"`
	}
	if err := json.Unmarshal([]byte(mockBrowserInteractionAction(prompt, "填写 Alice。", "act")), &action); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"page_id", "session_generation", "page_generation", "reason"} {
		if _, exists := action.Arguments[field]; exists {
			t.Fatal("mock emitted non-visible argument", field)
		}
	}
}
