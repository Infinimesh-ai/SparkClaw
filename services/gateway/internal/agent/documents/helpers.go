package documents

import (
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/semanticrouting"
)

// The Profile contract and helpers the document Workflows share with the
// stage loop, under the names the agent package gives them.

type (
	workflowPreparation         = workflowprofile.Preparation
	workflowStageContext        = workflowprofile.StageContext
	workflowEvidenceRequirement = workflowprofile.EvidenceRequirement
	workflowFinalizationMode    = workflowprofile.FinalizationMode
	workflowRoutingSemantics    = semanticrouting.WorkflowSemantics
	workflowRoutingVariant      = semanticrouting.IntentVariant
	workflowClarifyLabel        = semanticrouting.ClarifyLabel
	workflowRouteTemplate       = semanticrouting.RouteTemplate
)

const (
	workflowEvidenceStructured   = workflowprofile.EvidenceStructured
	workflowFinalizationGrounded = workflowprofile.FinalizationGrounded
	workflowFinalizationModel    = workflowprofile.FinalizationModel
)

var (
	anyMap                       = workflowprofile.AnyMap
	anySlice                     = workflowprofile.AnySlice
	baseNodeAssessment           = workflowprofile.BaseNodeAssessment
	boolLikeValue                = workflowprofile.BoolLikeValue
	boolValue                    = workflowprofile.BoolValue
	boundedUTF8Prefix            = workflowprofile.BoundedUTF8Prefix
	cleanOptionalString          = workflowprofile.CleanOptionalString
	cloneAnyMap                  = workflowprofile.CloneAnyMap
	containsOutcomeSignal        = workflowprofile.ContainsOutcomeSignal
	documentAnySliceFromAny      = workflowprofile.AnySliceFromAny
	firstNonEmptyString          = workflowprofile.FirstNonEmptyString
	firstNonNil                  = workflowprofile.FirstNonNil
	groundedTargetFactKey        = workflowprofile.GroundedTargetFactKey
	intLikeValue                 = workflowprofile.IntLikeValue
	packWholeEvidenceLines       = workflowprofile.PackWholeEvidenceLines
	quoteInline                  = workflowprofile.QuoteInline
	singleObjectiveIntent        = workflowprofile.SingleObjectiveIntent
	stringListValue              = workflowprofile.StringListValue
	stringValue                  = workflowprofile.StringValue
	toolCallCompleted            = workflowprofile.ToolCallCompleted
	toolDefinitionRequiredArgs   = workflowprofile.ToolDefinitionRequiredArgs
	usefulStructuredValue        = workflowprofile.UsefulStructuredValue
	workflowStageContextForState = workflowprofile.StageContextForState
)
