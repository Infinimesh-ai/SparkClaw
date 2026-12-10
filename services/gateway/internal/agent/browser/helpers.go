package browser

import (
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/semanticrouting"
)

// The Profile contract and helpers the browser Workflows share with the stage
// loop, under the names the agent package gives them.

type (
	workflowCapacity            = workflowprofile.Capacity
	workflowPreparation         = workflowprofile.Preparation
	workflowStageContext        = workflowprofile.StageContext
	workflowFinalizationMode    = workflowprofile.FinalizationMode
	workflowEvidenceRequirement = workflowprofile.EvidenceRequirement
	workflowRoutingSemantics    = semanticrouting.WorkflowSemantics
	workflowRoutingVariant      = semanticrouting.IntentVariant
	workflowClarifyLabel        = semanticrouting.ClarifyLabel
	workflowRouteTemplate       = semanticrouting.RouteTemplate
)

const (
	workflowFinalizationGrounded = workflowprofile.FinalizationGrounded
	workflowFinalizationModel    = workflowprofile.FinalizationModel
	workflowEvidenceStructured   = workflowprofile.EvidenceStructured
	maxWorkflowStageCap          = workflowprofile.MaxStageCap
)

var (
	anyMap                       = workflowprofile.AnyMap
	stringValue                  = workflowprofile.StringValue
	intLikeValue                 = workflowprofile.IntLikeValue
	firstNonEmptyString          = workflowprofile.FirstNonEmptyString
	appendUniqueString           = workflowprofile.AppendUniqueString
	containsAny                  = workflowprofile.ContainsAny
	containsOutcomeSignal        = workflowprofile.ContainsOutcomeSignal
	baseNodeAssessment           = workflowprofile.BaseNodeAssessment
	singleObjectiveIntent        = workflowprofile.SingleObjectiveIntent
	workflowStageContextForState = workflowprofile.StageContextForState
)
