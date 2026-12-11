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
	// BrowserStageAssessGoalPrefix matches every assess_goal_* stage.
	BrowserStageAssessGoalPrefix = workflowprofile.BrowserStageAssessGoalPrefix
	// WebsiteURLSourceFact records whether a website URL came from the
	// owner or the model.
	WebsiteURLSourceFact = workflowprofile.WebsiteURLSourceFact
)

// The browser URL canonicalization and the browser state readers live in
// workflowprofile, shared with the stage loop.
var (
	NormalizeBrowserURL         = workflowprofile.NormalizeBrowserURL
	NormalizeBrowserEvidenceURL = workflowprofile.NormalizeBrowserEvidenceURL
	BrowserSafeResultURL        = workflowprofile.BrowserSafeResultURL
	BrowserSafeHandoffURL       = workflowprofile.BrowserSafeHandoffURL
	BrowserSafePersistenceURL   = workflowprofile.BrowserSafePersistenceURL
	BrowserLoginResumeURLUsable = workflowprofile.BrowserLoginResumeURLUsable
	BrowserActiveStage          = workflowprofile.BrowserActiveStage
	CurrentBrowserSnapshotRefs  = workflowprofile.CurrentBrowserSnapshotRefs
	CurrentBrowserSnapshot      = workflowprofile.CurrentBrowserSnapshot
	IsBrowserInteractionR4      = workflowprofile.IsBrowserInteractionR4
)

var (
	anyMap                       = workflowprofile.AnyMap
	anySlice                     = workflowprofile.AnySlice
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
