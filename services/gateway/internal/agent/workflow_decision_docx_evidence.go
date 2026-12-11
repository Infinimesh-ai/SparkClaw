package agent

import (
	"context"
	"errors"
	"strings"

	documentworkflow "github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/documents"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

func workflowDOCXDecisionEvidence(ctx context.Context, host workflowprofile.DocumentPolicyHost, run app.AgentRun, node app.WorkflowNode, entries []app.ToolDirectoryEntry, evidenceBudget int) (string, error) {
	remaining := evidenceBudget
	sections := []string{}
	for _, dependency := range node.DependsOn {
		state, ok := run.Workflow.Nodes[dependency]
		if !ok || len(state.ToolCallIDs) == 0 {
			continue
		}
		call, ref, err := host.WorkflowEvidenceSource(ctx, run, dependency)
		if err != nil {
			return "", err
		}
		output, artifactBytes, err := host.ReadArchivedToolObservation(ctx, run, call)
		if err != nil {
			return "", err
		}
		outputMap, ok := outputAsMap(output)
		if !ok {
			return "", errors.New("DOCX decision evidence is not a structured tool result")
		}

		projectionLimit := remaining
		var section string
		for projectionLimit > 0 {
			projection := projectDOCXDecisionEvidence(outputMap, run.Workflow.Route, entries, projectionLimit)
			if strings.TrimSpace(projection) == "" {
				projection = host.SliceStructuredDocumentEvidence(outputMap, projectionLimit)
			}
			if strings.TrimSpace(projection) == "" {
				break
			}
			section = formatProvisionedEvidenceSection(ref, call.Tool, workflowEvidenceStructured, projection)
			if len([]byte(section)) <= remaining {
				break
			}
			projectionLimit -= len([]byte(section)) - remaining
			section = ""
		}
		if strings.TrimSpace(section) == "" {
			return "", errors.New("required DOCX decision evidence exceeds the stage evidence budget")
		}
		sections = append(sections, section)
		used := len([]byte(section))
		remaining -= used
		host.Audit(ctx, app.AuditEvent{
			SessionID: run.SessionID,
			RunID:     run.ID,
			Actor:     "runtime",
			Type:      "workflow_step.evidence_provisioned",
			Summary:   "Provisioned target-aware DOCX evidence for operation selection",
			Fields: map[string]any{
				"source_ref": ref, "tool_call_id": call.ID, "tool": call.Tool,
				"mode": workflowEvidenceStructured, "projection": "docx_decision_v1",
				"provisioned_bytes": used, "total_artifact_bytes": artifactBytes,
			},
		})

	}
	if len(sections) == 0 {
		return "", errors.New("decision node has no completed persisted evidence source")
	}
	return strings.Join(sections, "\n\n"), nil
}

func projectDOCXDecisionEvidence(output map[string]any, route app.RouteDecision, entries []app.ToolDirectoryEntry, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	document, ok := anyMap(output["document"])
	if !ok || !strings.EqualFold(strings.TrimSpace(stringValue(document["format"])), app.DocumentFormatDOCX) {
		return ""
	}

	blocks := documentworkflow.CollectDOCXDecisionBlocks(document)
	anchorIndexes, prioritizingAnchors := documentworkflow.MatchDOCXDecisionAnchors(blocks, route)
	records := []documentworkflow.DOCXDecisionEvidenceRecord{documentworkflow.DOCXDecisionMetadataRecord(output, document)}
	seenBlocks := map[int]bool{}
	appendBlock := func(index int) {
		if index < 0 || index >= len(blocks) || seenBlocks[index] {
			return
		}
		seenBlocks[index] = true
		records = append(records, documentworkflow.MarshalDOCXDecisionRecord(blocks[index].Projection, blocks[index].BodyIndex))
	}

	for _, index := range anchorIndexes {
		appendBlock(index)
	}
	for _, index := range anchorIndexes {
		for distance := 1; distance <= 2; distance++ {
			for _, neighbor := range []int{index - distance, index + distance} {
				if neighbor >= 0 && neighbor < len(blocks) && blocks[neighbor].Group == blocks[index].Group {
					appendBlock(neighbor)
				}
			}
		}
	}

	for _, index := range documentworkflow.DOCXDecisionStorySamples(blocks) {
		appendBlock(index)
	}
	for _, entry := range entries {
		records = append(records, docxDecisionOperationRecord(entry))
	}
	if len(anchorIndexes) == 0 {
		for _, index := range documentworkflow.DOCXDecisionHeadTailSamples(blocks) {
			appendBlock(index)
		}
	}
	for index := range blocks {
		appendBlock(index)
	}
	return documentworkflow.PackDOCXDecisionRecords(records, prioritizingAnchors, maxBytes)
}

func docxDecisionOperationRecord(entry app.ToolDirectoryEntry) documentworkflow.DOCXDecisionEvidenceRecord {
	candidate := normalizedWorkflowDecisionCandidate(entry)
	projection := map[string]any{
		"record_type": "eligible_operation", "candidate_id": candidate.CandidateID,
		"target_kind": candidate.TargetKind, "change_kind": candidate.ChangeKind,
		"placement": candidate.Placement, "owner_content_requirement": candidate.OwnerContentRequirement,
		"preservation_behavior": candidate.PreservationBehavior,
		"summary":               documentworkflow.BoundedDOCXDecisionText(entry.Summary, 600),
		"when_to_use":           documentworkflow.BoundedDOCXDecisionText(entry.WhenToUse, 600),
	}
	if text := documentworkflow.BoundedDOCXDecisionText(entry.WhenNotToUse, 400); text != "" {
		projection["when_not_to_use"] = text
	}
	return documentworkflow.MarshalDOCXDecisionRecord(projection, 0)
}
