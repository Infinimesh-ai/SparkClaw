package medicine

import (
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/semanticrouting"
)

// The Profile contract and helpers the medicine Workflows share with the
// stage loop, under the names the agent package gives them.

type (
	workflowPreparation      = workflowprofile.Preparation
	workflowStageContext     = workflowprofile.StageContext
	workflowFinalizationMode = workflowprofile.FinalizationMode
	workflowRoutingSemantics = semanticrouting.WorkflowSemantics
	workflowRoutingVariant   = semanticrouting.IntentVariant
	workflowClarifyLabel     = semanticrouting.ClarifyLabel
	workflowRouteTemplate    = semanticrouting.RouteTemplate
	workflowExecutionResult  = workflowprofile.StageResult
	workflowObservation      = workflowprofile.Observation
	workflowRunBudget        = workflowprofile.RunBudget
)

const (
	workflowFinalizationGrounded          = workflowprofile.FinalizationGrounded
	workflowFinalizationModel             = workflowprofile.FinalizationModel
	workflowFailureStateInvalid           = workflowprofile.FailureStateInvalid
	workflowFailureToolOutsideActiveScope = workflowprofile.FailureToolOutsideActiveScope
	workflowFailureFinalizationFailed     = workflowprofile.FailureFinalizationFailed
)

var (
	anyMap                       = workflowprofile.AnyMap
	clonePlanArgs                = workflowprofile.ClonePlanArgs
	singleObjectiveIntent        = workflowprofile.SingleObjectiveIntent
	terminalGenericAssessment    = workflowprofile.TerminalGenericAssessment
	workflowStageContextForState = workflowprofile.StageContextForState
	toolCallCompleted            = workflowprofile.ToolCallCompleted
	modelCallFromChat            = workflowprofile.ModelCallFromChat
	compactToolArgsFingerprint   = workflowprofile.CompactToolArgsFingerprint
	currentSearchDateForTimezone = workflowprofile.CurrentDateForTimezone
	workflowClientTimezone       = workflowprofile.ClientTimezone
)
