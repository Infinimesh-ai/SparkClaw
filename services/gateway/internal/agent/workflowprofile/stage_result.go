package workflowprofile

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/modelrouter"
)

// The result types one stage invocation returns to the stage loop, and the
// run budget every stage is threaded through. The agent package names them
// through aliases; a Runtime-driven stage of a domain package returns them.

type FailureCode string

const (
	FailureRequiredToolNotCalled       FailureCode = "required_tool_not_called"
	FailureEvidenceUnavailable         FailureCode = "required_evidence_unavailable"
	FailureToolOutsideActiveScope      FailureCode = "tool_outside_active_scope"
	FailureSemanticPreflight           FailureCode = "semantic_preflight_failed"
	FailureSemanticOutputInvalid       FailureCode = "semantic_output_invalid"
	FailurePromptFixedOversized        FailureCode = "workflow_prompt_fixed_sections_oversized"
	FailureObservationReadLimit        FailureCode = "observation_read_limit_exceeded"
	FailureDirectToolInvocationInvalid FailureCode = "direct_tool_invocation_invalid"
	FailureSetup                       FailureCode = "workflow_setup_failed"
	FailureToolUnavailable             FailureCode = "workflow_tool_unavailable"
	FailureModelUnavailable            FailureCode = "workflow_model_unavailable"
	FailureStateInvalid                FailureCode = "workflow_state_invalid"
	FailureOutcomeInvalid              FailureCode = "workflow_outcome_invalid"
	FailureTransitionFailed            FailureCode = "workflow_transition_failed"
	FailureFinalizationFailed          FailureCode = "workflow_finalization_failed"
	FailureMessageContentInvalid       FailureCode = "message_content_invalid"
	FailureConversationOutputInvalid   FailureCode = "conversation_output_invalid"
)

func (result *StageResult) Fail(code FailureCode, diagnostic error) {
	// Whatever stage the call served, a model outage is reported as one.
	if modelrouter.IsUnavailable(diagnostic) {
		code = FailureModelUnavailable
	}
	result.FailureCode = code
	result.FailureDiagnostic = FailureDiagnostic(diagnostic)
	result.FinalAnswer = ""
	result.BlockedAnswer = false
	result.Completed = false
}

// SetBlockedAnswer sets a runtime-built incomplete-task answer.
func (result *StageResult) SetBlockedAnswer(answer string) {
	result.FinalAnswer = answer
	result.BlockedAnswer = true
}

func FailureDiagnostic(err error) string {
	if err == nil {
		return ""
	}
	return strings.TrimSpace(err.Error())
}

type StageResult struct {
	// Runtime stages can aggregate several bounded operations into one node
	// outcome. Individual calls remain persisted and budgeted, not transitions.
	StageOutcome *app.ToolOutcome
	Chat         modelrouter.ChatResult
	ToolCalls    []app.ToolCall
	Approvals    []app.Approval
	Observations []Observation
	FinalAnswer  string
	// BlockedAnswer marks FinalAnswer as a runtime-built incomplete-task
	// answer. Run state reads this flag, never the answer text, so a model
	// answer that happens to start with "无法完成" stays a completed run.
	BlockedAnswer       bool
	FinalAnswerStreamed bool
	Completed           bool
	Halted              bool
	Cancelled           bool
	BrowserLoginBlock   *app.BrowserLoginBlock
	FailureCode         FailureCode
	FailureDiagnostic   string
	// GatherVerdict ends a gathering stage; Runtime applies it to the node.
	GatherVerdict *app.GatherVerdict
	// GatherGap is the closing gap statement of a typed-adapter answer. It is
	// appended after the grounded rendering, so it never replaces the
	// rendered evidence.
	GatherGap string
	// BlockedReason is the reason code of a typed unsupported outcome:
	// Runtime blocks the active node with it.
	BlockedReason string
}

type Observation struct {
	Text      string
	Compacted bool
}

