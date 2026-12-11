package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

// Iteration nodes run one frozen node once per item. The items come from
// grounded route targets or from cursors in persisted tool results, never
// from model text. Coverage lives in WorkflowNodeState so a resumed run
// continues with the unfinished items only.

const (
	maxWorkflowRepeatItems   = 32
	maxWorkflowRepeatRetries = 2
	workflowIterationRefKind = "iteration_item"
)

// freezeWorkflowNodeIteration fixes the item list when a repeat node becomes
// active. It never replaces a list that is already frozen.
func freezeWorkflowNodeIteration(state *app.WorkflowState, node app.WorkflowNode, nodeState *app.WorkflowNodeState) {
	if node.Repeat == nil || nodeState.Iteration != nil {
		return
	}
	values := []string{}
	switch node.Repeat.Source {
	case app.NodeRepeatRouteTargets:
		values = uniqueWorkflowArgumentValues(state.Route.Slots.TargetRefs)
		if len(values) == 0 {
			values = uniqueWorkflowArgumentValues([]string{state.Route.Slots.TargetRef})
		}
	case app.NodeRepeatResultCursor:
		// The first page has no cursor.
		values = []string{""}
	}
	limit := workflowRepeatMaxItems(*node.Repeat)
	if len(values) > limit {
		values = values[:limit]
	}
	multi := len(state.Route.Slots.TargetRefs) > 1
	items := make([]app.IterationItem, 0, len(values))
	for index, value := range values {
		item := app.IterationItem{Value: value, Status: app.IterationItemPending}
		for _, key := range node.Repeat.ItemFacts {
			fact := state.Route.Facts[key]
			if multi {
				fact = state.Route.Facts[workflowprofile.GroundedTargetFactKey(index, key)]
			}
			if strings.TrimSpace(fact) != "" {
				if item.Facts == nil {
					item.Facts = map[string]string{}
				}
				item.Facts[key] = fact
			}
		}
		items = append(items, item)
	}
	nodeState.Iteration = &app.NodeIterationState{Items: items, Current: 0, ItemsDigest: workflowIterationItemsDigest(items)}
	if len(items) > 0 {
		nodeState.CurrentScope = workflowIterationItemScope(node, items[0])
	}
}

// workflowIterationItemScope is the node's initial scope with the item's own
// qualifiers, such as the format of the file being read.
func workflowIterationItemScope(node app.WorkflowNode, item app.IterationItem) app.CapabilityScope {
	scope := node.InitialScope
	if node.Repeat == nil || len(node.Repeat.ScopeQualifiers) == 0 {
		return scope
	}
	requirements := make([]app.CapabilityRequirement, len(scope.Requirements))
	for index, requirement := range scope.Requirements {
		qualifiers := map[string]string{}
		for key, value := range requirement.Qualifiers {
			qualifiers[key] = value
		}
		for qualifier, fact := range node.Repeat.ScopeQualifiers {
			if _, present := qualifiers[qualifier]; present && strings.TrimSpace(item.Facts[fact]) != "" {
				qualifiers[qualifier] = item.Facts[fact]
			}
		}
		requirement.Qualifiers = qualifiers
		requirements[index] = requirement
	}
	scope.Requirements = requirements
	return scope
}

func workflowRepeatMaxItems(repeat app.NodeRepeat) int {
	if repeat.MaxItems <= 0 || repeat.MaxItems > maxWorkflowRepeatItems {
		return maxWorkflowRepeatItems
	}
	return repeat.MaxItems
}

func workflowRepeatMaxRetries(repeat app.NodeRepeat) int {
	if repeat.MaxItemRetries < 0 {
		return 0
	}
	if repeat.MaxItemRetries > maxWorkflowRepeatRetries {
		return maxWorkflowRepeatRetries
	}
	return repeat.MaxItemRetries
}

func workflowIterationItemsDigest(items []app.IterationItem) string {
	values := make([]string, 0, len(items))
	for _, item := range items {
		values = append(values, item.Value)
	}
	payload, _ := json.Marshal(values)
	sum := sha256.Sum256(payload)
	return "items_" + hex.EncodeToString(sum[:])
}

func currentWorkflowIterationItem(nodeState app.WorkflowNodeState) (app.IterationItem, bool) {
	it := nodeState.Iteration
	if it == nil || it.Current < 0 || it.Current >= len(it.Items) || it.Items[it.Current].Status != app.IterationItemPending {
		return app.IterationItem{}, false
	}
	return it.Items[it.Current], true
}

