package agent

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

// Evidence gathering loop (docs/evidence-gathering-loop-design.md, G0).
//
// A node that declares Gather may call its read-only capabilities several
// times. With a model judge the node stays active after every call and the
// next step chooses another call or a final verdict; the verdict schema only
// allows "unavailable" until the floor is met. A run-level ledger rejects a
// repeated identical call instead of executing it again, and an exhausted
// node finalizes as partial instead of discarding its evidence.

const (
	// gatherContinueReason marks the assessment that keeps a model-judged
	// gathering node active after one call.
	gatherContinueReason = "gather_continue"
	// gatherMaxDuplicates ends the loop as partial after this many rejected
	// duplicate calls in one node.
	gatherMaxDuplicates = 2
	// gatherMaxFailedRetries lets a failed call be retried once.
	gatherMaxFailedRetries = 1
	// gatherMaxMissingItems and gatherMaxMissingRunes bound the parsed
	// missing list; the decoding schema carries no such caps.
	gatherMaxMissingItems = 8
	gatherMaxMissingRunes = 120
	// gatherJudgeSteps is the stage allowance per gathering node on top of
	// its calls: the final verdict and the duplicate rejections.
	gatherJudgeSteps = 1 + gatherMaxDuplicates
	// gatherRoundCompleteReason marks the assessment that ends one round of
	// a round-gathering node; the next step judges the evidence so far.
	gatherRoundCompleteReason = "gather_round_complete"
	// gatherDefaultMaxStages is the default stage cap of a plan without a
	// repeated node.
	gatherDefaultMaxStages = 32
)

// gatherFingerprintIgnoredArguments are Runtime-owned arguments that do not
// change what a read returns.
var gatherFingerprintIgnoredArguments = map[string]bool{
	"browser_mode": true, "presentation": true, "surface_visible": true, "reason": true,
}

// workflowGatherStage is the gathering state one model step sees.
type workflowGatherStage struct {
	NodeID      app.WorkflowNodeID
	FloorMet    bool
	OnExhausted app.GatherExhaustion
	// Floor states what meets the floor, in tool names. It is fixed for the
	// node, so the step request stays prefix-stable.
	Floor []workflowGatherFloorTools
	// Exhausted names the gathering tools whose call cap is used up; they
	// are no longer visible, and the step says why.
	Exhausted []string
	// Rounds counts the completed rounds of a round-gathering node.
	Rounds int
	// Check lets the Profile rewrite a gathering call's arguments or reject
	// it with an observation; nil admits every call as is.
	Check func(state *app.WorkflowState, tool string, args map[string]any) (map[string]any, string)
}

// workflowGatherCallProfile is a Profile that checks the gathering calls
// its model writes.
type workflowGatherCallProfile interface {
	GatherCallCheck(state *app.WorkflowState, tool string, args map[string]any) (map[string]any, string)
}

type workflowGatherFloorTools struct {
	Tools []string
	Min   int
}

// gatherStageFloor names, for each floor, the registered tools of its
// capability.
func gatherStageFloor(node app.WorkflowNode, definitions []app.ToolDefinition) []workflowGatherFloorTools {
	if node.Gather == nil {
		return nil
	}
	out := make([]workflowGatherFloorTools, 0, len(node.Gather.Floor))
	for _, floor := range node.Gather.Floor {
		tools := []string{}
		for _, definition := range definitions {
			for _, capability := range append([]string{floor.Capability}, floor.Alternatives...) {
				if toolDefinitionHasCapability(definition, capability) && !containsString(tools, definition.Name) {
					tools = append(tools, definition.Name)
				}
			}
		}
		sort.Strings(tools)
		out = append(out, workflowGatherFloorTools{Tools: tools, Min: floor.Min})
	}
	return out
}

// gatherFloorStatement is the contract line that says what meets the floor.
func gatherFloorStatement(floor []workflowGatherFloorTools) string {
	parts := []string{}
	for _, item := range floor {
		if len(item.Tools) == 0 {
			continue
		}
		parts = append(parts, fmt.Sprintf("at least %d completed call(s) of %s", item.Min, strings.Join(item.Tools, " or ")))
	}
	if len(parts) == 0 {
		return ""
	}
	return "- Verdict floor: sufficient and partial need " + strings.Join(parts, ", and ") + " among the observations; results of other tools do not count toward it. Until the floor is met only unavailable is offered; return it only when the visible tools cannot obtain what is needed."
}

