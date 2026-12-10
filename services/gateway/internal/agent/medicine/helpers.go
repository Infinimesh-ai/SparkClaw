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
)

const (
	workflowFinalizationGrounded = workflowprofile.FinalizationGrounded
	workflowFinalizationModel    = workflowprofile.FinalizationModel
)

var (
	anyMap                       = workflowprofile.AnyMap
	clonePlanArgs                = workflowprofile.ClonePlanArgs
	singleObjectiveIntent        = workflowprofile.SingleObjectiveIntent
	terminalGenericAssessment    = workflowprofile.TerminalGenericAssessment
	workflowStageContextForState = workflowprofile.StageContextForState
)
