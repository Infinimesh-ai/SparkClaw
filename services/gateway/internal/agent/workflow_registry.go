package agent

import (
	"errors"
	"fmt"
	"sort"

	browserworkflow "github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/browser"
	documentworkflow "github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/documents"
	goalworkflow "github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/goals"
	mcdworkflow "github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/mcd"
	medicineworkflow "github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/medicine"

	weatherworkflow "github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/weather"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/capability"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/semanticrouting"
)

const workflowExecutionModelLane = workflowprofile.ExecutionModelLane
const documentWorkflowModelLane = workflowprofile.DocumentModelLane

var workflowModelLaneForProfile = workflowprofile.ModelLaneForProfile

type workflowProfile = workflowprofile.Profile

type workflowPreparation = workflowprofile.Preparation

type workflowDecisionSemantics interface {
	DecisionRules(app.WorkflowNode) []string
	DecisionResolvedInstruction(app.ToolDirectoryEntry) string
}

type workflowDirectoryLimitProfile interface {
	DirectoryLimit() int
}

type workflowDecisionReasonProfile interface {
	DecisionReasonCodes() workflowDecisionReasonCodes
}

type workflowDecisionReasonCodes struct {
	NoMatch  string
	Invalid  string
	Selected string
}

// A typed Runtime stage still uses the frozen Workflow scope and ordinary
// tool outcomes; it reaches the Runtime through the StageRuntime.
type workflowRuntimeStageProfile = workflowprofile.RuntimeStageProfile

// Some runtime-owned entry stages deliberately render a disabled capability
// without model calls when no execution tools can be materialized.
type workflowUnavailableStageProfile interface {
	AllowUnavailableTools() bool
}

type workflowDirectStageProfile = workflowprofile.DirectStageProfile

type workflowAlwaysDirectProfile = workflowprofile.AlwaysDirectProfile

type workflowFinalizationMode = workflowprofile.FinalizationMode

const (
	workflowFinalizationGrounded = workflowprofile.FinalizationGrounded
	workflowFinalizationModel    = workflowprofile.FinalizationModel
)

type workflowRoutingSemantics = semanticrouting.WorkflowSemantics
type workflowRoutingVariant = semanticrouting.IntentVariant
type workflowClarifyLabel = semanticrouting.ClarifyLabel
type workflowRouteTemplate = semanticrouting.RouteTemplate

type workflowStageContext = workflowprofile.StageContext

type workflowEvidenceSliceMode = workflowprofile.EvidenceSliceMode

const (
	workflowEvidenceHead       = workflowprofile.EvidenceHead
	workflowEvidenceStructured = workflowprofile.EvidenceStructured
)

type workflowEvidenceRequirement = workflowprofile.EvidenceRequirement

type workflowProfileRegistry struct {
	byCapability map[app.CapabilityID]workflowProfile
	byID         map[app.WorkflowID]workflowProfile
	byContract   map[workflowProfileKey]workflowProfile
	// capacity sizes the caps of capacity-derived plans when they are frozen.
	capacity workflowCapacity
}

type workflowProfileKey struct {
	ID       app.WorkflowID
	Revision int
}

type resolvedWorkflow struct {
	Profile workflowProfile
	Intent  app.IntentEnvelope
	Plan    app.WorkflowPlan
}

