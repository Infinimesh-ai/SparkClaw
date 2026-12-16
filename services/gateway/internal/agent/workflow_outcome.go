package agent

import (
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	toolweather "github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub/weather"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/websearch"
)

type workflowOutcomeAdapter func(app.ToolCall, app.WorkflowNodeID) app.ToolOutcome

var workflowOutcomeAdapters = map[app.ToolOutcomeAdapter]workflowOutcomeAdapter{
	app.OutcomeAdapterGeneric:         adaptGenericWorkflowOutcome,
	app.OutcomeAdapterWebSearch:       adaptWebSearchWorkflowOutcome,
	app.OutcomeAdapterWeatherPayload:  adaptWeatherPayloadWorkflowOutcome,
	app.OutcomeAdapterWeatherCard:     adaptWeatherCardWorkflowOutcome,
	app.OutcomeAdapterWebPage:         adaptWebPageWorkflowOutcome,
	app.OutcomeAdapterWorkspaceSearch: adaptWorkspaceSearchOutcome,
	app.OutcomeAdapterWorkspaceRead:   adaptWorkspaceReadOutcome,
	app.OutcomeAdapterDocumentEdit:    adaptDocumentEditOutcome,
	app.OutcomeAdapterScheduleList:    adaptScheduleListOutcome,
	app.OutcomeAdapterScheduleChange:  adaptScheduleChangeOutcome,
	app.OutcomeAdapterLocalMindTask:   adaptLocalMindTaskOutcome,
}

func adaptWeatherPayloadWorkflowOutcome(call app.ToolCall, nodeID app.WorkflowNodeID) app.ToolOutcome {
	outcome := adaptGenericWorkflowOutcome(call, nodeID)
	output, ok := workflowprofile.AnyMap(call.Result)
	if ok && workflowprofile.ToolCallCompleted(call) && workflowprofile.IntLikeValue(output["schema_version"]) == toolweather.PayloadSchemaVersion &&
		workflowprofile.FirstNonEmptyString(output["request_id"]) != "" &&
		workflowprofile.FirstNonEmptyString(output["location"]) != "" {
		outcome.Signals = []app.OutcomeSignal{app.OutcomeSignalWeatherPayloadAvailable}
		outcome.Refs = []app.ResourceRef{{Kind: "weather_payload", Ref: call.ID, Provenance: call.ID}}
	}
	return outcome
}

func adaptWeatherCardWorkflowOutcome(call app.ToolCall, nodeID app.WorkflowNodeID) app.ToolOutcome {
	outcome := adaptGenericWorkflowOutcome(call, nodeID)
	output, ok := workflowprofile.AnyMap(call.Result)
	if ok && workflowprofile.ToolCallCompleted(call) && strings.TrimSpace(workflowprofile.StringValue(output["media_path"])) != "" {
		outcome.Signals = []app.OutcomeSignal{app.OutcomeSignalWeatherCardAvailable}
	}
	return outcome
}

func adaptWorkflowOutcome(definition app.ToolDefinition, call app.ToolCall) (app.ToolOutcome, error) {
	adapter, ok := workflowOutcomeAdapters[definition.OutcomeAdapter]
	if !ok {
		return app.ToolOutcome{}, errors.New("tool definition has no registered workflow outcome adapter")
	}
	return adapter(call, call.WorkflowNodeID), nil
}

func adaptGenericWorkflowOutcome(call app.ToolCall, nodeID app.WorkflowNodeID) app.ToolOutcome {
	outcome := app.ToolOutcome{
		ID:         "outcome_" + call.ID,
		ToolCallID: call.ID,
		Tool:       call.Tool,
		NodeID:     nodeID,
		Status:     call.Status,
		Retryable:  call.Status == app.ToolCallStatusFailed,
	}
	if call.Status == app.ToolCallStatusFailed && strings.HasPrefix(call.Tool, "browser.") {
		switch app.ToolErrorCode(call.ErrorCode) {
		case app.ToolErrorBrowserDNSResolutionFailed:
			outcome.Signals = []app.OutcomeSignal{app.OutcomeSignalBrowserDNSResolutionFailed}
		case app.ToolErrorBrowserNavigationFailed:
			outcome.Signals = []app.OutcomeSignal{app.OutcomeSignalBrowserNavigationFailed}
		case app.ToolErrorBrowserCommandTimeout:
			outcome.Signals = []app.OutcomeSignal{app.OutcomeSignalBrowserCommandTimeout}
		}
		if len(outcome.Signals) > 0 {
			outcome.Retryable = false
		}
	}
	if output, ok := workflowprofile.AnyMap(call.Result); ok {
		if ref := workflowprofile.FirstNonEmptyString(output["output_path"], output["screenshot_path"], output["path"]); ref != "" {
			outcome.Refs = []app.ResourceRef{{Kind: "path", Ref: ref, Provenance: call.ID}}
		}
	}
	outcome.Refs = append(outcome.Refs, workflowprofile.OwnerFormAnswerRefs(call)...)
	return outcome
}

