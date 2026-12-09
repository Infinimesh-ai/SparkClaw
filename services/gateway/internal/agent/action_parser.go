package agent

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

func parseWorkflowStepOutput(content string, visible []app.ToolDefinition) (workflowStepOutput, error) {
	return parseWorkflowStepOutputFor(content, visible, true)
}

// parseWorkflowStepOutputFor parses one step. With answerRequired false the
// final only marks the stage complete: any answer text is discarded, because
// the user-visible answer is synthesized from the evidence afterwards.
func parseWorkflowStepOutputFor(content string, visible []app.ToolDefinition, answerRequired bool) (workflowStepOutput, error) {
	raw := extractJSONObject(content)
	if raw == "" {
		return workflowStepOutput{}, fmt.Errorf("workflow step output is not a JSON object")
	}
	var envelope struct {
		Type      string         `json:"type"`
		Tool      string         `json:"tool"`
		Arguments map[string]any `json:"arguments"`
		Reason    string         `json:"reason"`
		Answer    string         `json:"answer"`
	}
	if err := json.Unmarshal([]byte(raw), &envelope); err != nil {
		return workflowStepOutput{}, fmt.Errorf("workflow step output JSON parse failed: %w", err)
	}
	switch strings.ToLower(strings.TrimSpace(envelope.Type)) {
	case "action":
		tool := strings.TrimSpace(envelope.Tool)
		if tool == "" {
			return workflowStepOutput{}, fmt.Errorf("workflow step action missing tool")
		}
		if !toolVisible(tool, visible) {
			return workflowStepOutput{}, fmt.Errorf("tool_not_visible: %s", tool)
		}
		if envelope.Arguments == nil {
			envelope.Arguments = map[string]any{}
		}
		return workflowStepOutput{
			Kind: "action",
			Action: workflowStepAction{
				Type:      "action",
				Tool:      tool,
				Arguments: envelope.Arguments,
				Reason:    strings.TrimSpace(envelope.Reason),
			},
		}, nil
	case "final":
		if !answerRequired {
			return workflowStepOutput{Kind: "final", Final: workflowStepFinal{Type: "final"}}, nil
		}
		answer := strings.TrimSpace(envelope.Answer)
		if answer == "" {
			return workflowStepOutput{}, fmt.Errorf("workflow step final missing answer")
		}
		return workflowStepOutput{
			Kind: "final",
			Final: workflowStepFinal{
				Type:   "final",
				Answer: answer,
			},
		}, nil
	default:
		return workflowStepOutput{}, fmt.Errorf("workflow step output type must be action or final")
	}
}

// parseWorkflowGatherStepOutput parses one step of a gathering stage. An
// action parses as usual; a final must carry a verdict the floor allows.
func parseWorkflowGatherStepOutput(content string, visible []app.ToolDefinition, gather workflowGatherStage) (workflowStepOutput, error) {
	raw := extractJSONObject(content)
	var envelope struct {
		Type    string   `json:"type"`
		Status  string   `json:"status"`
		Missing []string `json:"missing"`
	}
	if raw == "" || json.Unmarshal([]byte(raw), &envelope) != nil || strings.ToLower(strings.TrimSpace(envelope.Type)) != "final" {
		return parseWorkflowStepOutputFor(content, visible, false)
	}
	status := app.GatherVerdictStatus(strings.ToLower(strings.TrimSpace(envelope.Status)))
	switch status {
	case app.GatherSufficient, app.GatherPartial:
		if !gather.FloorMet {
			return workflowStepOutput{}, fmt.Errorf("gather_floor_unmet: final status %s requires the evidence floor; only unavailable is allowed before it is met", status)
		}
	case app.GatherUnavailable:
	default:
		return workflowStepOutput{}, fmt.Errorf("workflow gather final status must be sufficient, partial or unavailable")
	}
	return workflowStepOutput{Kind: "final", Final: workflowStepFinal{Type: "final", Verdict: &app.GatherVerdict{
		Status: status, Missing: normalizeGatherMissing(envelope.Missing), Reason: app.GatherReasonJudged,
	}}}, nil
}

func toolVisible(name string, visible []app.ToolDefinition) bool {
	for _, def := range visible {
		if def.Name == name {
			return true
		}
	}
	return false
}

func extractJSONObject(content string) string {
	content = strings.TrimSpace(content)
	if strings.HasPrefix(content, "```") {
		content = strings.TrimPrefix(content, "```json")
		content = strings.TrimPrefix(content, "```")
		content = strings.TrimSuffix(content, "```")
		content = strings.TrimSpace(content)
	}
	if strings.HasPrefix(content, "{") && strings.HasSuffix(content, "}") {
		return content
	}
	start := strings.Index(content, "{")
	end := strings.LastIndex(content, "}")
	if start >= 0 && end > start {
		return strings.TrimSpace(content[start : end+1])
	}
	return ""
}

func extractJSONObjects(content string) []string {
	objects := []string{}
	start := -1
	depth := 0
	inString := false
	escaped := false
	for index := 0; index < len(content); index++ {
		char := content[index]
		if inString {
			if escaped {
				escaped = false
				continue
			}
			if char == '\\' {
				escaped = true
				continue
			}
			if char == '"' {
				inString = false
			}
			continue
		}
		switch char {
		case '"':
			if depth > 0 {
				inString = true
			}
		case '{':
			if depth == 0 {
				start = index
			}
			depth++
		case '}':
			if depth == 0 {
				continue
			}
			depth--
			if depth == 0 && start >= 0 {
				objects = append(objects, strings.TrimSpace(content[start:index+1]))
				start = -1
			}
		}
	}
	return objects
}