func newWorkflowProfileRegistry(profiles ...workflowProfile) workflowProfileRegistry {
	registry := workflowProfileRegistry{
		byCapability: make(map[app.CapabilityID]workflowProfile, len(profiles)),
		byID:         make(map[app.WorkflowID]workflowProfile, len(profiles)),
		byContract:   make(map[workflowProfileKey]workflowProfile, len(profiles)),
	}
	for _, profile := range profiles {
		if profile == nil || profile.ID() == "" || profile.Revision() <= 0 || profile.Capability() == "" || profile.Finalization() == "" {
			panic("workflow profile registration is incomplete")
		}
		key := workflowProfileKey{ID: profile.ID(), Revision: profile.Revision()}
		if _, exists := registry.byContract[key]; exists {
			panic(fmt.Sprintf("duplicate workflow profile registration: %s r%d", profile.ID(), profile.Revision()))
		}
		registry.byContract[key] = profile
		current := registry.byID[profile.ID()]
		if current == nil || profile.Revision() > current.Revision() {
			if byCapability := registry.byCapability[profile.Capability()]; byCapability != nil && byCapability.ID() != profile.ID() {
				panic("duplicate workflow capability registration: " + string(profile.Capability()))
			}
			registry.byID[profile.ID()] = profile
			registry.byCapability[profile.Capability()] = profile
		}
	}
	return registry
}

func defaultWorkflowProfileRegistry() workflowProfileRegistry {
	return newWorkflowProfileRegistry(
		mcdworkflow.OrderProfile{},
		goalworkflow.Profile{},
		aiChatProfile{provider: "chatgpt"},
		aiChatProfile{provider: "claude"},
		aiChatProfile{provider: "gemini"},
		aiChatProfile{provider: "grok"},
		medicineworkflow.BoxQueryProfile{},
		medicineworkflow.BoxEditProfile{},
		medicineworkflow.DrugInfoProfile{},
		conversationAnswerProfile{},
		browserInternetSearchProfile{},
		weatherworkflow.Profile{},
		browserworkflow.BrowserAutomationProfile{},
		browserworkflow.BrowserPageReadProfile{},
		browserworkflow.BrowserInteractionProfile{},
		browserEmailProfile{},
		documentworkflow.ReadProfile{},
		documentEditProfile{},
		localMindReadProfile{},
		localMindWriteProfile{},
		localMindQueryProfile{},
		localMindCancelProfile{},
		scheduleManageProfile{},
		codingAgentManageProfile{},
		emailQueryProfile{},
	)
}

func workflowProfileDirectoryLimit(profile workflowProfile) int {
	if bounded, ok := profile.(workflowDirectoryLimitProfile); ok {
		if limit := bounded.DirectoryLimit(); limit > 0 && limit <= 32 {
			return limit
		}
	}
	return 32
}

func workflowProfileDecisionReasonCodes(profile workflowProfile) workflowDecisionReasonCodes {
	if semantic, ok := profile.(workflowDecisionReasonProfile); ok {
		codes := semantic.DecisionReasonCodes()
		if codes.NoMatch != "" && codes.Invalid != "" && codes.Selected != "" {
			return codes
		}
	}
	return workflowDecisionReasonCodes{
		NoMatch: "no_registered_editor_matches", Invalid: "edit_operation_selection_invalid", Selected: "edit_operation_selected",
	}
}

func (r workflowProfileRegistry) Get(id app.WorkflowID, revision ...int) (workflowProfile, error) {
	if len(revision) > 1 {
		return nil, errors.New("workflow profile lookup accepts at most one revision")
	}
	if len(revision) == 1 {
		profile, ok := r.byContract[workflowProfileKey{ID: id, Revision: revision[0]}]
		if !ok {
			return nil, fmt.Errorf("persisted workflow profile is not registered: %s r%d", id, revision[0])
		}
		return profile, nil
	}
	profile, ok := r.byID[id]
	if !ok {
		return nil, errors.New("persisted workflow profile is not registered: " + string(id))
	}
	return profile, nil
}

func (r workflowProfileRegistry) SemanticGraph(catalog capability.Catalog) (*semanticrouting.Graph, error) {
	registrations := make([]semanticrouting.Registration, 0, len(r.byID))
	for _, profile := range r.sortedProfiles() {
		registrations = append(registrations, semanticrouting.Registration{
			Capability: profile.Capability(),
			Workflow: app.WorkflowContractRef{
				ID: profile.ID(), Revision: profile.Revision(),
			},
			Semantics: profile.RoutingSemantics(),
		})
	}
	attachRoutingBoundaries(registrations, routingBoundaryPairs)
	return semanticrouting.Compile(catalog, registrations)
}