func adaptLocalMindTaskOutcome(call app.ToolCall, nodeID app.WorkflowNodeID) app.ToolOutcome {
	outcome := adaptGenericWorkflowOutcome(call, nodeID)
	if !workflowprofile.ToolCallCompleted(call) {
		return outcome
	}
	output, ok := workflowprofile.AnyMap(call.Result)
	if !ok {
		return outcome
	}
	taskID := strings.TrimSpace(workflowprofile.StringValue(output["taskId"]))
	stateVersion := strings.TrimSpace(workflowprofile.StringValue(output["stateVersion"]))
	status := strings.ToLower(strings.TrimSpace(workflowprofile.StringValue(output["status"])))
	terminal, terminalOK := output["terminal"].(bool)
	if taskID == "" || taskID == "<nil>" || stateVersion == "" || stateVersion == "<nil>" || status == "" || status == "<nil>" || !terminalOK {
		return outcome
	}
	attributes := map[string]string{
		"state_version": stateVersion,
		"status":        status,
		"terminal":      strconv.FormatBool(terminal),
		"observed_at":   workflowprofile.CompletedToolCallTime(call).UTC().Format(time.RFC3339Nano),
	}
	if call.Tool == "localmind.task.delegate" || call.Tool == "localmind.task.delegate_read" {
		attributes["accepted_at"] = workflowprofile.CompletedToolCallTime(call).UTC().Format(time.RFC3339Nano)
	}
	if _, exists := call.Arguments["wait_ms"]; exists {
		attributes["wait_ms"] = strings.TrimSpace(workflowprofile.StringValue(call.Arguments["wait_ms"]))
	}
	outcome.Refs = []app.ResourceRef{{
		Kind: string(app.TargetKindLocalMindTask), Ref: taskID, Provenance: call.ID, Attributes: attributes,
	}}
	switch {
	case !terminal:
		outcome.Signals = []app.OutcomeSignal{app.OutcomeSignalLocalMindTaskPending}
	case status == "completed":
		outcome.Signals = []app.OutcomeSignal{app.OutcomeSignalLocalMindTaskCompleted}
	case status == "cancelled" || status == "canceled":
		outcome.Signals = []app.OutcomeSignal{app.OutcomeSignalLocalMindTaskCancelled}
	default:
		outcome.Signals = []app.OutcomeSignal{app.OutcomeSignalLocalMindTaskFailed}
	}
	return outcome
}

func adaptScheduleListOutcome(call app.ToolCall, nodeID app.WorkflowNodeID) app.ToolOutcome {
	outcome := adaptGenericWorkflowOutcome(call, nodeID)
	if !workflowprofile.ToolCallCompleted(call) {
		return outcome
	}
	output, _ := workflowprofile.AnyMap(call.Result)
	outcome.Signals = []app.OutcomeSignal{app.OutcomeSignalSchedulesListed}
	for _, raw := range workflowprofile.AnySlice(output["reminders"]) {
		item, ok := workflowprofile.AnyMap(raw)
		if !ok {
			continue
		}
		id := strings.TrimSpace(workflowprofile.StringValue(item["reminder_id"]))
		if id == "" || id == "<nil>" {
			continue
		}
		attributes := map[string]string{}
		for _, key := range []string{"text", "text_summary", "due_time", "timezone", "recurrence", "channel", "status", "updated_at"} {
			value := strings.TrimSpace(workflowprofile.StringValue(item[key]))
			if value != "" && value != "<nil>" {
				attributes[key] = value
			}
		}
		outcome.Refs = append(outcome.Refs, app.ResourceRef{Kind: "schedule", Ref: id, Provenance: call.ID, Attributes: attributes})
	}
	return outcome
}

func adaptScheduleChangeOutcome(call app.ToolCall, nodeID app.WorkflowNodeID) app.ToolOutcome {
	outcome := adaptGenericWorkflowOutcome(call, nodeID)
	if output, ok := workflowprofile.AnyMap(call.Result); ok && workflowprofile.ToolCallCompleted(call) && strings.TrimSpace(workflowprofile.StringValue(output["reminder_id"])) != "" {
		outcome.Signals = []app.OutcomeSignal{app.OutcomeSignalScheduleChanged}
	}
	return outcome
}

