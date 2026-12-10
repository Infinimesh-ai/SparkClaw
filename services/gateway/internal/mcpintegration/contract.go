package mcpintegration

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/mcpclient"
)

// ErrContractMismatch identifies a server whose tools do not satisfy its
// profile's tool contract.
var ErrContractMismatch = errors.New("MCP server does not match its tool contract")

// ContractProfile is implemented by profiles whose registrations rely on a
// fixed tool contract. The manager validates every discovery against it
// before the profile builds registrations.
type ContractProfile interface {
	Profile
	Contract() Contract
}

// Contract lists the tools a profile relies on. Every listed tool is
// required and must match exactly; tools the server lists outside the
// contract are disabled and never reach the profile's registrations.
type Contract struct {
	Tools []ToolContract
}

// ToolContract is the shape of one required tool. Schemas are compared as
// JSON with "description" and "default" keys ignored at every level; the
// annotations are compared exactly. A nil schema means an empty schema.
type ToolContract struct {
	Name         string
	InputSchema  map[string]any
	OutputSchema map[string]any
	Annotations  map[string]any
}

// Contract violation rules.
const (
	ViolationUnknownTool   = "unknown_tool"
	ViolationMissingTool   = "missing_tool"
	ViolationDuplicateTool = "duplicate_tool"
	ViolationInputSchema   = "input_schema_mismatch"
	ViolationOutputSchema  = "output_schema_mismatch"
	ViolationAnnotations   = "annotations_mismatch"
)

// ContractViolation is one diagnostic of a contract check. Disabled
// violations only remove that tool; the others refuse the whole server.
type ContractViolation struct {
	Tool     string `json:"tool"`
	Rule     string `json:"rule"`
	Detail   string `json:"detail"`
	Disabled bool   `json:"disabled,omitempty"`
}

func (v ContractViolation) String() string {
	return fmt.Sprintf("tool %q: %s", v.Tool, v.Detail)
}

// ContractReport is the outcome of validating one discovery.
type ContractReport struct {
	// Accepted holds the contract tools, in listing order, when the server
	// is not refused.
	Accepted   []mcpclient.DiscoveredTool
	Violations []ContractViolation
}

// Refused reports whether a required tool is missing, duplicated or drifted.
func (r ContractReport) Refused() bool {
	for _, violation := range r.Violations {
		if !violation.Disabled {
			return true
		}
	}
	return false
}

// ContractError refuses a server and lists every violation found.
type ContractError struct {
	Server     string
	Violations []ContractViolation
}

func (e *ContractError) Error() string {
	parts := make([]string, 0, len(e.Violations))
	for _, violation := range e.Violations {
		if !violation.Disabled {
			parts = append(parts, violation.String())
		}
	}
	return fmt.Sprintf("MCP server %q does not match its tool contract: %s", e.Server, strings.Join(parts, "; "))
}

func (e *ContractError) Is(target error) bool { return target == ErrContractMismatch }

// ValidateContract checks discovered tools against a contract.
func ValidateContract(contract Contract, tools []mcpclient.DiscoveredTool) ContractReport {
	expected := make(map[string]ToolContract, len(contract.Tools))
	for _, tool := range contract.Tools {
		expected[tool.Name] = tool
	}
	report := ContractReport{}
	seen := map[string]int{}
	for _, discovered := range tools {
		seen[discovered.RemoteName]++
	}
	reportedDuplicate := map[string]bool{}
	for _, discovered := range tools {
		name := discovered.RemoteName
		want, known := expected[name]
		switch {
		case !known:
			report.Violations = append(report.Violations, ContractViolation{
				Tool: name, Rule: ViolationUnknownTool, Disabled: true,
				Detail: "is not part of the tool contract and was disabled",
			})
			continue
		case seen[name] > 1:
			if !reportedDuplicate[name] {
				reportedDuplicate[name] = true
				report.Violations = append(report.Violations, ContractViolation{
					Tool: name, Rule: ViolationDuplicateTool, Detail: fmt.Sprintf("is listed %d times", seen[name]),
				})
			}
			continue
		}
		drifted := false
		if !sameContractShape(discovered.Tool.InputSchema, want.InputSchema) {
			drifted = true
			report.Violations = append(report.Violations, ContractViolation{Tool: name, Rule: ViolationInputSchema, Detail: "inputSchema does not match the contract"})
		}
		if !sameContractShape(discovered.Tool.OutputSchema, want.OutputSchema) {
			drifted = true
			report.Violations = append(report.Violations, ContractViolation{Tool: name, Rule: ViolationOutputSchema, Detail: "outputSchema does not match the contract"})
		}
		if !sameJSON(discovered.Tool.Annotations, want.Annotations) {
			drifted = true
			report.Violations = append(report.Violations, ContractViolation{Tool: name, Rule: ViolationAnnotations, Detail: "annotations do not match the contract"})
		}
		if !drifted {
			report.Accepted = append(report.Accepted, discovered)
		}
	}
	for _, tool := range contract.Tools {
		if seen[tool.Name] == 0 {
			report.Violations = append(report.Violations, ContractViolation{Tool: tool.Name, Rule: ViolationMissingTool, Detail: "is required by the contract but was not listed"})
		}
	}
	if report.Refused() {
		report.Accepted = nil
	}
	return report
}

func sameContractShape(actual, expected map[string]any) bool {
	return sameJSON(stripContractDocumentation(actual), stripContractDocumentation(expected))
}

func sameJSON(actual, expected any) bool {
	actualJSON, actualErr := json.Marshal(actual)
	expectedJSON, expectedErr := json.Marshal(expected)
	return actualErr == nil && expectedErr == nil && string(actualJSON) == string(expectedJSON)
}

func stripContractDocumentation(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		out := make(map[string]any, len(typed))
		for key, child := range typed {
			if key == "description" || key == "default" {
				continue
			}
			out[key] = stripContractDocumentation(child)
		}
		return out
	case []any:
		out := make([]any, len(typed))
		for index, child := range typed {
			out[index] = stripContractDocumentation(child)
		}
		return out
	case []string:
		out := make([]any, len(typed))
		for index, child := range typed {
			out[index] = child
		}
		return out
	default:
		return value
	}
}