func validateNodeGather(node app.WorkflowNode) error {
	gather := node.Gather
	if gather == nil {
		return nil
	}
	if gather.Judge != app.GatherJudgeModel && gather.Judge != app.GatherJudgeStructural {
		return fmt.Errorf("workflow node %q gather judge %q is unsupported", node.ID, gather.Judge)
	}
	if gather.OnExhausted != app.GatherExhaustedPartial && gather.OnExhausted != app.GatherExhaustedBlock {
		return fmt.Errorf("workflow node %q gather exhaustion %q is unsupported", node.ID, gather.OnExhausted)
	}
	if node.Goal.Completion != app.CompletionEvidence {
		return fmt.Errorf("workflow node %q gathers evidence but does not complete on evidence", node.ID)
	}
	if gather.Judge == app.GatherJudgeStructural {
		return validateStructuralGather(node)
	}
	if len(node.AllowedRisks) == 0 {
		return fmt.Errorf("workflow node %q gather loop has no allowed risk", node.ID)
	}
	for _, risk := range node.AllowedRisks {
		if risk != app.RiskRead {
			return fmt.Errorf("workflow node %q gather loop allows non-read risk %q", node.ID, risk)
		}
	}
	if len(gather.Capabilities) == 0 {
		return fmt.Errorf("workflow node %q gather loop declares no capability", node.ID)
	}
	if gather.Judge == app.GatherJudgeModel && len(gather.Floor) == 0 {
		return fmt.Errorf("workflow node %q model-judged gather loop has no floor", node.ID)
	}
	for _, floor := range gather.Floor {
		if strings.TrimSpace(floor.RefKind) == "" || floor.Min < 1 || !containsString(gather.Capabilities, floor.Capability) {
			return fmt.Errorf("workflow node %q gather floor is incomplete or names a capability outside the loop", node.ID)
		}
		for _, alternative := range floor.Alternatives {
			if !containsString(gather.Capabilities, alternative) {
				return fmt.Errorf("workflow node %q gather floor alternative %q is outside the loop", node.ID, alternative)
			}
		}
	}
	if round := gather.Round; round != nil {
		if gather.Judge != app.GatherJudgeModel || strings.TrimSpace(round.Stage) == "" || len(round.Scope.Requirements) == 0 {
			return fmt.Errorf("workflow node %q gather round needs a model judge, a stage and a scope", node.ID)
		}
		if gather.FrozenFirst {
			return fmt.Errorf("workflow node %q gathers in rounds and cannot also freeze its first call", node.ID)
		}
	}
	if gather.MaxActions < 0 || gather.MaxActions > app.GatherMaxActionsCeiling {
		return fmt.Errorf("workflow node %q gather max actions %d exceeds %d", node.ID, gather.MaxActions, app.GatherMaxActionsCeiling)
	}
	ceiling := gatherCeiling(*gather)
	calls := 0
	seen := map[string]bool{}
	for _, capability := range gather.Capabilities {
		if capability == "" || seen[capability] {
			return fmt.Errorf("workflow node %q gather capability %q is empty or duplicated", node.ID, capability)
		}
		seen[capability] = true
		if !nodeScopesRequireCapability(node, capability) {
			return fmt.Errorf("workflow node %q gather capability %q is outside the node scope", node.ID, capability)
		}
		limit := gather.Caps[capability]
		if limit < 1 || limit > ceiling {
			return fmt.Errorf("workflow node %q gather capability %q has no frozen cap within 1..%d", node.ID, capability, ceiling)
		}
		calls += limit
	}
	if len(gather.Caps) != len(gather.Capabilities) {
		return fmt.Errorf("workflow node %q gather caps name an undeclared capability", node.ID)
	}
	if node.MaxAttempts < calls {
		return fmt.Errorf("workflow node %q max attempts %d are below its gather calls %d", node.ID, node.MaxAttempts, calls)
	}
	return nil
}

