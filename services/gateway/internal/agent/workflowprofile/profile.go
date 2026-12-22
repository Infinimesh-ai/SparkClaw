// Package workflowprofile is the contract between the agent stage loop and
// the Workflow Profiles of its domains.
//
// Seam: a domain package (agent/weather, ...) imports workflowprofile, never
// the agent package, and exports its Profile types and the pure domain logic
// they need. The agent package registers those Profiles in its profile
// registry and keeps the Runtime glue (model calls, store access). The agent
// package names these types through aliases, so its stage loop and the
// Profiles it still holds itself are unchanged. A domain Profile whose
// stages run on its own stage machine implements RuntimeStageProfile and
// reaches the Runtime only through StageRuntime. workflowprofile imports no
// domain package.
package workflowprofile

import (
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/semanticrouting"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolspec"
)

// Profile is one registered Workflow: how a route resolves into a frozen
// plan and how the stage loop assesses and instructs each of its stages.
type Profile interface {
	ID() app.WorkflowID
	Revision() int
	Capability() app.CapabilityID
	RoutingSemantics() semanticrouting.WorkflowSemantics
	Finalization() FinalizationMode
	Resolve(app.RouteDecision, string) (app.IntentEnvelope, app.WorkflowPlan, error)
	Prepare(*app.WorkflowState) (Preparation, error)
	Assess(*app.WorkflowState, app.ToolOutcome) app.NodeAssessment
	StageContext(*app.WorkflowState) StageContext
	TransitionInstruction(app.ToolOutcome, app.NodeAssessment) string
}

// Preparation is the deterministic work a Profile does on a freshly
// resolved Workflow before the first stage.
type Preparation struct {
	TransitionID app.TransitionID
	CompleteNode bool
	OutcomeRefs  []app.ResourceRef
}

// DirectStageProfile is a Profile whose stages Runtime may invoke without a
// model step.
type DirectStageProfile interface {
	DirectStage(*app.WorkflowState) bool
	DirectStageArguments(*app.WorkflowState) map[string]any
}

// AlwaysDirectProfile is a DirectStageProfile whose stages never need a
// model step.
type AlwaysDirectProfile interface {
	DirectStageProfile
	AlwaysDirectWorkflowProfile()
}

// FinalizationMode decides who writes the user-visible answer.
type FinalizationMode string

const (
	FinalizationGrounded FinalizationMode = "grounded"
	FinalizationModel    FinalizationMode = "model"
)

// RouteFinalizationProfile is a Profile whose FinalizationMode depends on the
// frozen route, such as weather, which answers with a card or with text.
type RouteFinalizationProfile interface {
	RouteFinalization(app.RouteDecision) FinalizationMode
}

// FinalizationFor is the finalization of a run of profile.
func FinalizationFor(profile Profile, state *app.WorkflowState) FinalizationMode {
	if routed, ok := profile.(RouteFinalizationProfile); ok && state != nil {
		return routed.RouteFinalization(state.Route)
	}
	return profile.Finalization()
}