// RunBudget bounds one whole workflow run. A single instance is
// created per run and threaded through every stage (including direct tool
// invocations), so tool-call count and the repeated-call fingerprint survive
// the per-tool-call stage boundary; observations accumulate across stages by
// construction. On resume after an approval, seed calls are replayed into a
// fresh budget so the resumed segment keeps counting from the approved work,
// while the wall clock deliberately restarts (the owner's decision time must
// not consume the run budget).
type RunBudget struct {
	StartedAt                  time.Time
	MaxDuration                time.Duration
	MaxToolCalls               int
	ObservationCompactionBytes int
	MaxObservationBytes        int
	MaxRepeatedToolCalls       int
	ToolCalls                  int
	RepeatedRun                RepeatedToolCallRun
}

type RepeatedToolCallRun struct {
	Tool        string
	Fingerprint string
	Count       int
}

// ObserveToolCall accounts one executed tool call against the run budget.
// Only executed calls advance or reset the repeated-call streak; parse
// failures and rejected finals between two identical calls do not launder
// the repetition.
func (b *RunBudget) ObserveToolCall(call app.ToolCall) {
	if b == nil || call.Capability == app.ToolCapabilityObservationRead || call.Capability == app.ToolCapabilityLocalMindTaskStatus {
		return
	}
	b.ToolCalls++
	b.RepeatedRun = AdvanceRepeatedToolCallRun(b.RepeatedRun, call)
}

func (b *RunBudget) Exceeded(observations []Observation) (bool, string) {
	if b == nil {
		return false, ""
	}
	if b.MaxDuration > 0 && time.Since(b.StartedAt) >= b.MaxDuration {
		return true, "本轮运行超过时间预算。"
	}
	if b.MaxToolCalls > 0 && b.ToolCalls >= b.MaxToolCalls {
		return true, "本轮工具调用已达到运行预算。"
	}
	if b.MaxObservationBytes > 0 && ObservationsBytes(observations) >= b.MaxObservationBytes {
		return true, "本轮工具结果上下文已接近预算上限。"
	}
	if b.MaxRepeatedToolCalls > 0 && b.RepeatedRun.Count >= b.MaxRepeatedToolCalls && b.RepeatedRun.Tool != "" {
		return true, fmt.Sprintf("连续重复调用 %s，缺少后续推进动作。", b.RepeatedRun.Tool)
	}
	return false, ""
}

func ObservationsBytes(observations []Observation) int {
	total := 0
	for _, observation := range observations {
		total += len(observation.Text)
	}
	return total
}

func AdvanceRepeatedToolCallRun(run RepeatedToolCallRun, call app.ToolCall) RepeatedToolCallRun {
	fingerprint := repeatedToolCallFingerprint(call)
	tool := strings.TrimSpace(call.Tool)
	if fingerprint == "" || tool == "" {
		return RepeatedToolCallRun{}
	}
	if run.Tool == tool && run.Fingerprint == fingerprint {
		run.Count++
		return run
	}
	return RepeatedToolCallRun{Tool: tool, Fingerprint: fingerprint, Count: 1}
}

func repeatedToolCallFingerprint(call app.ToolCall) string {
	tool := strings.TrimSpace(call.Tool)
	if tool == "" {
		return ""
	}
	payload := map[string]any{
		"tool":      tool,
		"arguments": call.Arguments,
		"status":    call.Status,
		"result":    stableToolFingerprintValue(call.Result),
		"error":     call.Error,
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return fmt.Sprint(payload)
	}
	sum := sha256.Sum256(raw)
	return fmt.Sprintf("%x", sum[:])
}

func stableToolFingerprintValue(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		out := make(map[string]any, len(typed))
		for key, child := range typed {
			if volatileToolFingerprintKey(key) {
				continue
			}
			out[key] = stableToolFingerprintValue(child)
		}
		return out
	case []any:
		out := make([]any, len(typed))
		for i, child := range typed {
			out[i] = stableToolFingerprintValue(child)
		}
		return out
	default:
		return typed
	}
}

func volatileToolFingerprintKey(key string) bool {
	switch strings.ToLower(strings.TrimSpace(key)) {
	case "artifact_uri",
		"artifact_url",
		"created_at",
		"completed_at",
		"fetched_at",
		"id",
		"object_key",
		"observation_ref",
		"run_id",
		"session_id",
		"snapshot_object_key",
		"snapshot_ref",
		"started_at",
		"tool_call_id",
		"updated_at":
		return true
	default:
		return false
	}
}