// validateStructuralGather checks a structurally judged node. It only
// declares which capabilities share the ledger and deduplication: the
// Profile's typed rule still completes it, so it has no floor, rounds, caps
// or frozen first call, and keeps its own risks and attempts.
func validateStructuralGather(node app.WorkflowNode) error {
	gather := node.Gather
	if len(gather.Floor) > 0 || gather.Round != nil || gather.FrozenFirst || gather.MaxActions != 0 || len(gather.Caps) > 0 || len(gather.ActionBytes) > 0 {
		return fmt.Errorf("workflow node %q structural gather declares model-judged fields", node.ID)
	}
	if len(gather.Capabilities) == 0 {
		return fmt.Errorf("workflow node %q gather loop declares no capability", node.ID)
	}
	seen := map[string]bool{}
	for _, capability := range gather.Capabilities {
		if capability == "" || seen[capability] {
			return fmt.Errorf("workflow node %q gather capability %q is empty or duplicated", node.ID, capability)
		}
		seen[capability] = true
		if !nodeScopesRequireCapability(node, capability) {
			return fmt.Errorf("workflow node %q gather capability %q is outside the node scope", node.ID, capability)
		}
	}
	return nil
}

// workflowStructuralGatherProfile names the nodes whose typed completion
// rule stays, and the capabilities of each that join the run ledger.
type workflowStructuralGatherProfile interface {
	StructuralGatherNodes() map[app.WorkflowNodeID][]string
}

// freezeWorkflowStructuralGathers declares the Profile's structurally
// judged nodes on a freshly resolved plan. Only nodes the plan has, and
// capabilities their scopes reach, are declared.
func freezeWorkflowStructuralGathers(profile workflowProfile, plan *app.WorkflowPlan) {
	declaring, ok := profile.(workflowStructuralGatherProfile)
	if !ok || plan == nil {
		return
	}
	declared := declaring.StructuralGatherNodes()
	for index := range plan.Nodes {
		node := &plan.Nodes[index]
		capabilities, ok := declared[node.ID]
		if !ok || node.Gather != nil {
			continue
		}
		reached := []string{}
		for _, capability := range capabilities {
			if nodeScopesRequireCapability(*node, capability) {
				reached = append(reached, capability)
			}
		}
		if len(reached) == 0 {
			continue
		}
		node.Gather = &app.NodeGather{Judge: app.GatherJudgeStructural, Capabilities: reached, OnExhausted: app.GatherExhaustedPartial}
	}
}

// activeStructuralGatherNode reports that the stage's node is an active,
// structurally judged gathering node.
func activeStructuralGatherNode(state *app.WorkflowState, nodeID app.WorkflowNodeID) bool {
	if state == nil || nodeID == "" {
		return false
	}
	node, ok := workflowPlanNode(state.Plan, nodeID)
	if !ok || node.Gather == nil || node.Gather.Judge != app.GatherJudgeStructural {
		return false
	}
	nodeState, ok := state.Nodes[nodeID]
	return ok && nodeState.Status == app.WorkflowNodeActive
}

// nodeScopesRequireCapability reports a capability the node can reach: in
// its initial scope, a transition's scope, or its round scope.
func nodeScopesRequireCapability(node app.WorkflowNode, capability string) bool {
	if scopeRequiresCapability(node.InitialScope, capability) {
		return true
	}
	for _, transition := range node.Transitions {
		if transition.Replace != nil && scopeRequiresCapability(*transition.Replace, capability) {
			return true
		}
		for _, requirement := range transition.Add {
			if requirement.Name == capability {
				return true
			}
		}
	}
	return node.Gather != nil && node.Gather.Round != nil && scopeRequiresCapability(node.Gather.Round.Scope, capability)
}

func gatherCeiling(gather app.NodeGather) int {
	if gather.MaxActions > 0 {
		return gather.MaxActions
	}
	return app.GatherMaxActionsCeiling
}

// freezeWorkflowGatherCaps writes each gathering capability's cap, derived
// from the model capacity, into the plan before it is validated and
// digested. It also sizes the plan budget for the derived calls.
func freezeWorkflowGatherCaps(plan *app.WorkflowPlan, capacity workflowCapacity) {
	if plan == nil {
		return
	}
	gathered := false
	stages := 0
	for index := range plan.Nodes {
		node := &plan.Nodes[index]
		if node.Gather == nil || node.Gather.Judge != app.GatherJudgeModel {
			// A structurally judged node runs its own stages, as before.
			stages += node.MaxAttempts
			for _, transition := range node.Transitions {
				stages += transition.MaxActivations
			}
			continue
		}
		items := 1
		if node.Repeat != nil {
			items = workflowRepeatMaxItems(*node.Repeat)
		}
		gathered = true
		ceiling := gatherCeiling(*node.Gather)
		caps := make(map[string]int, len(node.Gather.Capabilities))
		nodeCalls := 0
		for _, capability := range node.Gather.Capabilities {
			value := capacity.envelopeCap(ceiling)
			if bytes := node.Gather.ActionBytes[capability]; bytes > 0 {
				value = capacity.fixedResultCap(bytes, ceiling)
			}
			caps[capability] = value
			nodeCalls += value
		}
		node.Gather.Caps = caps
		if node.MaxAttempts < nodeCalls {
			node.MaxAttempts = nodeCalls
		}
		// Calls a Profile runs directly, such as continuation reads of a
		// round, count against the node's attempts but not its caps.
		nodeStages := node.MaxAttempts + gatherJudgeSteps
		for _, transition := range node.Transitions {
			nodeStages += transition.MaxActivations
		}
		stages += nodeStages * items
	}
	if !gathered {
		return
	}
	// The stage cap only grows past the default, so a gathering plan never
	// runs with fewer stages than a plan without the loop. The run's
	// tool-call budget stays the operator's: the caps bound the loop, and an
	// exhausted run budget finalizes as partial.
	if stages > gatherDefaultMaxStages {
		if plan.Budget == nil {
			plan.Budget = &app.WorkflowBudget{}
		}
		if plan.Budget.MaxStages == 0 {
			plan.Budget.MaxStages = min(maxWorkflowStageCap, stages)
		}
	}
}

