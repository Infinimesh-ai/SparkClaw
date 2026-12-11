package agent

import (
	"strconv"
	"strings"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

func buildWorkflowFinalEvidenceProjection(
	run app.AgentRun,
	calls []app.ToolCall,
	observations []string,
	archivedBytesByCall map[string]int,
	maxEvidenceBytes ...int,
) workflowprofile.FinalEvidenceProjection {
	projection := workflowprofile.FinalEvidenceProjection{
		Coverage: workflowprofile.EvidenceProjectionCoverage{
			Source: workflowprofile.CoverageNotRequired, Target: workflowprofile.CoverageNotRequired,
			Claim: workflowprofile.CoverageBounded, Candidate: workflowprofile.CoverageNotRequired,
			Transition: workflowprofile.CoverageNotRequired, Presentation: workflowprofile.CoverageNotRequired,
			CompleteForConsumer: true,
		},
		RuntimeBindingManifestRef: "workflow_state:" + run.ID + ":finalization",
		DerivedAssertionIDs:       workflowFinalizationDerivedAssertionIDs(run.Workflow),
	}
	remaining := defaultWorkflowFinalEvidenceMaxBytes
	if len(maxEvidenceBytes) > 0 && maxEvidenceBytes[0] > 0 {
		remaining = maxEvidenceBytes[0]
	}
	documentEvidence := false
	remainingDocumentCalls := 0
	remainingDocumentBytes := 0
	if scopedRead.Applies(run.Workflow) {
		for _, call := range calls {
			if output, ok := workflowprofile.AnyMap(call.Result); ok && workflowprofile.ToolCallCompleted(call) && scopedRead.ContentCapability(call.Capability) && workflowprofile.FirstNonEmptyString(output["content"], output["summary"], output["description"], output["text"]) != "" {
				remainingDocumentCalls++
				if run.Workflow.Plan.ProfileRevision >= 7 {
					full, _ := scopedRead.FinalEvidence(run.Workflow, output, workflowprofile.FirstNonEmptyString(output["content"], output["summary"], output["description"], output["text"]), int(^uint(0)>>1))
					remainingDocumentBytes += len(full)
				}
			}
		}
	}
	retrieved := workflowDocumentRetrieval(calls) != ""
	for _, call := range calls {
		if !workflowprofile.ToolCallCompleted(call) || !scopedRead.ContentCapability(call.Capability) {
			continue
		}
		result, ok := workflowprofile.AnyMap(call.Result)
		if !ok {
			continue
		}
		if retrieved && workflowprofile.BoolLikeValue(result["retrieval_required"]) {
			// The outline pointer only routed to retrieval; the passages or
			// section summaries read after it carry their own coverage.
			continue
		}
		text := workflowprofile.FirstNonEmptyString(result["content"], result["summary"], result["description"], result["text"])
		if text == "" {
			continue
		}
		if !documentEvidence {
			projection.Coverage.Source = workflowprofile.CoverageComplete
			projection.Coverage.Claim = workflowprofile.CoverageComplete
			documentEvidence = true
		}
		projection.SourceEventIDs = workflowprofile.AppendUniqueString(projection.SourceEventIDs, workflowprofile.FirstNonEmptyString(call.ObservationRef, call.ID))
		projection.ArchivedBytes += archivedBytesByCall[call.ID]

		format := workflowprofile.FirstNonEmptyString(result["kind"])
		if document, ok := workflowprofile.AnyMap(result["document"]); ok {
			format = workflowprofile.FirstNonEmptyString(document["format"], format)
		}
		sourceComplete := workflowprofile.FileReadComplete(result)
		if scopedRead.Applies(run.Workflow) {
			sourceComplete = scopedRead.ScopeFact(run.Workflow, "scope_status") == "complete"
		}
		callBudget := remaining
		if remainingDocumentCalls > 0 {
			callBudget = remaining / remainingDocumentCalls
			remainingDocumentCalls--
		}
		if remainingDocumentBytes > 0 {
			full, _ := scopedRead.FinalEvidence(run.Workflow, result, text, int(^uint(0)>>1))
			cost := len(full)
			if remainingDocumentBytes <= remaining {
				callBudget = cost
			} else {
				callBudget = int(int64(remaining) * int64(cost) / int64(remainingDocumentBytes))
			}
			remainingDocumentBytes -= cost
		}
		projected := scopedRead.SampledEvidence(text, callBudget)
		modelTruncated := projected != text
		if scopedRead.Applies(run.Workflow) {
			projected, modelTruncated = scopedRead.FinalEvidence(run.Workflow, result, text, callBudget)
		}
		remaining -= len([]byte(projected))
		limitationRequired := !sourceComplete || modelTruncated
		if !sourceComplete {
			projection.Coverage.Source = workflowprofile.CoveragePartial
			projection.Coverage.Omissions = workflowprofile.AppendUniqueString(projection.Coverage.Omissions, "source_read_incomplete")
		}
		if limitationRequired {
			projection.Coverage.Claim = workflowprofile.CoveragePartial
		}
		if modelTruncated {
			projection.Coverage.Omissions = workflowprofile.AppendUniqueString(projection.Coverage.Omissions, "finalizer_content_truncated")
		}

		header := "document_read"
		if format != "" {
			header += " format=" + format
		}
		header += " source_truncated=" + strconv.FormatBool(workflowprofile.BoolLikeValue(result["truncated"]))
		header += " model_evidence_truncated=" + strconv.FormatBool(modelTruncated)
		if modelTruncated {
			if scopedRead.Applies(run.Workflow) {
				header += " model_evidence_projection=bounded_with_omissions"
			} else {
				header += " model_evidence_sampling=evenly_spaced_windows"
			}
		}
		header += " claim_coverage=" + map[bool]string{true: workflowprofile.CoveragePartial, false: workflowprofile.CoverageComplete}[limitationRequired]
		header += " limitation_required=" + strconv.FormatBool(limitationRequired)
		if coverage := projectDocumentReadCoverage(call, result); coverage.Applies {
			if scopedRead.Applies(run.Workflow) {
				header += " per_call_coverage={" + coverage.Manifest() + "}"
			} else {
				header += " " + coverage.Manifest()
			}
		}
		projection.Evidence = append(projection.Evidence, header+"\ncontent:\n"+projected)
	}
	if len(projection.Evidence) > 0 {
		scopedRead.ApplyScope(run, &projection)
		return projection
	}

	projection.Coverage.Source = workflowprofile.CoverageComplete
	for index, observation := range observations {
		observation = strings.TrimSpace(observation)
		if observation == "" {
			continue
		}
		projected := workflowprofile.BoundedUTF8Prefix([]byte(observation), remaining)
		truncated := len([]byte(observation)) > len([]byte(projected))
		if truncated {
			projection.Coverage.Claim = workflowprofile.CoveragePartial
			projection.Coverage.Omissions = workflowprofile.AppendUniqueString(projection.Coverage.Omissions, "finalizer_observation_truncated")
		}
		if projected == "" {
			continue
		}
		projection.Evidence = append(projection.Evidence, projected)
		remaining -= len([]byte(projected))
		if call, ok := workflowCallForFinalObservation(calls, observation, index); ok {
			projection.SourceEventIDs = workflowprofile.AppendUniqueString(projection.SourceEventIDs, workflowprofile.FirstNonEmptyString(call.ObservationRef, call.ID))
			projection.ArchivedBytes += archivedBytesByCall[call.ID]
		}
	}
	if len(projection.Evidence) == 0 {
		projection.Coverage.Source = workflowprofile.CoverageNotRequired
	} else {
		limitationRequired := projection.Coverage.Claim == workflowprofile.CoveragePartial
		projection.Evidence[0] = "finalization_manifest claim_coverage=" + projection.Coverage.Claim +
			" limitation_required=" + strconv.FormatBool(limitationRequired) + "\ncontent:\n" + projection.Evidence[0]
	}
	if display, sourceEventIDs := clientScheduleDisplayEvidence(run, calls); display != "" {
		projection.Evidence = append([]string{display}, projection.Evidence...)
		for _, sourceEventID := range sourceEventIDs {
			projection.SourceEventIDs = workflowprofile.AppendUniqueString(projection.SourceEventIDs, sourceEventID)
		}
		projection.Coverage.Source = workflowprofile.CoverageComplete
	}
	scopedRead.ApplyScope(run, &projection)
	return projection
}

func clientScheduleDisplayEvidence(run app.AgentRun, calls []app.ToolCall) (string, []string) {
	if run.MessageContext == nil || strings.TrimSpace(run.MessageContext.ClientTimezone) == "" {
		return "", nil
	}
	clientTimezone := strings.TrimSpace(run.MessageContext.ClientTimezone)
	location, err := time.LoadLocation(clientTimezone)
	if err != nil {
		return "", nil
	}
	lines := []string{}
	sourceEventIDs := []string{}
	for _, call := range calls {
		if !workflowprofile.ToolCallCompleted(call) || call.Capability != app.ToolCapabilityScheduleManage {
			continue
		}
		result, ok := workflowprofile.AnyMap(call.Result)
		if !ok {
			continue
		}
		items := []any{result}
		if reminders := workflowprofile.AnySlice(result["reminders"]); len(reminders) > 0 {
			items = reminders
		}
		added := false
		for _, item := range items {
			reminder, ok := workflowprofile.AnyMap(item)
			if !ok {
				continue
			}
			dueTime, err := time.Parse(time.RFC3339, strings.TrimSpace(workflowprofile.StringValue(reminder["due_time"])))
			if err != nil {
				continue
			}
			lines = append(lines, "schedule_client_display reminder_id="+strconv.Quote(strings.TrimSpace(workflowprofile.StringValue(reminder["reminder_id"])))+
				" due_time="+strconv.Quote(dueTime.In(location).Format(time.RFC3339))+" timezone="+strconv.Quote(clientTimezone))
			added = true
		}
		if added {
			sourceEventIDs = workflowprofile.AppendUniqueString(sourceEventIDs, workflowprofile.FirstNonEmptyString(call.ObservationRef, call.ID))
		}
	}
	if len(lines) == 0 {
		return "", nil
	}
	return "schedule_display_manifest: Display schedule times using only these client-local due_time and timezone values.\n" + strings.Join(lines, "\n"), sourceEventIDs
}

func workflowCallForFinalObservation(calls []app.ToolCall, observation string, index int) (app.ToolCall, bool) {
	for _, call := range calls {
		if strings.TrimSpace(call.ObservationSummary) == observation {
			return call, true
		}
	}
	if index >= 0 && index < len(calls) && workflowprofile.ToolCallCompleted(calls[index]) {
		return calls[index], true
	}
	return app.ToolCall{}, false
}

func workflowFinalizationDerivedAssertionIDs(state *app.WorkflowState) []string {
	if state == nil {
		return nil
	}
	assertions := []string{}
	if state.Browser != nil && state.Browser.Result != nil {
		assertions = workflowprofile.AppendUniqueString(assertions, state.Browser.Result.PresentationAssertionID)
	}
	for _, node := range state.Nodes {
		for _, ref := range node.OutcomeRefs {
			switch ref.Kind {
			case "browser_transition", "browser_presentation_equivalence":
				assertions = workflowprofile.AppendUniqueString(assertions, ref.Ref)
			}
		}
	}
	return assertions
}
