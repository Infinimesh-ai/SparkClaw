package workflowprofile

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/textlang"
)

// The model lanes Workflow stages run on.
const (
	ExecutionModelLane = "deep"
	DocumentModelLane  = "fast"
)

// ModelLaneForProfile is the model lane the stages of a Workflow run on.
func ModelLaneForProfile(profileID app.WorkflowID) string {
	switch profileID {
	case app.WorkflowDocumentRead, app.WorkflowDocumentEdit, app.WorkflowMedicineBoxQuery, app.WorkflowMedicineBoxEdit, app.WorkflowMedicineDrugInfo:
		return DocumentModelLane
	default:
		return ExecutionModelLane
	}
}

func SingleObjectiveIntent(sourceTurnID string, domain app.IntentDomain, operation app.IntentOperation, target app.TargetRef, scope app.DataScope) app.IntentEnvelope {
	return app.IntentEnvelope{
		Version: 1, SourceTurnID: sourceTurnID,
		Objectives:  []app.Objective{{ID: "objective_1", Domain: domain, Operation: operation, Target: target, Output: app.OutputKindText, Explicit: true}},
		Constraints: app.IntentConstraints{DataScope: scope, EvidenceDepth: app.EvidenceDepthSummary},
		Resolution:  app.IntentResolution{Status: app.IntentResolved},
	}
}

func BaseNodeAssessment(outcome app.ToolOutcome) app.NodeAssessment {
	return app.NodeAssessment{OutcomeID: outcome.ID, NodeID: outcome.NodeID}
}

func ContainsOutcomeSignal(values []app.OutcomeSignal, want app.OutcomeSignal) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func PlanNode(plan app.WorkflowPlan, nodeID app.WorkflowNodeID) (app.WorkflowNode, bool) {
	for _, node := range plan.Nodes {
		if node.ID == nodeID {
			return node, true
		}
	}
	return app.WorkflowNode{}, false
}

func StageCapabilityNames(node app.WorkflowNode, stage string) ([]string, bool) {
	if len(node.StageCapabilities) == 0 {
		return nil, false
	}
	for _, rule := range node.StageCapabilities {
		if rule.Stage == stage {
			return append([]string(nil), rule.Capabilities...), true
		}
	}
	return nil, true
}

// StageContextForState is the stage context of the first active node.
func StageContextForState(state *app.WorkflowState, taskType, evidenceNeed, dataScope, browserMode, reason string) StageContext {
	nodeID := state.ActiveNodeIDs[0]
	nodeState := state.Nodes[nodeID]
	stageContext := StageContext{
		TaskType: taskType, EvidenceNeed: evidenceNeed, DataScope: dataScope, ToolMode: "workflow_bounded", BrowserMode: browserMode,
		RequiresToolEvidence: true, EstimatedRisk: app.RiskRead, ModelLaneHint: ModelLaneForProfile(state.Plan.ProfileID), Reason: reason,
		WorkflowID: state.Plan.ProfileID, WorkflowNodeID: nodeID, ScopeRevision: nodeState.ScopeRevision,
	}
	if node, ok := PlanNode(state.Plan, nodeID); ok {
		if capabilities, gated := StageCapabilityNames(node, nodeState.Stage); gated && len(capabilities) > 0 {
			stageContext.Capability = capabilities[0]
		}
	}
	if stageContext.Capability == "" && len(nodeState.CurrentScope.Requirements) > 0 {
		stageContext.Capability = nodeState.CurrentScope.Requirements[0].Name
	}
	return stageContext
}

func ToolCallCompleted(call app.ToolCall) bool {
	return call.Status.Completed()
}

// CompletedToolCallTime is when a tool call completed, or when it started if
// it has no completion time.
func CompletedToolCallTime(call app.ToolCall) time.Time {
	if call.CompletedAt != nil {
		return *call.CompletedAt
	}
	return call.StartedAt
}