func workflowPlanGathers(plan app.WorkflowPlan) bool {
	for _, node := range plan.Nodes {
		if node.Gather != nil {
			return true
		}
	}
	return false
}

// activeModelGatherNode returns the single active node when it runs a
// model-judged gathering loop.
func activeModelGatherNode(state *app.WorkflowState) (app.WorkflowNode, app.WorkflowNodeState, bool) {
	if state == nil || len(state.ActiveNodeIDs) != 1 {
		return app.WorkflowNode{}, app.WorkflowNodeState{}, false
	}
	node, ok := workflowPlanNode(state.Plan, state.ActiveNodeIDs[0])
	if !ok || node.Gather == nil || node.Gather.Judge != app.GatherJudgeModel {
		return app.WorkflowNode{}, app.WorkflowNodeState{}, false
	}
	nodeState, ok := state.Nodes[node.ID]
	if !ok || nodeState.Status != app.WorkflowNodeActive {
		return app.WorkflowNode{}, app.WorkflowNodeState{}, false
	}
	return node, nodeState, true
}

func gatherFloorMet(node app.WorkflowNode, state app.WorkflowNodeState) bool {
	if node.Gather == nil {
		return true
	}
	for _, floor := range node.Gather.Floor {
		count := 0
		for _, ref := range state.OutcomeRefs {
			if ref.Kind == floor.RefKind {
				count++
			}
		}
		if count < floor.Min {
			return false
		}
	}
	return true
}

// gatherRemainingCapabilities lists the gathering capabilities whose frozen
// cap is not yet used up.
func gatherRemainingCapabilities(node app.WorkflowNode, state app.WorkflowNodeState) []string {
	if node.Gather == nil {
		return nil
	}
	remaining := []string{}
	for _, capability := range node.Gather.Capabilities {
		used := 0
		if state.Gather != nil {
			used = state.Gather.Calls[capability]
		}
		if used < node.Gather.Caps[capability] {
			remaining = append(remaining, capability)
		}
	}
	return remaining
}

func gatherNodeCalls(state app.WorkflowNodeState) int {
	if state.Gather == nil {
		return 0
	}
	total := 0
	for _, count := range state.Gather.Calls {
		total += count
	}
	return total
}

// gatherExhaustedTools names the visible gathering tools whose capability
// cap is used up.
func gatherExhaustedTools(node app.WorkflowNode, state app.WorkflowNodeState, visible []app.ToolDefinition) []string {
	remaining := map[string]bool{}
	for _, capability := range gatherRemainingCapabilities(node, state) {
		remaining[capability] = true
	}
	out := []string{}
	for _, definition := range visible {
		for _, capability := range node.Gather.Capabilities {
			if !remaining[capability] && toolDefinitionHasCapability(definition, capability) && !containsString(out, definition.Name) {
				out = append(out, definition.Name)
			}
		}
	}
	sort.Strings(out)
	return out
}