func adaptWebSearchWorkflowOutcome(call app.ToolCall, nodeID app.WorkflowNodeID) app.ToolOutcome {
	outcome := adaptGenericWorkflowOutcome(call, nodeID)
	result, err := websearch.DecodeResult(call.Result)
	if err != nil {
		return outcome
	}
	projection := websearch.ProjectInfoEvidence(result, strings.TrimSpace(workflowprofile.StringValue(call.Arguments["query"])), websearch.MaxInfoProjectionBytes)
	if projection.Status == websearch.InfoProjectionFailed {
		return outcome
	}
	refs := infoProjectionResourceRefs(projection, call.ID)
	if websearch.InfoEvidenceProjectionHasEvidence(projection) {
		outcome.Signals = []app.OutcomeSignal{app.OutcomeSignalResultsAvailable}
		if len(refs) > 0 {
			outcome.Signals = append(outcome.Signals, app.OutcomeSignalSourcePageAvailable)
		}
		outcome.Refs = refs
	} else if workflowprofile.ToolCallCompleted(call) && projection.Status == websearch.InfoProjectionNoResults {
		outcome.Signals = []app.OutcomeSignal{app.OutcomeSignalNoResults}
	}
	return outcome
}

func infoProjectionResourceRefs(projection websearch.InfoEvidenceProjection, provenance string) []app.ResourceRef {
	refs := []app.ResourceRef{}
	for _, source := range projection.Sources {
		if !source.Linkable {
			continue
		}
		refs = append(refs, app.ResourceRef{
			Kind: "url", Ref: source.URL, Provenance: provenance,
			Attributes: map[string]string{
				"info_request_id": projection.RequestID,
				"source_id":       source.ID,
				"source_index":    strconv.Itoa(source.Index),
			},
		})
	}
	return refs
}

func adaptWebPageWorkflowOutcome(call app.ToolCall, nodeID app.WorkflowNodeID) app.ToolOutcome {
	outcome := adaptGenericWorkflowOutcome(call, nodeID)
	output, _ := workflowprofile.AnyMap(call.Result)
	if workflowprofile.BoolValue(output["auth_challenge_detected"]) || workflowprofile.BoolValue(output["login_handoff_required"]) {
		outcome.Signals = append(outcome.Signals, app.OutcomeSignalAuthenticationRequired)
	}
	if workflowprofile.BoolValue(output["needs_structure_snapshot"]) {
		outcome.Signals = append(outcome.Signals, app.OutcomeSignalStructureRequired)
	}
	if text := strings.TrimSpace(workflowprofile.StringValue(output["text"])); text != "" && text != "<nil>" {
		outcome.Signals = append(outcome.Signals, app.OutcomeSignalContentAvailable)
	}
	if rawURL := workflowprofile.FirstNonEmptyString(output["final_url"], output["url"]); rawURL != "" {
		outcome.Refs = append(outcome.Refs, app.ResourceRef{Kind: "url", Ref: rawURL, Provenance: call.ID})
	}
	return outcome
}

func adaptWorkspaceSearchOutcome(call app.ToolCall, nodeID app.WorkflowNodeID) app.ToolOutcome {
	outcome := adaptGenericWorkflowOutcome(call, nodeID)
	output, _ := workflowprofile.AnyMap(call.Result)
	if workflowprofile.IntLikeValue(output["count"]) > 0 {
		outcome.Signals = []app.OutcomeSignal{app.OutcomeSignalResultsAvailable}
		for _, raw := range workflowprofile.AnySlice(output["results"]) {
			item, ok := workflowprofile.AnyMap(raw)
			if !ok {
				continue
			}
			if path := strings.TrimSpace(workflowprofile.StringValue(item["path"])); path != "" && path != "<nil>" {
				outcome.Refs = appendUniqueResourceRefs(outcome.Refs, app.ResourceRef{Kind: "path", Ref: path, Provenance: call.ID})
			}
		}
	} else if workflowprofile.ToolCallCompleted(call) {
		outcome.Signals = []app.OutcomeSignal{app.OutcomeSignalNoResults}
	}
	return outcome
}