// ContainsAny reports whether content contains any needle, ignoring case.
func ContainsAny(content string, needles ...string) bool {
	lower := strings.ToLower(content)
	for _, needle := range needles {
		if strings.Contains(lower, strings.ToLower(needle)) {
			return true
		}
	}
	return false
}

// ContainsEnglishSemanticTerm reports whether content contains any term as a
// whole word, ignoring case.
func ContainsEnglishSemanticTerm(content string, terms ...string) bool {
	lower := strings.ToLower(content)
	for _, term := range terms {
		term = strings.ToLower(strings.TrimSpace(term))
		for start := 0; term != "" && start < len(lower); {
			index := strings.Index(lower[start:], term)
			if index < 0 {
				break
			}
			index += start
			end := index + len(term)
			if (index == 0 || !isSemanticWordByte(lower[index-1])) && (end == len(lower) || !isSemanticWordByte(lower[end])) {
				return true
			}
			start = index + 1
		}
	}
	return false
}

func isSemanticWordByte(value byte) bool {
	return value >= 'a' && value <= 'z' || value >= '0' && value <= '9' || value == '_'
}

func StringValue(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return fmt.Sprint(v)
}

func AnyMap(v any) (map[string]any, bool) {
	switch value := v.(type) {
	case map[string]any:
		return value, true
	case nil:
		return nil, false
	default:
		raw, err := json.Marshal(value)
		if err != nil {
			return nil, false
		}
		var out map[string]any
		if err := json.Unmarshal(raw, &out); err != nil {
			return nil, false
		}
		return out, true
	}
}

func IntLikeValue(v any) int {
	switch value := v.(type) {
	case int:
		return value
	case int8:
		return int(value)
	case int16:
		return int(value)
	case int32:
		return int(value)
	case int64:
		return int(value)
	case uint:
		return int(value)
	case uint8:
		return int(value)
	case uint16:
		return int(value)
	case uint32:
		return int(value)
	case uint64:
		return int(value)
	case float32:
		return int(value)
	case float64:
		return int(value)
	default:
		return 0
	}
}

func FirstNonEmptyString(values ...any) string {
	for _, value := range values {
		if text := strings.TrimSpace(StringValue(value)); text != "" && text != "<nil>" {
			return text
		}
	}
	return ""
}

func AppendUniqueString(values []string, additions ...string) []string {
	for _, addition := range additions {
		if addition != "" && !slices.Contains(values, addition) {
			values = append(values, addition)
		}
	}
	return values
}

func TerminalGenericAssessment(outcome app.ToolOutcome, completedReason, failedReason string) app.NodeAssessment {
	assessment := BaseNodeAssessment(outcome)
	if outcome.Status.Completed() {
		assessment.Status, assessment.ReasonCode = app.AssessmentComplete, completedReason
	} else {
		assessment.Status, assessment.ReasonCode = app.AssessmentBlocked, failedReason
	}
	return assessment
}

func ClonePlanArgs(args map[string]any) map[string]any {
	out := map[string]any{}
	for key, value := range args {
		out[key] = value
	}
	return out
}

// PendingApprovalAnswer stays in the conversation after the owner decides,
// so it states the rule rather than a waiting state that later goes stale.
func PendingApprovalAnswer(goal string) string {
	if textlang.IsChinese(goal) {
		return "这项操作需要你确认后才会执行。"
	}
	return "This action runs only after you confirm it."
}

// MatchesAnyRequirement reports whether a capability descriptor satisfies
// one of the requirements, qualifiers included.
func MatchesAnyRequirement(capability app.CapabilityDescriptor, requirements []app.CapabilityRequirement) bool {
	for _, requirement := range requirements {
		if capability.Name != requirement.Name {
			continue
		}
		matched := true
		for key, value := range requirement.Qualifiers {
			if capability.Qualifiers[key] != value {
				matched = false
				break
			}
		}
		if matched {
			return true
		}
	}
	return false
}