// gatherVisibleTools keeps support tools and the gathering tools whose cap
// is not used up.
func gatherVisibleTools(node app.WorkflowNode, state app.WorkflowNodeState, visible []app.ToolDefinition) []app.ToolDefinition {
	remaining := map[string]bool{}
	for _, capability := range gatherRemainingCapabilities(node, state) {
		remaining[capability] = true
	}
	gathering := map[string]bool{}
	for _, capability := range node.Gather.Capabilities {
		gathering[capability] = true
	}
	out := make([]app.ToolDefinition, 0, len(visible))
	for _, definition := range visible {
		isGathering, allowed := false, false
		for _, descriptor := range definition.Capabilities {
			if gathering[descriptor.Name] {
				isGathering = true
				allowed = allowed || remaining[descriptor.Name]
			}
		}
		if !isGathering || allowed {
			out = append(out, definition)
		}
	}
	return out
}

// workflowGatherRoundProfile is a Profile whose node gathers in rounds. At
// the end of a round it may prove the request answered structurally, and
// it prepares its own state for the next round.
type workflowGatherRoundProfile interface {
	GatherRoundSufficient(state *app.WorkflowState, outcome app.ToolOutcome) bool
}

// gatherAssessment keeps a model-judged gathering node active after a call.
// A hard failure the Profile reports still blocks. A round-gathering node
// keeps the Profile's own transitions inside a round; the round's
// completion returns to the judge unless the Profile proves it sufficient.
func gatherAssessment(profile workflowProfile, state *app.WorkflowState, outcome app.ToolOutcome, assessment app.NodeAssessment) app.NodeAssessment {
	if state == nil {
		return assessment
	}
	node, ok := workflowPlanNode(state.Plan, outcome.NodeID)
	if !ok || node.Gather == nil || node.Gather.Judge != app.GatherJudgeModel || assessment.Status == app.AssessmentBlocked {
		return assessment
	}
	if node.Gather.Round != nil {
		if assessment.Status != app.AssessmentComplete || gatherPageContinues(node, outcome.Refs) {
			return assessment
		}
		if roundProfile, ok := profile.(workflowGatherRoundProfile); ok && roundProfile.GatherRoundSufficient(state, outcome) {
			return assessment
		}
		assessment.Status, assessment.ReasonCode = app.AssessmentNeedsMoreEvidence, gatherRoundCompleteReason
		return assessment
	}
	refs := outcome.Refs
	if assessment.SelectedRefs != nil {
		refs = assessment.SelectedRefs
	}
	return app.NodeAssessment{
		OutcomeID: outcome.ID, NodeID: outcome.NodeID,
		Status: app.AssessmentNeedsMoreEvidence, Signals: outcome.Signals,
		SelectedRefs: refs, ReasonCode: gatherContinueReason,
	}
}

// applyGatherContinue keeps the node on its stage under a new scope
// revision, so the next step materializes the remaining tools afresh.
func applyGatherContinue(state *app.WorkflowNodeState) {
	state.ScopeRevision++
	state.LastDirectory = nil
	state.SelectedEntries = nil
}

// applyGatherRoundComplete returns a round-gathering node to the stage and
// scope where a round starts; the next step judges the evidence so far.
func applyGatherRoundComplete(node app.WorkflowNode, state *app.WorkflowNodeState) {
	state.Stage = node.Gather.Round.Stage
	state.CurrentScope = node.Gather.Round.Scope
	state.ScopeRevision++
	state.LastDirectory = nil
	state.SelectedEntries = nil
	if state.Gather == nil {
		state.Gather = &app.NodeGatherState{}
	}
	state.Gather.Rounds++
}

// recordStructuralGatherVerdict keeps the Profile's typed completion as a
// sufficient verdict, so coverage lines account for every gathering node.
func recordStructuralGatherVerdict(node app.WorkflowNode, state *app.WorkflowNodeState, refs []app.ResourceRef) {
	if node.Gather == nil || gatherPageContinues(node, refs) {
		return
	}
	if state.Gather == nil {
		state.Gather = &app.NodeGatherState{}
	}
	if state.Gather.Verdict == nil {
		state.Gather.Verdict = &app.GatherVerdict{Status: app.GatherSufficient, Reason: app.GatherReasonStructural}
	}
}

// gatherPageContinues reports a cursor page with a next page: the listing,
// and so the round, is not finished.
func gatherPageContinues(node app.WorkflowNode, refs []app.ResourceRef) bool {
	if node.Repeat == nil || node.Repeat.Source != app.NodeRepeatResultCursor {
		return false
	}
	_, _, ok := workflowIterationNextCursor(*node.Repeat, refs)
	return ok
}