func adaptWorkspaceReadOutcome(call app.ToolCall, nodeID app.WorkflowNodeID) app.ToolOutcome {
	outcome := adaptGenericWorkflowOutcome(call, nodeID)
	output, ok := workflowprofile.AnyMap(call.Result)
	if ok && workflowprofile.ToolCallCompleted(call) && workflowprofile.BoolValue(output["retrieval_required"]) {
		// An indexed large document returned its outline, not its text.
		path := workflowprofile.FirstNonEmptyString(output["rel_path"], output["path"])
		outcome.Signals = []app.OutcomeSignal{app.OutcomeSignalRetrievalRequired}
		outcome.Refs = []app.ResourceRef{
			{Kind: "path", Ref: path, Provenance: call.ID},
			{Kind: workflowprofile.DocumentOutlineResourceKind, Ref: path, Provenance: call.ID},
		}
		return outcome
	}
	if ok && workflowprofile.ToolCallCompleted(call) {
		coverage := projectDocumentReadCoverage(call, output)
		contentAvailable := !coverage.Applies || coverage.CoverageStatus == "complete" ||
			(coverage.CoverageStatus == "partial" && strings.TrimSpace(workflowprofile.FirstNonEmptyString(output["content"])) != "")
		if contentAvailable {
			outcome.Signals = []app.OutcomeSignal{app.OutcomeSignalContentAvailable}
		}
		if path := workflowprofile.FirstNonEmptyString(output["rel_path"], output["path"]); path != "" {
			outcome.Refs = []app.ResourceRef{{Kind: "path", Ref: path, Provenance: call.ID, Attributes: coverage.Attributes()}}
		}
	}
	return outcome
}

func adaptDocumentEditOutcome(call app.ToolCall, nodeID app.WorkflowNodeID) app.ToolOutcome {
	outcome := adaptGenericWorkflowOutcome(call, nodeID)
	if !workflowprofile.ToolCallCompleted(call) {
		return outcome
	}
	output, _ := workflowprofile.AnyMap(call.Result)
	for _, raw := range workflowprofile.AnySlice(output["outputs"]) {
		if outputPath := strings.TrimSpace(workflowprofile.StringValue(raw)); outputPath != "" && outputPath != "<nil>" {
			outcome.Refs = appendUniqueResourceRefs(outcome.Refs, app.ResourceRef{Kind: "path", Ref: outputPath, Provenance: call.ID})
		}
	}
	if outputPath := strings.TrimSpace(workflowprofile.StringValue(output["output_path"])); outputPath != "" && outputPath != "<nil>" {
		outcome.Refs = appendUniqueResourceRefs(outcome.Refs, app.ResourceRef{Kind: "path", Ref: outputPath, Provenance: call.ID})
	}
	if len(outcome.Refs) > 0 {
		outcome.Signals = []app.OutcomeSignal{app.OutcomeSignalEditCompleted}
	}
	return outcome
}