// workflowIterationBinding reports whether binding carries the repeat item and,
// if so, the only value the current item allows. Every capability of the node
// that takes the item argument is bound to the current item.
func workflowIterationBinding(binding app.ArgumentBinding, node app.WorkflowNode, nodeState app.WorkflowNodeState) ([]string, bool) {
	if node.Repeat == nil || nodeState.Iteration == nil || binding.Argument != node.Repeat.Argument {
		return nil, false
	}
	item, ok := currentWorkflowIterationItem(nodeState)
	if !ok || strings.TrimSpace(item.Value) == "" {
		return nil, true
	}
	return []string{item.Value}, true
}

// recordWorkflowIterationCall attributes a tool call to the current item.
func recordWorkflowIterationCall(nodeState *app.WorkflowNodeState, toolCallID string) {
	it := nodeState.Iteration
	if it == nil || it.Current < 0 || it.Current >= len(it.Items) || strings.TrimSpace(toolCallID) == "" {
		return
	}
	it.Items[it.Current].ToolCallIDs = workflowprofile.AppendUniqueString(it.Items[it.Current].ToolCallIDs, toolCallID)
}

// advanceWorkflowNodeIteration settles the current item after a terminal
// assessment and either restarts the node for the next pending item or
// finishes the node from the recorded coverage.
func advanceWorkflowNodeIteration(run *app.AgentRun, node app.WorkflowNode, state app.WorkflowNodeState, assessment app.NodeAssessment) (bool, error) {
	it := state.Iteration
	if it.Current < 0 || it.Current >= len(it.Items) {
		return false, fmt.Errorf("workflow iteration has no current item")
	}
	item := &it.Items[it.Current]
	item.Attempts++
	archiveGatherItem(node, &state, item.Value)
	listChanged := false
	if assessment.Status == app.AssessmentComplete {
		item.Status = app.IterationItemSucceeded
		item.ReasonCode = assessment.ReasonCode
		item.Refs = append([]app.ResourceRef(nil), state.OutcomeRefs...)
		addWorkflowIterationAggregates(it, *node.Repeat, item.Refs)
		if node.Repeat.Source == app.NodeRepeatResultCursor {
			if next, fixed, ok := workflowIterationNextCursor(*node.Repeat, item.Refs); ok && !workflowIterationHasValue(it.Items, next) {
				if len(it.Items) < workflowRepeatMaxItems(*node.Repeat) {
					it.Items = append(it.Items, app.IterationItem{Value: next, Status: app.IterationItemPending})
					it.FixedArguments = fixed
					listChanged = true
				} else {
					item.ReasonCode = "iteration_item_limit_reached"
				}
			}
		}
	} else if item.Attempts > workflowRepeatMaxRetries(*node.Repeat) {
		item.Status = app.IterationItemFailed
		item.ReasonCode = assessment.ReasonCode
		item.Refs = append([]app.ResourceRef(nil), state.OutcomeRefs...)
	}
	if listChanged {
		// A changed list is a new boundary: the earlier approval no longer
		// covers it.
		it.ItemsDigest = workflowIterationItemsDigest(it.Items)
		it.Approval = nil
	}
	next := -1
	if item.Status == app.IterationItemPending {
		next = it.Current
	} else {
		for index := range it.Items {
			if it.Items[index].Status == app.IterationItemPending {
				next = index
				break
			}
		}
	}
	if next >= 0 {
		it.Current = next
		state.Status = app.WorkflowNodeActive
		state.Stage = node.InitialStage
		state.CurrentScope = workflowIterationItemScope(node, it.Items[next])
		state.ScopeRevision++
		state.Attempts = 0
		state.TransitionActivations = map[app.TransitionID]int{}
		state.LastDirectory = nil
		state.SelectedEntries = nil
		state.OutcomeRefs = nil
		run.Workflow.Nodes[node.ID] = state
		return true, nil
	}
	// Coverage is complete: every item is terminal.
	it.Current = len(it.Items)
	succeeded := 0
	refs := []app.ResourceRef{}
	for _, entry := range it.Items {
		if entry.Status == app.IterationItemSucceeded {
			succeeded++
		}
		refs = appendUniqueResourceRefs(refs, entry.Refs...)
	}
	state.OutcomeRefs = appendUniqueResourceRefs(refs, workflowIterationCoverageRef(it))
	if succeeded == 0 {
		state.Status = app.WorkflowNodeBlocked
		run.Workflow.Nodes[node.ID] = state
		run.Workflow.Status = app.WorkflowStatusBlocked
		return false, nil
	}
	state.Status = app.WorkflowNodeSucceeded
	run.Workflow.Nodes[node.ID] = state
	run.Workflow.ActiveNodeIDs = removeWorkflowNodeID(run.Workflow.ActiveNodeIDs, node.ID)
	activated := activateReadyWorkflowNodes(run.Workflow)
	if allWorkflowNodesSucceeded(run.Workflow) {
		run.Workflow.Status = app.WorkflowStatusSucceeded
	} else if len(run.Workflow.ActiveNodeIDs) == 0 {
		run.Workflow.Status = app.WorkflowStatusBlocked
		return false, fmt.Errorf("workflow has pending nodes whose dependencies cannot be satisfied")
	}
	return activated, nil
}

