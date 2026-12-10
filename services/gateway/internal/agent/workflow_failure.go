package agent

import (
	"context"
	"strings"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

type workflowFailureCode = workflowprofile.FailureCode

const (
	workflowFailureRequiredToolNotCalled       = workflowprofile.FailureRequiredToolNotCalled
	workflowFailureEvidenceUnavailable         = workflowprofile.FailureEvidenceUnavailable
	workflowFailureToolOutsideActiveScope      = workflowprofile.FailureToolOutsideActiveScope
	workflowFailureSemanticPreflight           = workflowprofile.FailureSemanticPreflight
	workflowFailureSemanticOutputInvalid       = workflowprofile.FailureSemanticOutputInvalid
	workflowFailurePromptFixedOversized        = workflowprofile.FailurePromptFixedOversized
	workflowFailureObservationReadLimit        = workflowprofile.FailureObservationReadLimit
	workflowFailureDirectToolInvocationInvalid = workflowprofile.FailureDirectToolInvocationInvalid
	workflowFailureSetup                       = workflowprofile.FailureSetup
	workflowFailureModelUnavailable            = workflowprofile.FailureModelUnavailable
	workflowFailureStateInvalid                = workflowprofile.FailureStateInvalid
	workflowFailureOutcomeInvalid              = workflowprofile.FailureOutcomeInvalid
	workflowFailureTransitionFailed            = workflowprofile.FailureTransitionFailed
	workflowFailureFinalizationFailed          = workflowprofile.FailureFinalizationFailed
	workflowFailureMessageContentInvalid       = workflowprofile.FailureMessageContentInvalid
	workflowFailureConversationOutputInvalid   = workflowprofile.FailureConversationOutputInvalid
)

func withPublicFailureProjection(result workflowExecutionResult) workflowExecutionResult {
	if result.FailureCode == "" {
		return result
	}
	result.FinalAnswer = publicWorkflowFailureMessage(result.FailureCode)
	result.BlockedAnswer = false
	result.FinalAnswerStreamed = false
	result.Completed = false
	return result
}

var workflowFailureDiagnostic = workflowprofile.FailureDiagnostic

func publicWorkflowFailureMessage(code workflowFailureCode) string {
	switch code {
	case workflowFailureRequiredToolNotCalled:
		return "The workflow is blocked: required tool not called."
	case workflowFailureEvidenceUnavailable:
		return "The workflow could not continue because its required evidence is unavailable."
	case workflowFailureToolOutsideActiveScope:
		return "The workflow was blocked because a requested tool is outside the active capability scope."
	case workflowFailureSemanticPreflight:
		return "The workflow could not safely prepare the requested action."
	case workflowFailureSemanticOutputInvalid:
		return "The workflow was blocked because the generated action did not satisfy its semantic contract."
	case workflowFailurePromptFixedOversized:
		return "The workflow could not call the model because its required prompt sections exceed the context limit."
	case workflowFailureObservationReadLimit:
		return "The workflow was blocked after exceeding the stage observation-read limit."
	case workflowFailureDirectToolInvocationInvalid:
		return "The workflow could not invoke its bound tool because the active direct-tool contract is invalid."
	case workflowFailureModelUnavailable:
		return "The workflow model is currently unavailable."
	case workflowFailureStateInvalid:
		return "The workflow could not continue because its persisted state is unavailable or invalid."
	case workflowFailureOutcomeInvalid:
		return "The workflow could not safely interpret the tool result."
	case workflowFailureTransitionFailed:
		return "The workflow could not safely apply the tool result to its persisted state."
	case workflowFailureFinalizationFailed:
		return "The completed workflow result could not be rendered safely."
	case workflowFailureMessageContentInvalid:
		return "The message could not be prepared for delivery."
	case workflowFailureConversationOutputInvalid:
		return "The conversation model returned no usable answer."
	case workflowFailureSetup:
		return "The matched workflow could not be prepared safely."
	default:
		return "The workflow could not continue safely."
	}
}

func (r Runtime) auditWorkflowExecutionFailure(ctx context.Context, sessionID, runID, eventType string, code workflowFailureCode, diagnostic string, fields map[string]any) {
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