// restartGatherListing starts a cursor-paged round node's next listing from
// its first page; the earlier listing stays in the observations.
func restartGatherListing(workflow *app.WorkflowState, node app.WorkflowNode, state *app.WorkflowNodeState) {
	if node.Repeat == nil || node.Repeat.Source != app.NodeRepeatResultCursor {
		return
	}
	state.Iteration = nil
	state.Attempts = 0
	freezeWorkflowNodeIteration(workflow, node, state)
}

// archiveGatherItem closes the gathering of one repeated item: its verdict
// joins the past verdicts and the next item gathers under fresh caps.
func archiveGatherItem(node app.WorkflowNode, state *app.WorkflowNodeState, item string) {
	if node.Gather == nil || state.Gather == nil || node.Repeat != nil && node.Repeat.Source == app.NodeRepeatResultCursor {
		// Cursor pages are one listing, gathered and judged as a whole.
		return
	}
	if state.Gather.Verdict != nil {
		state.Gather.Past = append(state.Gather.Past, app.GatherItemVerdict{Item: item, Calls: gatherNodeCalls(*state), Verdict: *state.Gather.Verdict})
	}
	state.Gather.Calls = nil
	state.Gather.Duplicates = 0
	state.Gather.Evidence = nil
	state.Gather.Verdict = nil
	state.Gather.Rounds = 0
}

// completeGatherNode applies a verdict to the active gathering node.
// Unavailable with no evidence blocks; every other verdict completes the
// node and keeps the verdict for the closing statement.
func completeGatherNode(run *app.AgentRun, nodeID app.WorkflowNodeID, verdict app.GatherVerdict) error {
	if run.Workflow == nil || workflowPlanDigest(run.Workflow.Plan) != run.Workflow.PlanDigest {
		return errors.New("persisted workflow plan digest mismatch")
	}
	node, ok := workflowPlanNode(run.Workflow.Plan, nodeID)
	if !ok || node.Gather == nil {
		return errors.New("gather verdict does not belong to a gathering node")
	}
	state, ok := run.Workflow.Nodes[nodeID]
	if !ok || state.Status != app.WorkflowNodeActive {
		return errors.New("gather verdict does not belong to an active node")
	}
	if verdict.Status != app.GatherUnavailable && !gatherFloorMet(node, state) {
		// The schema already forbids this; a verdict above an unmet floor is
		// never accepted.
		verdict.Status = app.GatherUnavailable
	}
	if state.Gather == nil {
		state.Gather = &app.NodeGatherState{}
	}
	state.Gather.Verdict = &verdict
	if node.Repeat != nil && state.Iteration != nil {
		// A repeated node judges each item; the verdict ends the item, not
		// the node. An item without evidence fails without a retry.
		status, reason := app.AssessmentComplete, "gather_"+string(verdict.Status)
		if verdict.Status == app.GatherUnavailable && !gatherFloorMet(node, state) {
			status = app.AssessmentBlocked
			if item, ok := currentWorkflowIterationItem(state); ok {
				state.Iteration.Items[state.Iteration.Current].Attempts = max(item.Attempts, workflowRepeatMaxRetries(*node.Repeat))
			}
		}
		_, err := advanceWorkflowNodeIteration(run, node, state, app.NodeAssessment{NodeID: nodeID, Status: status, ReasonCode: reason})
		return err
	}
	if verdict.Status == app.GatherUnavailable && !gatherFloorMet(node, state) {
		state.Status = app.WorkflowNodeBlocked
		run.Workflow.Nodes[nodeID] = state
		run.Workflow.Status = app.WorkflowStatusBlocked
		return nil
	}
	if verdict.Reason == app.GatherReasonExhausted && node.Gather.OnExhausted == app.GatherExhaustedBlock {
		state.Status = app.WorkflowNodeBlocked
		run.Workflow.Nodes[nodeID] = state
		run.Workflow.Status = app.WorkflowStatusBlocked
		return nil
	}
	state.Status = app.WorkflowNodeSucceeded
	run.Workflow.Nodes[nodeID] = state
	run.Workflow.ActiveNodeIDs = removeWorkflowNodeID(run.Workflow.ActiveNodeIDs, nodeID)
	activateReadyWorkflowNodes(run.Workflow)
	if allWorkflowNodesSucceeded(run.Workflow) {
		run.Workflow.Status = app.WorkflowStatusSucceeded
	} else if len(run.Workflow.ActiveNodeIDs) == 0 {
		run.Workflow.Status = app.WorkflowStatusBlocked
		return errors.New("workflow has pending nodes whose dependencies cannot be satisfied")
	}
	return nil
}