func workflowIterationHasValue(items []app.IterationItem, value string) bool {
	for _, item := range items {
		if item.Value == value {
			return true
		}
	}
	return false
}

// workflowIterationNextCursor reads the next cursor from the item's persisted
// refs. The cursor ref also carries the arguments of the page it continues.
func workflowIterationNextCursor(repeat app.NodeRepeat, refs []app.ResourceRef) (string, map[string]any, bool) {
	kind := repeat.CursorRefKind
	if kind == "" {
		kind = workflowprofile.PageCursorRefKind
	}
	for _, ref := range refs {
		if ref.Kind != kind || strings.TrimSpace(ref.Ref) == "" {
			continue
		}
		fixed := map[string]any{}
		for key, value := range ref.Attributes {
			if key == repeat.Argument {
				continue
			}
			fixed[key] = value
		}
		return strings.TrimSpace(ref.Ref), fixed, true
	}
	return "", nil, false
}

func addWorkflowIterationAggregates(it *app.NodeIterationState, repeat app.NodeRepeat, refs []app.ResourceRef) {
	for _, aggregate := range repeat.Aggregates {
		if it.Aggregates == nil {
			it.Aggregates = map[string]float64{}
		}
		if _, seen := it.Aggregates[aggregate.Name]; !seen {
			it.Aggregates[aggregate.Name] = 0
		}
		for _, ref := range refs {
			if ref.Kind != aggregate.RefKind {
				continue
			}
			switch aggregate.Op {
			case app.NodeRepeatAggregateCount:
				it.Aggregates[aggregate.Name]++
			case app.NodeRepeatAggregateSum:
				if value, err := strconv.ParseFloat(strings.TrimSpace(ref.Attributes[aggregate.Attribute]), 64); err == nil {
					it.Aggregates[aggregate.Name] += value
				}
			}
		}
	}
}

func workflowIterationCoverageRef(it *app.NodeIterationState) app.ResourceRef {
	succeeded, failed := 0, 0
	for _, item := range it.Items {
		switch item.Status {
		case app.IterationItemSucceeded:
			succeeded++
		case app.IterationItemFailed:
			failed++
		}
	}
	attributes := map[string]string{
		"items": strconv.Itoa(len(it.Items)), "succeeded": strconv.Itoa(succeeded), "failed": strconv.Itoa(failed),
	}
	for name, value := range it.Aggregates {
		attributes["aggregate."+name] = strconv.FormatFloat(value, 'f', -1, 64)
	}
	return app.ResourceRef{Kind: "iteration_coverage", Ref: it.ItemsDigest, Provenance: "runtime", Attributes: attributes}
}

// workflowIterationDirectArguments returns the arguments of a later cursor
// page. The runtime runs those pages itself with the first page's arguments
// and the persisted cursor; the model does not copy either.
func workflowIterationDirectArguments(state *app.WorkflowState) (map[string]any, bool) {
	if state == nil || len(state.ActiveNodeIDs) != 1 {
		return nil, false
	}
	nodeID := state.ActiveNodeIDs[0]
	node, ok := workflowprofile.PlanNode(state.Plan, nodeID)
	if !ok || node.Repeat == nil || node.Repeat.Source != app.NodeRepeatResultCursor {
		return nil, false
	}
	nodeState := state.Nodes[nodeID]
	item, ok := currentWorkflowIterationItem(nodeState)
	if !ok || item.Value == "" || nodeState.Stage != node.InitialStage {
		return nil, false
	}
	args := map[string]any{}
	for key, value := range nodeState.Iteration.FixedArguments {
		args[key] = value
	}
	args[node.Repeat.Argument] = item.Value
	return args, true
}

