package agent

import (
	"testing"

	documentworkflow "github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/documents"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

func TestDocumentReadR8SearchDoesNotFreezeContentMode(t *testing.T) {
	for _, revision := range []int{13} {
		state := scopedReadState()
		state.Plan.ProfileRevision = revision
		search := scopedReadOutcome(true, "")
		search.Refs[0].Kind = documentworkflow.DocumentSearchResourceKind
		search.Refs[0].Attributes["capability"] = app.ToolCapabilityDocumentSearch
		search.Refs[0].Attributes["task_mode"] = "targeted"
		delete(search.Refs[0].Attributes, "scope_selector")
		assessment := (documentworkflow.ReadProfile{}).Assess(state, search)
		if assessment.Status != app.AssessmentNeedsMoreEvidence {
			t.Fatal("search stopped content selection", assessment)
		}
		_, err := documentworkflow.BindScopedReadArguments(state, app.ToolCapabilityDocumentSummarize, map[string]any{})
		if (err == nil) != (revision == 13) {
			t.Fatal("incorrect frozen mode boundary", revision, err)
		}
		content := scopedReadOutcome(true, "")
		content.Refs[0].Attributes["scope_extent"] = "whole_document"
		content.Refs[0].Attributes["task_mode"] = "whole_summary"
		if revision == 13 {
			(documentworkflow.ReadProfile{}).Assess(state, content)
			if state.Route.Facts[documentworkflow.DocumentReadFactPrefix+"task_mode"] != "whole_summary" {
				t.Fatal("actual read did not freeze mode")
			}
			if _, err := documentworkflow.BindScopedReadArguments(state, app.ToolCapabilityDocumentReadRange, map[string]any{"task_mode": "targeted"}); err == nil {
				t.Fatal("frozen content scope changed")
			}
		}
	}
}
