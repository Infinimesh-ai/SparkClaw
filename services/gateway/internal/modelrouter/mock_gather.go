package modelrouter

import (
	"encoding/json"
	"regexp"
	"strings"
)

// mockGatherContractMarker identifies the step contract of an
// evidence-gathering stage.
const mockGatherContractMarker = "To end evidence gathering:"

var mockToolCallIDPattern = regexp.MustCompile(`"tool_call_id":"([^"]+)"`)

// mockGatherStepResponse plays a scripted evidence-gathering judge. The goal
// carries "MOCK_GATHER_SCRIPT: step; step; ...", where a step is
// "call <tool> <json arguments>" or "final <status> [missing|missing]". The
// step index is the number of observations already in the prompt: distinct
// tool results plus rejected duplicates and rejected queries.
func mockGatherStepResponse(user string) string {
	script := mockInjectedResponse(user, "MOCK_GATHER_SCRIPT:")
	if script == "" {
		return mockUnscriptedGatherStep(user)
	}
	steps := strings.Split(script, ";")
	seen := map[string]bool{}
	for _, match := range mockToolCallIDPattern.FindAllStringSubmatch(user, -1) {
		seen[match[1]] = true
	}
	index := len(seen) + strings.Count(user, "duplicate_call: tool=") + strings.Count(user, "query_rejected: ")
	if index >= len(steps) {
		index = len(steps) - 1
	}
	fields := strings.Fields(strings.TrimSpace(steps[index]))
	if len(fields) >= 2 && fields[0] == "call" {
		args := map[string]any{}
		if len(fields) > 2 {
			_ = json.Unmarshal([]byte(strings.Join(fields[2:], " ")), &args)
		}
		return mockWorkflowStepAction(fields[1], args)
	}
	status := "unavailable"
	missing := []string{}
	if len(fields) >= 2 {
		status = fields[1]
	}
	if len(fields) > 2 {
		missing = strings.Split(strings.Join(fields[2:], " "), "|")
	}
	// Property order is decoding order: type, status, missing.
	out, _ := json.Marshal(struct {
		Type    string   `json:"type"`
		Status  string   `json:"status"`
		Missing []string `json:"missing"`
	}{"final", status, missing})
	return string(out)
}

// mockUnscriptedGatherStep plays an ordinary judge: once a gathering round
// is complete the evidence is sufficient; otherwise the stage's usual mock
// action runs, and a mock final answer becomes a verdict.
func mockUnscriptedGatherStep(user string) string {
	if strings.Contains(user, "Gathering rounds completed in this node: ") || strings.Contains(user, "Internet search. The routed query already ran") {
		return `{"type":"final","status":"sufficient","missing":[]}`
	}
	if injected := mockInjectedResponse(user, "MOCK_STEP_RESPONSE:"); injected != "" {
		return injected
	}
	action := mockWorkflowStepResponse(user)
	if strings.Contains(action, `"type":"final"`) {
		// With a tool result in hand the ordinary judge finds it enough;
		// without one it can only report the evidence unavailable.
		if mockToolCallIDPattern.MatchString(user) {
			return `{"type":"final","status":"sufficient","missing":[]}`
		}
		return `{"type":"final","status":"unavailable","missing":[]}`
	}
	return action
}
