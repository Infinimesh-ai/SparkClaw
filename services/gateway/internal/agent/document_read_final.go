package agent

import (
	"encoding/json"

	documentworkflow "github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/documents"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

func applyDocumentScopeToFinalProjection(run app.AgentRun, projection *workflowFinalEvidenceProjection) {
	if !documentworkflow.IsScopedDocumentRead(run.Workflow) {
		return
	}
	facts := run.Workflow.Route.Facts
	manifest := map[string]any{}
	for _, key := range []string{"task_mode", "scope_reason", "scope_extent", "scope_status", "scope_selection_call_id", "source_sha256", "structure_generation"} {
		manifest[key] = facts[documentworkflow.DocumentReadFactPrefix+key]
	}
	for _, key := range []string{"scope_selector", "coverage", "structure_coverage", "structure", "rounds"} {
		var value any
		if json.Unmarshal([]byte(facts[documentworkflow.DocumentReadFactPrefix+key]), &value) == nil {
			manifest[key] = value
		}
	}
	if run.Workflow.Plan.ProfileRevision >= 7 {
		manifest["outline_discovery_coverage"] = manifest["structure_coverage"]
		delete(manifest, "structure_coverage")
	}
	manifest["continuation_remaining"] = facts[documentworkflow.DocumentReadFactPrefix+"next_cursor"] != ""
	if run.Workflow.Plan.ProfileRevision >= 7 {
		manifest["selected_headings_include_descendants"] = true
	}
	manifest["semantic_correctness"] = "not_assessed"
	if documentworkflow.DocumentReadGathers(run.Workflow) && facts[documentworkflow.DocumentReadFactPrefix+"scope_status"] == "" && facts[documentworkflow.DocumentReadFactPrefix+"rounds"] != "" {
		// Every archived round was read to its end; the judge ended the loop
		// between rounds.
		manifest["scope_status"] = "complete"
		manifest["continuation_remaining"] = false
	} else if facts[documentworkflow.DocumentReadFactPrefix+"scope_status"] != "complete" {
		projection.Coverage.Claim = workflowCoveragePartial
		projection.Coverage.CompleteForConsumer = false
		projection.Coverage.Omissions = appendUniqueString(projection.Coverage.Omissions, "declared_task_scope_incomplete")
	}
	if projection.Coverage.Claim == workflowCoveragePartial {
		projection.Coverage.CompleteForConsumer = false
	}
	manifest["model_exposure_complete"] = projection.Coverage.Claim == workflowCoverageComplete
	if facts[documentworkflow.DocumentReadFactPrefix+"scope_selector"] != `{"all":true}` {
		projection.Coverage.Source = workflowCoverageBounded
	}
	raw, _ := json.Marshal(manifest)
	projection.Evidence = append([]string{"task_scope_manifest: " + string(raw)}, projection.Evidence...)
}
