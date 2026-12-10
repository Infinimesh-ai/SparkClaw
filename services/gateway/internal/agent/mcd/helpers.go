package mcd

import (
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/semanticrouting"
)

// The Profile contract and helpers the McDonald's Workflow shares with the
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
	workflowFinalizationGrounded = workflowprofile.FinalizationGrounded
	workflowFailureStateInvalid  = workflowprofile.FailureStateInvalid
)

var (
	anyMap                       = workflowprofile.AnyMap
	appendUniqueString           = workflowprofile.AppendUniqueString
	baseNodeAssessment           = workflowprofile.BaseNodeAssessment
	singleObjectiveIntent        = workflowprofile.SingleObjectiveIntent
	workflowStageContextForState = workflowprofile.StageContextForState
	toolCallCompleted            = workflowprofile.ToolCallCompleted
	modelCallFromChat            = workflowprofile.ModelCallFromChat
)
