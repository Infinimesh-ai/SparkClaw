package goals

import (
	"slices"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/semanticrouting"
)

// The Profile contract and helpers the goal Workflow shares with the stage
// loop, under the names the agent package gives them.

type (
	workflowPreparation      = workflowprofile.Preparation
	workflowStageContext     = workflowprofile.StageContext
	workflowFinalizationMode = workflowprofile.FinalizationMode
	workflowRoutingSemantics = semanticrouting.WorkflowSemantics
	workflowRoutingVariant   = semanticrouting.IntentVariant
	workflowClarifyLabel     = semanticrouting.ClarifyLabel
	workflowRouteTemplate    = semanticrouting.RouteTemplate
)

const workflowFinalizationModel = workflowprofile.FinalizationModel

var (
	singleObjectiveIntent        = workflowprofile.SingleObjectiveIntent
	terminalGenericAssessment    = workflowprofile.TerminalGenericAssessment
	workflowStageContextForState = workflowprofile.StageContextForState
	modelCallFromChat            = workflowprofile.ModelCallFromChat
	containsString               = slices.Contains[[]string, string]
)