func applyWorkflowOutcome(run *app.AgentRun, outcome app.ToolOutcome, assessment app.NodeAssessment) (bool, error) {
	if run.Workflow == nil || workflowPlanDigest(run.Workflow.Plan) != run.Workflow.PlanDigest {
		return false, errors.New("persisted workflow plan digest mismatch")
	}
	state, ok := run.Workflow.Nodes[outcome.NodeID]
	if !ok || state.Status != app.WorkflowNodeActive {
		return false, errors.New("tool outcome does not belong to an active workflow node")
	}
	if containsString(state.AppliedOutcomeIDs, outcome.ID) {
		return false, nil
	}
	node, ok := workflowprofile.PlanNode(run.Workflow.Plan, outcome.NodeID)
	if !ok {
		return false, errors.New("active workflow node is missing from frozen plan")
	}
	if state.Attempts >= node.MaxAttempts {
		state.Status = app.WorkflowNodeBlocked
		run.Workflow.Nodes[outcome.NodeID] = state
		run.Workflow.Status = app.WorkflowStatusBlocked
		return false, errors.New("workflow node attempt bound is exhausted")
	}
	state.Attempts++
	state.AppliedOutcomeIDs = append(state.AppliedOutcomeIDs, outcome.ID)
	state.ToolCallIDs = workflowprofile.AppendUniqueString(state.ToolCallIDs, outcome.ToolCallID)
	selectedRefs := outcome.Refs
	if assessment.SelectedRefs != nil {
		selectedRefs = assessment.SelectedRefs
	}
	state.OutcomeRefs = appendUniqueResourceRefs(state.OutcomeRefs, selectedRefs...)
	state.LastAssessment = &assessment
	recordWorkflowIterationCall(&state, outcome.ToolCallID)
	if assessment.Status == app.AssessmentComplete {
		recordStructuralGatherVerdict(node, &state, selectedRefs)
	}
	if node.Repeat != nil && state.Iteration != nil &&
		(assessment.Status == app.AssessmentComplete || assessment.Status == app.AssessmentBlocked) {
		return advanceWorkflowNodeIteration(run, node, state, assessment)
	}
	if assessment.Status == app.AssessmentComplete {
		state.Status = app.WorkflowNodeSucceeded
		run.Workflow.Nodes[outcome.NodeID] = state
		run.Workflow.ActiveNodeIDs = removeWorkflowNodeID(run.Workflow.ActiveNodeIDs, outcome.NodeID)
		activated := activateReadyWorkflowNodes(run.Workflow)
		if allWorkflowNodesSucceeded(run.Workflow) {
			run.Workflow.Status = app.WorkflowStatusSucceeded
		} else if len(run.Workflow.ActiveNodeIDs) == 0 {
			run.Workflow.Status = app.WorkflowStatusBlocked
			return false, errors.New("workflow has pending nodes whose dependencies cannot be satisfied")
		}
		return activated, nil
	}
	if assessment.Status == app.AssessmentBlocked {
		state.Status = app.WorkflowNodeBlocked
		run.Workflow.Nodes[outcome.NodeID] = state
		run.Workflow.Status = app.WorkflowStatusBlocked
		return false, nil
	}
	if node.Gather != nil && assessment.Status == app.AssessmentNeedsMoreEvidence && assessment.ReasonCode == gatherContinueReason {
		applyGatherContinue(&state)
		run.Workflow.Nodes[outcome.NodeID] = state
		return true, nil
	}
	if node.Gather != nil && node.Gather.Round != nil && assessment.Status == app.AssessmentNeedsMoreEvidence && assessment.ReasonCode == gatherRoundCompleteReason {
		applyGatherRoundComplete(node, &state)
		restartGatherListing(run.Workflow, node, &state)
		run.Workflow.Nodes[outcome.NodeID] = state
		return true, nil
	}
	for _, transition := range node.Transitions {
		if !transitionPredicateMatches(transition.On, outcome, assessment) {
			continue
		}
		if transition.MaxActivations <= 0 || state.TransitionActivations[transition.ID] >= transition.MaxActivations {
			continue
		}
		if transition.Replace != nil {
			state.CurrentScope = *transition.Replace
		} else {
			state.CurrentScope.Requirements = appendUniqueRequirements(state.CurrentScope.Requirements, transition.Add...)
		}
		if state.TransitionActivations == nil {
			state.TransitionActivations = make(map[app.TransitionID]int)
		}
		state.TransitionActivations[transition.ID]++
		state.ScopeRevision++
		state.Stage = transition.NextStage
		state.LastDirectory = nil
		state.SelectedEntries = nil
		run.Workflow.Nodes[outcome.NodeID] = state
		return true, nil
	}
	state.Status = app.WorkflowNodeBlocked
	run.Workflow.Nodes[outcome.NodeID] = state
	run.Workflow.Status = app.WorkflowStatusBlocked
	return false, errors.New("no frozen workflow transition matched the node assessment")
}

func activeWorkflowNodeUsesModelAnswer(state *app.WorkflowState) bool {
	if state == nil || len(state.ActiveNodeIDs) != 1 {
		return false
	}
	node, ok := workflowprofile.PlanNode(state.Plan, state.ActiveNodeIDs[0])
	return ok && node.Goal.Completion == app.CompletionModelAnswer
}

func activeWorkflowNodeUsesMessageContent(state *app.WorkflowState) bool {
	if state == nil || len(state.ActiveNodeIDs) != 1 {
		return false
	}
	node, ok := workflowprofile.PlanNode(state.Plan, state.ActiveNodeIDs[0])
	return ok && node.Goal.Completion == app.CompletionMessage
}