// StageContext is what one stage of the active node runs with.
type StageContext struct {
	TaskType             string                `json:"task_type"`
	EvidenceNeed         string                `json:"evidence_need"`
	DataScope            string                `json:"data_scope,omitempty"`
	ToolMode             string                `json:"tool_mode"`
	BrowserMode          string                `json:"browser_mode,omitempty"`
	RequiresToolEvidence bool                  `json:"requires_tool_evidence,omitempty"`
	EstimatedRisk        app.RiskLevel         `json:"estimated_risk"`
	ModelLaneHint        string                `json:"model_lane_hint"`
	Reason               string                `json:"reason"`
	WorkflowID           app.WorkflowID        `json:"-"`
	WorkflowNodeID       app.WorkflowNodeID    `json:"-"`
	ScopeRevision        int                   `json:"-"`
	Capability           string                `json:"-"`
	EvidenceRequirements []EvidenceRequirement `json:"-"`
	SemanticVariables    []string              `json:"semantic_variables"`
	// FinalizedByModel marks a stage of a Profile whose user-visible answer is
	// synthesized from the completed evidence. Its step final only reports the
	// node complete and carries no answer text.
	FinalizedByModel bool `json:"-"`
	// Gather is set while the active node runs a model-judged gathering
	// loop: its final carries a verdict instead of an answer.
	Gather *GatherStage `json:"-"`
	// DecodingEnums narrows tool arguments at decoding time only: tool name
	// to argument name to its allowed values. The prompt keeps each tool's
	// plain schema, and ToolHub still validates the executed arguments.
	DecodingEnums map[string]map[string][]string `json:"-"`
	// ActionsOnly drops the final variant from the step grammar: a stage
	// that must end in one of its tools never decodes a final it would
	// reject.
	ActionsOnly bool `json:"-"`
	// Rules are the stage's fixed prompt rules, such as how the document
	// edit step chooses among its editors. They render once, in the system
	// prompt, so every step of the stage shares them.
	Rules []string `json:"-"`
	// UnsupportedReasonCode offers the stage one typed outcome besides its
	// actions: {"type":"final","status":"unsupported"} when no visible tool
	// implements the request. Runtime blocks the node with this reason code.
	UnsupportedReasonCode string `json:"-"`
}

type EvidenceSliceMode string

const (
	EvidenceHead       EvidenceSliceMode = "head"
	EvidenceStructured EvidenceSliceMode = "structured"
)

type EvidenceRequirement struct {
	SourceNodeID app.WorkflowNodeID
	ResourceKind string
	Mode         EvidenceSliceMode
	MaxBytes     int
	Optional     bool
}

// GatherStage is the gathering state one model step sees.
type GatherStage struct {
	NodeID      app.WorkflowNodeID
	FloorMet    bool
	OnExhausted app.GatherExhaustion
	// Floor states what meets the floor, in tool names. It is fixed for the
	// node, so the step request stays prefix-stable.
	Floor []GatherFloorTools
	// Exhausted names the gathering tools whose call cap is used up; they
	// are no longer visible, and the step says why.
	Exhausted []string
	// Rounds counts the completed rounds of a round-gathering node.
	Rounds int
	// Check lets the Profile rewrite a gathering call's arguments or reject
	// it with an observation; nil admits every call as is.
	Check func(state *app.WorkflowState, tool string, args map[string]any) (map[string]any, string)
}

type GatherFloorTools struct {
	Tools []string
	Min   int
}

// RoutingRuleSection places a Profile's rule in the shared intent decision
// prompt.
type RoutingRuleSection int

const (
	// RoutingRuleResolution rules follow the shared rule on resolving
	// follow-up references from current-turn resources and recent context.
	RoutingRuleResolution RoutingRuleSection = iota + 1
	// RoutingRuleBoundary rules follow the shared rule on external evidence
	// and settle which candidate owns a cross-domain request.
	RoutingRuleBoundary
)

// RoutingRule is one line a Profile contributes to the shared intent
// decision prompt.
type RoutingRule struct {
	Section RoutingRuleSection
	Text    string
}

// RoutingRuleProfile is a Profile that contributes domain rules to the
// shared intent decision prompt. The prompt renders the rules of the
// registered Profiles in Profile ID order, each Profile's rules in order.
type RoutingRuleProfile interface {
	RoutingRules() []RoutingRule
}

// ApprovalComposerProfile is a Profile that writes the approval summary of
// a tool call from its run's Workflow state, for the approval composers it
// owns. The core asks the Profile of the run's Workflow; a false result
// falls back to the static approval wording.
type ApprovalComposerProfile interface {
	ComposeApprovalSummary(composer toolspec.ApprovalComposer, state *app.WorkflowState, args map[string]any) (string, bool)
}

