package agent

import (
	"context"
	"strings"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

// The reasons a provided task's caller can act on: with other tools, or none,
// the same task may succeed.
const (
	ReasonCapabilityNotGranted = "capability_not_granted"
	ReasonToolUnavailable      = "tool_unavailable"
)

// recordWorkflowFailure keeps the code with the run. A provided task whose
// setup failed before it had a workflow keeps it as the reason of its route.
func recordWorkflowFailure(run *app.AgentRun, code workflowprofile.FailureCode) {
	switch {
	case run.Workflow != nil:
		run.Workflow.FailureCode = string(code)
	case providedTaskRun(*run):
		message := *run.MessageContext
		message.Route.Reason = string(code)
		run.MessageContext = &message
	}
}

// ToolFailureReason tells whether a failed run lacked a tool or a capability.
// It is empty for every other failure.
func ToolFailureReason(run app.AgentRun) string {
	var code string
	if run.MessageContext != nil {
		code = run.MessageContext.Route.Reason
	}
	if run.Workflow != nil && run.Workflow.FailureCode != "" {
		code = run.Workflow.FailureCode
	}
	switch code {
	case ReasonCapabilityNotGranted:
		return ReasonCapabilityNotGranted
	case string(workflowprofile.FailureToolUnavailable), string(workflowprofile.FailureToolOutsideActiveScope):
		return ReasonToolUnavailable
	}
	return ""
}

func withPublicFailureProjection(result workflowprofile.StageResult) workflowprofile.StageResult {
	if result.FailureCode == "" {
		return result
	}
	result.FinalAnswer = publicWorkflowFailureMessage(result.FailureCode)
	result.BlockedAnswer = false
	result.FinalAnswerStreamed = false
	result.Completed = false
	return result
}

func publicWorkflowFailureMessage(code workflowprofile.FailureCode) string {
	switch code {
	case workflowprofile.FailureRequiredToolNotCalled:
		return "The workflow is blocked: required tool not called."
	case workflowprofile.FailureEvidenceUnavailable:
		return "The workflow could not continue because its required evidence is unavailable."
	case workflowprofile.FailureToolOutsideActiveScope:
		return "The workflow was blocked because a requested tool is outside the active capability scope."
	case workflowprofile.FailureSemanticPreflight:
		return "The workflow could not safely prepare the requested action."
	case workflowprofile.FailureSemanticOutputInvalid:
		return "The workflow was blocked because the generated action did not satisfy its semantic contract."
	case workflowprofile.FailurePromptFixedOversized:
		return "The workflow could not call the model because its required prompt sections exceed the context limit."
	case workflowprofile.FailureObservationReadLimit:
		return "The workflow was blocked after exceeding the stage observation-read limit."
	case workflowprofile.FailureDirectToolInvocationInvalid:
		return "The workflow could not invoke its bound tool because the active direct-tool contract is invalid."
	case workflowprofile.FailureModelUnavailable:
		return "The workflow model is currently unavailable."
	case workflowprofile.FailureStateInvalid:
		return "The workflow could not continue because its persisted state is unavailable or invalid."
	case workflowprofile.FailureOutcomeInvalid:
		return "The workflow could not safely interpret the tool result."
	case workflowprofile.FailureTransitionFailed:
		return "The workflow could not safely apply the tool result to its persisted state."
	case workflowprofile.FailureFinalizationFailed:
		return "The completed workflow result could not be rendered safely."
	case workflowprofile.FailureMessageContentInvalid:
		return "The message could not be prepared for delivery."
	case workflowprofile.FailureConversationOutputInvalid:
		return "The conversation model returned no usable answer."
	case workflowprofile.FailureToolUnavailable:
		return "The workflow needs a tool that is not enabled or not granted to this task."
	case workflowprofile.FailureSetup:
		return "The matched workflow could not be prepared safely."
	default:
		return "The workflow could not continue safely."
	}
}

func (r Runtime) auditWorkflowExecutionFailure(ctx context.Context, sessionID, runID, eventType string, code workflowprofile.FailureCode, diagnostic string, fields map[string]any) {
	if fields == nil {
		fields = map[string]any{}
	}
	fields["reason_code"] = code
	if strings.TrimSpace(diagnostic) != "" {
		fields["diagnostic"] = diagnostic
	}
	r.addAudit(ctx, app.AuditEvent{
		SessionID: sessionID,
		RunID:     runID,
		Actor:     "runtime",
		Type:      eventType,
		Summary:   "Workflow execution failed inside its runtime boundary",
		Fields:    fields,
	})

}