func gatherExhaustedVerdict() app.GatherVerdict {
	return app.GatherVerdict{Status: app.GatherPartial, Reason: app.GatherReasonExhausted}
}

// gatherFingerprint identifies a call by its tool and normalized arguments.
func gatherFingerprint(tool string, args map[string]any) string {
	normalized := make(map[string]any, len(args))
	for key, value := range args {
		if gatherFingerprintIgnoredArguments[key] {
			continue
		}
		if text, ok := value.(string); ok {
			value = strings.TrimSpace(text)
		}
		normalized[key] = value
	}
	raw, _ := json.Marshal(normalized)
	sum := sha256.Sum256(append([]byte(tool+"\x00"), raw...))
	return hex.EncodeToString(sum[:16])
}

// gatherDedupEligible is a read that returns the same result for the same
// arguments within one generation.
func gatherDedupEligible(definition app.ToolDefinition) bool {
	return definition.Idempotent && definition.Risk == app.RiskRead && !definition.Volatile
}

// gatherLedgerDuplicate finds an earlier entry the call would repeat: a
// completed call in the same generation, or a failed one already retried.
func gatherLedgerDuplicate(ledger *app.GatherLedger, fingerprint string) (app.GatherEntry, bool) {
	if ledger == nil {
		return app.GatherEntry{}, false
	}
	failed := 0
	var lastFailed app.GatherEntry
	for _, entry := range ledger.Entries {
		if entry.Fingerprint != fingerprint || entry.Generation != ledger.Generation {
			continue
		}
		if entry.Status == app.ToolCallStatusCompleted {
			return entry, true
		}
		if entry.Status.Failed() {
			failed++
			lastFailed = entry
		}
	}
	if failed > gatherMaxFailedRetries {
		return lastFailed, true
	}
	return app.GatherEntry{}, false
}

// recordGatherLedger appends executed calls to the run ledger and counts
// them against their gathering node. A non-read call advances the
// generation, so later reads are no longer duplicates of earlier ones.
//
// Only calls the loop chose count against the caps; a Profile's direct
// calls, such as continuation reads inside a round, are recorded but not
// counted.
func recordGatherLedger(state *app.WorkflowState, calls []app.ToolCall, definitions func(string) (app.ToolDefinition, bool), count bool) bool {
	if state == nil || (state.Ledger == nil && !workflowPlanGathers(state.Plan)) {
		return false
	}
	if state.Ledger == nil {
		state.Ledger = &app.GatherLedger{}
	}
	changed := false
	for _, call := range calls {
		if call.Status == app.ToolCallStatusApprovalPending || call.Status == "" || gatherLedgerHasCall(state.Ledger, call.ID) {
			continue
		}
		definition, ok := definitions(call.Tool)
		if !ok {
			continue
		}
		state.Ledger.Entries = append(state.Ledger.Entries, app.GatherEntry{
			Fingerprint: gatherFingerprint(call.Tool, call.Arguments), Tool: call.Tool, CallID: call.ID,
			NodeID: call.WorkflowNodeID, Status: call.Status, ResultDigest: gatherResultDigest(call),
			Generation: state.Ledger.Generation,
		})
		changed = true
		if definition.Risk != app.RiskRead {
			state.Ledger.Generation++
		}
		node, ok := workflowPlanNode(state.Plan, call.WorkflowNodeID)
		if !ok || node.Gather == nil || node.Gather.Judge != app.GatherJudgeModel || !containsString(node.Gather.Capabilities, call.Capability) {
			// Only a model-judged node has caps to count against.
			continue
		}
		if !count || !call.Status.Failed() && call.Status != app.ToolCallStatusCompleted {
			continue
		}
		nodeState := state.Nodes[call.WorkflowNodeID]
		if nodeState.Gather == nil {
			nodeState.Gather = &app.NodeGatherState{}
		}
		if nodeState.Gather.Calls == nil {
			nodeState.Gather.Calls = map[string]int{}
		}
		nodeState.Gather.Calls[call.Capability]++
		state.Nodes[call.WorkflowNodeID] = nodeState
	}
	return changed
}

func gatherLedgerHasCall(ledger *app.GatherLedger, callID string) bool {
	for _, entry := range ledger.Entries {
		if entry.CallID == callID {
			return true
		}
	}
	return false
}

func gatherResultDigest(call app.ToolCall) string {
	if call.Result == nil {
		return ""
	}
	raw, err := json.Marshal(call.Result)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:8])
}