// routingRules are the registered Profiles' rules for one section of the
// shared intent decision prompt, in Profile ID order.
func (r workflowProfileRegistry) routingRules(section workflowprofile.RoutingRuleSection) []string {
	var out []string
	for _, profile := range r.sortedProfiles() {
		contributing, ok := profile.(workflowprofile.RoutingRuleProfile)
		if !ok {
			continue
		}
		for _, rule := range contributing.RoutingRules() {
			if rule.Section == section {
				out = append(out, rule.Text)
			}
		}
	}
	return out
}

func (r workflowProfileRegistry) sortedProfiles() []workflowProfile {
	profiles := make([]workflowProfile, 0, len(r.byID))
	for _, profile := range r.byID {
		profiles = append(profiles, profile)
	}
	sort.Slice(profiles, func(i, j int) bool {
		return profiles[i].ID() < profiles[j].ID()
	})
	return profiles
}

func (r workflowProfileRegistry) Resolve(catalog capability.Catalog, decision app.RouteDecision, sourceTurnID string) (resolvedWorkflow, error) {
	if err := catalog.ValidateDecision(decision); err != nil {
		return resolvedWorkflow{}, err
	}
	leafID, err := routeLeaf(decision)
	if err != nil {
		return resolvedWorkflow{}, err
	}
	leaf, err := catalog.ResolveLeaf(decision.CapabilityPath)
	if err != nil || leaf.Workflow == nil {
		return resolvedWorkflow{}, errors.New("matched capability leaf has no workflow contract")
	}
	profile, ok := r.byCapability[leafID]
	if !ok {
		return resolvedWorkflow{}, fmt.Errorf("capability %q has no registered workflow", leafID)
	}
	if leaf.Workflow.ID != profile.ID() || leaf.Workflow.Revision != profile.Revision() {
		return resolvedWorkflow{}, fmt.Errorf("capability %q workflow contract does not match its registry entry", leafID)
	}
	var intent app.IntentEnvelope
	var plan app.WorkflowPlan
	if sized, ok := profile.(workflowCapacityProfile); ok {
		intent, plan, err = sized.ResolveWithCapacity(decision, sourceTurnID, r.capacity)
	} else {
		intent, plan, err = profile.Resolve(decision, sourceTurnID)
	}
	if err != nil {
		return resolvedWorkflow{}, err
	}
	freezeWorkflowSupportRequirements(profile, &plan)
	freezeWorkflowStructuralGathers(profile, &plan)
	freezeWorkflowGatherCaps(&plan, r.capacity)
	if err := validateWorkflowPlan(intent, profile, plan); err != nil {
		return resolvedWorkflow{}, err
	}
	return resolvedWorkflow{Profile: profile, Intent: intent, Plan: plan}, nil
}

// workflowProfileAlwaysDirect reports the always-direct marker.
func workflowProfileAlwaysDirect(profile workflowProfile) bool {
	_, alwaysDirect := profile.(workflowAlwaysDirectProfile)
	return alwaysDirect
}

func freezeWorkflowSupportRequirements(profile workflowProfile, plan *app.WorkflowPlan) {
	if plan == nil {
		return
	}
	if workflowProfileAlwaysDirect(profile) {
		return
	}
	support := []app.CapabilityRequirement{{Name: app.ToolCapabilityObservationRead}}
	for nodeIndex := range plan.Nodes {
		node := &plan.Nodes[nodeIndex]
		if node.Goal.Completion != app.CompletionEvidence || node.InvocationMode == app.WorkflowInvocationDirectOnce {
			continue
		}
		node.InitialScope.SupportRequirements = append([]app.CapabilityRequirement(nil), support...)
		for transitionIndex := range node.Transitions {
			if node.Transitions[transitionIndex].Replace != nil {
				node.Transitions[transitionIndex].Replace.SupportRequirements = append([]app.CapabilityRequirement(nil), support...)
			}
		}
	}
}