// ApprovedFinalAnswerProfile is a Profile that answers a Workflow resumed
// after an approval and succeeded without a final answer, from the tool
// calls the approval resumed with.
type ApprovedFinalAnswerProfile interface {
	ApprovedFinalAnswer(state *app.WorkflowState, approvedCalls []app.ToolCall) (string, bool)
}

// ToolPlan is a tool call the stage loop planned for the active node,
// before it runs.
type ToolPlan struct {
	Name           string
	Args           map[string]any
	WorkflowNodeID app.WorkflowNodeID
	Capability     string
}

// ToolPlanProfile is a Profile that validates a planned tool call of its
// Workflow against the Workflow state before it runs.
type ToolPlanProfile interface {
	ValidateToolPlan(state *app.WorkflowState, plan ToolPlan) error
}

// ToolSchemaProfile is a Profile that narrows the tool schemas an active
// node exposes to its Workflow state. The stage loop applies it after its
// own schema materialization and before the model tool projection.
type ToolSchemaProfile interface {
	MaterializeToolSchemas(definitions []app.ToolDefinition, state *app.WorkflowState, nodeID app.WorkflowNodeID) []app.ToolDefinition
}

// RouteFactsProfile is a Profile that grounds route facts in the owner's
// text when intent routing resolves a route to its Workflow.
type RouteFactsProfile interface {
	RouteFacts(content string) map[string]string
}

// LoginHandoffProfile is a Profile whose tool calls may pause its run for
// the owner to do a browser step (a sign-in, a verification, an owner
// decision, or a takeover). The owner answers in the approval box: approve
// means the owner did the step, reject cancels; a chat message is not an
// answer. The core keeps the pause and resume lifecycle; the Profile decides
// what a sign-in looks like.
type LoginHandoffProfile interface {
	// LoginChallenge assesses a completed tool call: the assessment audit
	// event (none when the tool cannot show a sign-in), whether the call asks
	// for a handoff, and the block fields it observed. earlier lists the
	// run's earlier calls and is read only when the call names no page; a
	// handoff with no known page has an empty LoginHandoffURL.
	LoginChallenge(call app.ToolCall, planArgs map[string]any, earlier func() ([]app.ToolCall, error)) (assessment app.AuditEvent, observed app.BrowserLoginBlock, handoff bool, err error)
	// HandoffApproval words the approval box for one waiting handoff.
	HandoffApproval(block app.BrowserLoginBlock) (summary, reason string)
	// LoginPagePlan is the visible-page tool call of a resume step: open the
	// block's sign-in page (target; no tool when it has none), or list the
	// tabs, or a snapshot of pageID.
	LoginPagePlan(block app.BrowserLoginBlock, pageID, reason, goal string, open bool) (tool string, args map[string]any, target string)
	// LoginPage reads the page a tab list or open call selected, preferring
	// preferredPageIDs, and whether the call found no page at all.
	LoginPage(call app.ToolCall, preferredPageIDs ...string) (url, pageID string, noPages, found bool)
	// LoginTarget checks the signed-in page against the Workflow's frozen
	// target (state nil: no Workflow) and returns the URL safe to persist.
	LoginTarget(state *app.WorkflowState, block app.BrowserLoginBlock, url, pageID string) (expected, safeURL string, matches bool, err error)
	// LoginVisibleEvidence validates the visible snapshot: its assessment
	// audit event, and either the evidence or the block waiting again.
	LoginVisibleEvidence(state *app.WorkflowState, block app.BrowserLoginBlock, call app.ToolCall, outcome app.ToolOutcome) (assessment app.AuditEvent, evidence *app.BrowserResultEvidence, waiting app.BrowserLoginBlock)
	// LoginMessage is the owner message of a pause: kind is paused,
	// canceled, rejected (target is the expected page, current the page the
	// owner left) or waiting.
	LoginMessage(kind string, block app.BrowserLoginBlock, target, current string) string
	// LoginHandoffReset is the stage the interrupted node restarts at and the
	// transitions whose activations survive the restart.
	LoginHandoffReset() (stage string, preserved map[app.TransitionID]bool)
}