func completeActiveNoToolNode(run *app.AgentRun, completion app.CompletionRule) error {
	if run.Workflow == nil || workflowPlanDigest(run.Workflow.Plan) != run.Workflow.PlanDigest {
		return errors.New("persisted workflow plan digest mismatch")
	}
	if len(run.Workflow.ActiveNodeIDs) != 1 {
		return errors.New("no-tool workflow requires one active node")
	}
	nodeID := run.Workflow.ActiveNodeIDs[0]
	node, ok := workflowprofile.PlanNode(run.Workflow.Plan, nodeID)
	if !ok || node.Goal.Completion != completion || (completion != app.CompletionModelAnswer && completion != app.CompletionMessage) {
		return errors.New("active workflow node has the wrong no-tool completion rule")
	}
	state := run.Workflow.Nodes[nodeID]
	if state.Status != app.WorkflowNodeActive || len(state.CurrentScope.Requirements) != 0 {
		return errors.New("no-tool workflow node has an invalid active scope")
	}
	state.Attempts++
	state.Status = app.WorkflowNodeSucceeded
	run.Workflow.Nodes[nodeID] = state
	run.Workflow.ActiveNodeIDs = removeWorkflowNodeID(run.Workflow.ActiveNodeIDs, nodeID)
	activateReadyWorkflowNodes(run.Workflow)
	if allWorkflowNodesSucceeded(run.Workflow) {
		run.Workflow.Status = app.WorkflowStatusSucceeded
		return nil
	}
	return errors.New("model-answer workflow has unsatisfied dependent nodes")
}

func activateReadyWorkflowNodes(state *app.WorkflowState) bool {
	activated := false
	for _, node := range state.Plan.Nodes {
		nodeState := state.Nodes[node.ID]
		if nodeState.Status != app.WorkflowNodePending || !workflowDependenciesSucceeded(state, node.DependsOn) {
			continue
		}
		nodeState.Status = app.WorkflowNodeActive
		freezeWorkflowNodeIteration(state, node, &nodeState)
		state.Nodes[node.ID] = nodeState
		if !containsWorkflowNodeID(state.ActiveNodeIDs, node.ID) {
			state.ActiveNodeIDs = append(state.ActiveNodeIDs, node.ID)
			activated = true
		}
	}
	return activated
}

func workflowDependenciesSucceeded(state *app.WorkflowState, dependencies []app.WorkflowNodeID) bool {
	for _, dependency := range dependencies {
		if state.Nodes[dependency].Status != app.WorkflowNodeSucceeded {
			return false
		}
	}
	return true
}

func allWorkflowNodesSucceeded(state *app.WorkflowState) bool {
	for _, nodeState := range state.Nodes {
		if nodeState.Status != app.WorkflowNodeSucceeded {
			return false
		}
	}
	return len(state.Nodes) > 0
}

func transitionPredicateMatches(predicate app.TransitionPredicate, outcome app.ToolOutcome, assessment app.NodeAssessment) bool {
	if len(predicate.OutcomeSignals) > 0 && !anyOutcomeSignal(predicate.OutcomeSignals, outcome.Signals) && !anyOutcomeSignal(predicate.OutcomeSignals, assessment.Signals) {
		return false
	}
	if len(predicate.Assessments) > 0 {
		matched := false
		for _, status := range predicate.Assessments {
			if assessment.Status == status {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}
	return true
}

func anyOutcomeSignal(wants, values []app.OutcomeSignal) bool {
	for _, want := range wants {
		if workflowprofile.ContainsOutcomeSignal(values, want) {
			return true
		}
	}
	return false
}

func appendUniqueResourceRefs(values []app.ResourceRef, additions ...app.ResourceRef) []app.ResourceRef {
	seen := map[string]bool{}
	for _, value := range values {
		seen[value.Kind+"\x00"+value.Ref+"\x00"+value.Provenance] = true
	}
	for _, addition := range additions {
		key := addition.Kind + "\x00" + addition.Ref + "\x00" + addition.Provenance
		if addition.Ref != "" && !seen[key] {
			values = append(values, addition)
			seen[key] = true
		}
	}
	return values
}

func appendUniqueRequirements(values []app.CapabilityRequirement, additions ...app.CapabilityRequirement) []app.CapabilityRequirement {
	for _, addition := range additions {
		found := false
		for _, value := range values {
			if value.Name == addition.Name && mapsEqual(value.Qualifiers, addition.Qualifiers) {
				found = true
				break
			}
		}
		if !found {
			values = append(values, addition)
		}
	}
	return values
}

func mapsEqual(left, right map[string]string) bool {
	if len(left) != len(right) {
		return false
	}
	for key, value := range left {
		if right[key] != value {
			return false
		}
	}
	return true
}

func removeWorkflowNodeID(values []app.WorkflowNodeID, remove app.WorkflowNodeID) []app.WorkflowNodeID {
	out := make([]app.WorkflowNodeID, 0, len(values))
	for _, value := range values {
		if value != remove {
			out = append(out, value)
		}
	}
	return out
}