// workflowIterationTools keeps only the repeated capability's tool for a
// runtime-driven page: support tools such as observation.read become visible
// once observations exist, but a direct stage invokes exactly one tool.
func workflowIterationTools(state *app.WorkflowState, visible []app.ToolDefinition) []app.ToolDefinition {
	if state == nil || len(state.ActiveNodeIDs) != 1 {
		return visible
	}
	node, ok := workflowprofile.PlanNode(state.Plan, state.ActiveNodeIDs[0])
	if !ok || node.Repeat == nil {
		return visible
	}
	tools := make([]app.ToolDefinition, 0, 1)
	for _, definition := range visible {
		if toolDefinitionHasCapability(definition, node.Repeat.Capability) {
			tools = append(tools, definition)
		}
	}
	return tools
}

// workflowIterationEvidence is the runtime's own account of coverage and
// aggregates. Final synthesis receives it as evidence so counts and sums are
// never recomputed by the model.
func workflowIterationEvidence(state *app.WorkflowState) string {
	if state == nil {
		return ""
	}
	lines := []string{}
	for _, node := range state.Plan.Nodes {
		nodeState := state.Nodes[node.ID]
		it := nodeState.Iteration
		if node.Repeat == nil || it == nil {
			continue
		}
		succeeded, failed, pending := 0, 0, 0
		failedValues := []string{}
		for _, item := range it.Items {
			switch item.Status {
			case app.IterationItemSucceeded:
				succeeded++
			case app.IterationItemFailed:
				failed++
				if item.Value != "" {
					failedValues = append(failedValues, item.Value)
				}
			default:
				pending++
			}
		}
		unit := "items"
		if node.Repeat.Source == app.NodeRepeatResultCursor {
			unit = "pages"
		}
		line := fmt.Sprintf("runtime_coverage node=%s %s_total=%d succeeded=%d failed=%d pending=%d", node.ID, unit, len(it.Items), succeeded, failed, pending)
		if len(failedValues) > 0 {
			line += " failed_items=" + strings.Join(failedValues, " | ")
		}
		names := make([]string, 0, len(it.Aggregates))
		for name := range it.Aggregates {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			line += fmt.Sprintf(" %s=%s", name, strconv.FormatFloat(it.Aggregates[name], 'f', -1, 64))
		}
		for _, item := range it.Items {
			if item.Status == app.IterationItemSucceeded && item.ReasonCode == "iteration_item_limit_reached" {
				line += " truncated_at_max_items=true"
				break
			}
		}
		lines = append(lines, line)
	}
	if len(lines) == 0 {
		return ""
	}
	return "workflow_iteration_evidence (computed by the runtime; use these counts verbatim):\n" + strings.Join(lines, "\n")
}

// workflowIterationApprovalSummary lists every frozen item so one approval
// covers the whole list.
func workflowIterationApprovalSummary(state *app.WorkflowState, nodeID app.WorkflowNodeID) string {
	if state == nil {
		return ""
	}
	nodeState := state.Nodes[nodeID]
	if nodeState.Iteration == nil || len(nodeState.Iteration.Items) < 2 {
		return ""
	}
	values := make([]string, 0, len(nodeState.Iteration.Items))
	for _, item := range nodeState.Iteration.Items {
		if item.Status == app.IterationItemPending && strings.TrimSpace(item.Value) != "" {
			values = append(values, item.Value)
		}
	}
	if len(values) < 2 {
		return ""
	}
	return fmt.Sprintf("此确认覆盖以下 %d 项，依次执行：%s。", len(values), strings.Join(values, "；"))
}

// workflowIterationApprovalCovers reports whether an approved whole-list
// approval of this node already covers a call to tool for the current list.
func workflowIterationApprovalCovers(state *app.WorkflowState, nodeID app.WorkflowNodeID, tool string, approved func(string) bool) bool {
	if state == nil {
		return false
	}
	nodeState, ok := state.Nodes[nodeID]
	if !ok || nodeState.Iteration == nil || nodeState.Iteration.Approval == nil {
		return false
	}
	grant := nodeState.Iteration.Approval
	return grant.Tool == tool && grant.ItemsDigest == nodeState.Iteration.ItemsDigest && approved(grant.ApprovalID)
}

// workflowStageLimitForState sizes the stage loop. A repeat node needs its
// per-item stages once per item and retry.
func workflowStageLimitForState(state *app.WorkflowState) int {
	if state == nil {
		return 1
	}
	plan := state.Plan
	limit := 0
	hasRepeat := false
	for _, node := range plan.Nodes {
		perItem := node.MaxAttempts
		for _, transition := range node.Transitions {
			perItem += transition.MaxActivations
		}
		if node.Gather != nil && node.Gather.Judge == app.GatherJudgeModel {
			perItem += gatherJudgeSteps
		}
		if node.Repeat != nil {
			hasRepeat = true
			perItem *= workflowRepeatMaxItems(*node.Repeat) * (1 + workflowRepeatMaxRetries(*node.Repeat))
		}
		limit += perItem
	}
	maximum := 32
	if plan.Budget != nil && plan.Budget.MaxStages > 0 {
		maximum = plan.Budget.MaxStages
	} else if hasRepeat {
		maximum = 4 * maxWorkflowRepeatItems
	}
	if limit <= 0 {
		return 1
	}
	if limit > maximum {
		return maximum
	}
	return limit
}