func gatherDuplicateObservation(tool string, original app.GatherEntry) string {
	return fmt.Sprintf("duplicate_call: tool=%s original_tool_call_id=%s. The same call already ran with these arguments; its result is above, and observation.read with that tool_call_id returns the full content. It was not run again. Choose a different call, or return final.", tool, original.CallID)
}

// normalizeGatherMissing trims and bounds the judge's missing list.
func normalizeGatherMissing(items []string) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, item := range items {
		item = strings.Join(strings.Fields(item), " ")
		if item == "" || seen[item] {
			continue
		}
		if utf8.RuneCountInString(item) > gatherMaxMissingRunes {
			item = string([]rune(item)[:gatherMaxMissingRunes])
		}
		seen[item] = true
		out = append(out, item)
		if len(out) == gatherMaxMissingItems {
			break
		}
	}
	return out
}

// workflowGatherEvidence is Runtime's account of every gathering node's
// verdict. Final synthesis receives it so the answer states what was not
// obtained. When every verdict is sufficient there is nothing to state, and
// the synthesis prompt stays as it was without the loop.
func workflowGatherEvidence(state *app.WorkflowState) string {
	if state == nil {
		return ""
	}
	lines := []string{}
	incomplete := false
	for _, node := range state.Plan.Nodes {
		for _, entry := range workflowGatherVerdicts(node, state.Nodes[node.ID]) {
			verdict := entry.Verdict
			line := fmt.Sprintf("runtime_coverage node=%s gather_status=%s gather_reason=%s calls=%d", node.ID, verdict.Status, verdict.Reason, entry.Calls)
			if entry.Item != "" {
				line = fmt.Sprintf("runtime_coverage node=%s item=%s gather_status=%s gather_reason=%s calls=%d", node.ID, entry.Item, verdict.Status, verdict.Reason, entry.Calls)
			}
			if len(verdict.Missing) > 0 {
				line += " missing=" + strings.Join(verdict.Missing, " | ")
			}
			lines = append(lines, line)
			incomplete = incomplete || verdict.Status != app.GatherSufficient
		}
	}
	if !incomplete {
		return ""
	}
	return strings.Join(lines, "\n")
}

// workflowGatherVerdicts lists a node's verdicts: those of earlier repeated
// items, then the current one.
func workflowGatherVerdicts(node app.WorkflowNode, nodeState app.WorkflowNodeState) []app.GatherItemVerdict {
	if node.Gather == nil || nodeState.Gather == nil {
		return nil
	}
	out := append([]app.GatherItemVerdict(nil), nodeState.Gather.Past...)
	if verdict := nodeState.Gather.Verdict; verdict != nil {
		out = append(out, app.GatherItemVerdict{Calls: gatherNodeCalls(nodeState), Verdict: *verdict})
	}
	return out
}

// appendWorkflowGatherGap closes a rendered answer with the gap statement
// once.
func appendWorkflowGatherGap(summary, gap string) string {
	gap = strings.TrimSpace(gap)
	if gap == "" || strings.Contains(summary, gap) {
		return summary
	}
	return strings.TrimSpace(strings.TrimSpace(summary) + "\n\n" + gap)
}

// workflowGatherGapStatement is the fixed closing sentence for a Profile
// finalized by a typed adapter. A sufficient verdict adds nothing.
func workflowGatherGapStatement(state *app.WorkflowState, chinese bool) string {
	if state == nil {
		return ""
	}
	missing := []string{}
	incomplete, limited := false, false
	for _, node := range state.Plan.Nodes {
		for _, entry := range workflowGatherVerdicts(node, state.Nodes[node.ID]) {
			verdict := entry.Verdict
			if verdict.Status == app.GatherSufficient {
				continue
			}
			incomplete = true
			missing = append(missing, verdict.Missing...)
			limited = limited || verdict.Reason == app.GatherReasonExhausted || verdict.Reason == app.GatherReasonDuplicates
		}
	}
	if !incomplete {
		return ""
	}
	missing = normalizeGatherMissing(missing)
	if chinese {
		text := "以上结果不完整"
		if limited {
			text += "：已达到本次取证上限"
		}
		if len(missing) > 0 {
			text += "；未获取：" + strings.Join(missing, "、")
		}
		return text + "。"
	}
	text := "This result is incomplete"
	if limited {
		text += ": the gathering limit for this run was reached"
	}
	if len(missing) > 0 {
		text += "; not obtained: " + strings.Join(missing, ", ")
	}
	return text + "."
}