func (r Runtime) workflowIterationApprovalListSummary(ctx context.Context, runID string, plan toolPlan) string {
	if plan.WorkflowID == "" || r.store == nil {
		return ""
	}
	run, ok, err := r.store.GetRun(ctx, runID)
	if err != nil || !ok || run.Workflow == nil {
		return ""
	}
	node, ok := workflowprofile.PlanNode(run.Workflow.Plan, plan.WorkflowNodeID)
	if !ok || node.Repeat == nil || node.Repeat.Capability != plan.Capability {
		return ""
	}
	return workflowIterationApprovalSummary(run.Workflow, plan.WorkflowNodeID)
}

// recordWorkflowIterationApproval binds a new approval of a repeat node's
// item capability to the frozen list it was shown with.
func (r Runtime) recordWorkflowIterationApproval(ctx context.Context, runID string, plan toolPlan, approval app.Approval) error {
	if plan.WorkflowID == "" || r.store == nil {
		return nil
	}
	run, ok, err := r.store.GetRun(ctx, runID)
	if err != nil || !ok || run.Workflow == nil {
		return err
	}
	node, ok := workflowprofile.PlanNode(run.Workflow.Plan, plan.WorkflowNodeID)
	if !ok || node.Repeat == nil || node.Repeat.Capability != plan.Capability {
		return nil
	}
	nodeState := run.Workflow.Nodes[plan.WorkflowNodeID]
	if nodeState.Iteration == nil {
		return nil
	}
	nodeState.Iteration.Approval = &app.IterationApproval{ApprovalID: approval.ID, Tool: plan.Name, ItemsDigest: nodeState.Iteration.ItemsDigest}
	run.Workflow.Nodes[plan.WorkflowNodeID] = nodeState
	_, err = r.saveRun(ctx, run)
	return err
}

func (r Runtime) workflowIterationApprovalGranted(ctx context.Context, sessionID, runID string, plan toolPlan) bool {
	if plan.WorkflowID == "" || r.store == nil {
		return false
	}
	run, ok, err := r.store.GetRun(ctx, runID)
	if err != nil || !ok || run.Workflow == nil {
		return false
	}
	node, ok := workflowprofile.PlanNode(run.Workflow.Plan, plan.WorkflowNodeID)
	if !ok || node.Repeat == nil || node.Repeat.Capability != plan.Capability {
		return false
	}
	covered := workflowIterationApprovalCovers(run.Workflow, plan.WorkflowNodeID, plan.Name, func(id string) bool {
		approval, found, err := r.store.GetApproval(ctx, id)
		return err == nil && found && approval.RunID == runID && approval.Status == app.ApprovalStatusApproved
	})
	if covered {
		r.addAudit(ctx, app.AuditEvent{
			SessionID: sessionID, RunID: runID, Actor: "runtime", Type: "workflow.iteration_approval_reused",
			Summary: "A whole-list approval covered the next iteration item",
			Fields:  map[string]any{"tool": plan.Name, "node_id": plan.WorkflowNodeID, "approval_id": run.Workflow.Nodes[plan.WorkflowNodeID].Iteration.Approval.ApprovalID},
		})
	}
	return covered
}

// workflowIterationFailureNotice names the items a succeeded iteration could
// not finish; it is empty when every item succeeded.
func workflowIterationFailureNotice(state *app.WorkflowState, chinese bool) string {
	if state == nil {
		return ""
	}
	failed := []string{}
	for _, node := range state.Plan.Nodes {
		it := state.Nodes[node.ID].Iteration
		if node.Repeat == nil || it == nil {
			continue
		}
		for _, item := range it.Items {
			if item.Status == app.IterationItemFailed && strings.TrimSpace(item.Value) != "" {
				failed = append(failed, item.Value)
			}
		}
	}
	if len(failed) == 0 {
		return ""
	}
	if chinese {
		return "以下项目没有完成：" + strings.Join(failed, "、") + "。其余结果见上。"
	}
	return "These items could not be completed: " + strings.Join(failed, ", ") + ". The other results are shown."
}
