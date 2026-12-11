package agent

import (
	"encoding/json"
	"fmt"
	"reflect"
	"testing"

	documentworkflow "github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/documents"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

func TestDocumentReadR9TreeArgumentsAreRevisionBound(t *testing.T) {
	definition := app.ToolDefinition{Name: "document.outline", Capabilities: []app.CapabilityDescriptor{{Name: app.ToolCapabilityDocumentOutline}}}
	for revision := 4; revision <= 9; revision++ {
		t.Run(fmt.Sprint(revision), func(t *testing.T) {
			state := scopedReadState()
			state.Plan.ProfileRevision = revision
			state.ActiveNodeIDs = []app.WorkflowNodeID{documentworkflow.DocumentReadNodeID}
			bound, required := documentworkflow.ScopedReadModelArguments(app.AgentRun{Workflow: state}, definition)
			if !bound["structure_version"] || bound["node_id"] != (revision < 9) || bound["depth"] != (revision < 9) || len(required) != 0 {
				t.Fatalf("incorrect model navigation arguments: bound=%v required=%v", bound, required)
			}
			args, err := documentworkflow.BindScopedReadArguments(state, app.ToolCapabilityDocumentOutline, map[string]any{"structure_version": 99, "node_id": "section", "depth": 2})
			if err != nil {
				t.Fatal(err)
			}
			if revision == 9 {
				if args["structure_version"] != 2 || args["node_id"] != "section" || args["depth"] != 2 {
					t.Fatalf("revision 9 lost tree navigation: %v", args)
				}
			} else {
				for _, key := range []string{"structure_version", "node_id", "depth"} {
					if _, present := args[key]; present {
						t.Fatalf("legacy revision received new %s argument: %v", key, args)
					}
				}
			}
		})
	}
	state := scopedReadState()
	state.Plan.ProfileRevision = 9
	state.ActiveNodeIDs = []app.WorkflowNodeID{documentworkflow.DocumentReadNodeID}
	state.Nodes[documentworkflow.DocumentReadNodeID] = app.WorkflowNodeState{Stage: documentworkflow.DocumentStructureStage}
	profile := documentworkflow.ReadProfile{}
	if !profile.DirectStage(state) {
		t.Fatal("root discovery unexpectedly requires a model decision")
	}
	args, err := documentworkflow.BindScopedReadArguments(state, app.ToolCapabilityDocumentOutline, profile.DirectStageArguments(state))
	if err != nil || args["structure_version"] != 2 || args["node_id"] != nil || args["cursor"] != nil {
		t.Fatalf("direct discovery did not request the tree root: %v %v", args, err)
	}
}

func TestDocumentReadR9ExpansionDoesNotFreezeContentAndRecordsNavigation(t *testing.T) {
	state := scopedReadState()
	state.Plan.ProfileRevision = 9
	for i, id := range []string{"root", "section"} {
		budget := map[string]any{"max_bytes": 4000, "share_percent": 25, "leads_omitted": i == 1, "previews_trimmed": i == 1}
		output := map[string]any{
			"source_sha256": "source", "structure_generation": "tree-generation", "expanded_node_id": id, "structure_budget": budget,
			"outline":  []any{map[string]any{"id": "leaf", "preview": map[string]any{"text": "Visible preview only", "is_preview": true}}},
			"coverage": map[string]any{"scope": "structure_discovery", "status": "complete", "required": 1, "covered": 1, "missing": 0, "denominator_known": true, "task_coverage": "not_assessed"},
		}
		args, err := documentworkflow.BindScopedReadArguments(state, app.ToolCapabilityDocumentOutline, map[string]any{"node_id": id})
		if err != nil {
			t.Fatal("expansion required a premature content mode", err)
		}
		call := app.ToolCall{ID: fmt.Sprint(i), Tool: "document.outline", Capability: app.ToolCapabilityDocumentOutline, Status: app.ToolCallStatusCompleted, Arguments: args, Result: output}
		outcome := workflowOutcomeAdapters[app.OutcomeAdapterDocumentRetrieval](call, documentworkflow.DocumentReadNodeID)
		if workflowprofile.ContainsOutcomeSignal(outcome.Signals, app.OutcomeSignalContentAvailable) {
			t.Fatal("outline previews emitted the content acquisition signal")
		}
		assessment := (documentworkflow.ReadProfile{}).Assess(state, outcome)
		if assessment.Status != app.AssessmentNeedsMoreEvidence || assessment.ReasonCode != "document_structure_discovered" {
			t.Fatalf("expansion did not remain in discovery: %+v", assessment)
		}
		for _, fact := range []string{"task_mode", "scope_extent", "scope_selector", "scope_status", "coverage", "scope_selection_call_id"} {
			if state.Route.Facts[documentworkflow.DocumentReadFactPrefix+fact] != "" {
				t.Fatalf("outline froze or acquired %s: %v", fact, state.Route.Facts)
			}
		}
	}
	var expanded []string
	var budgets []map[string]any
	if err := json.Unmarshal([]byte(state.Route.Facts[documentworkflow.DocumentReadFactPrefix+"expanded_node_ids"]), &expanded); err != nil || !reflect.DeepEqual(expanded, []string{"root", "section"}) {
		t.Fatalf("expansion path missing: %v %v", expanded, err)
	}
	if err := json.Unmarshal([]byte(state.Route.Facts[documentworkflow.DocumentReadFactPrefix+"structure_budgets"]), &budgets); err != nil || len(budgets) != 2 || budgets[1]["leads_omitted"] != true || budgets[1]["previews_trimmed"] != true {
		t.Fatalf("budget degradation missing: %v %v", budgets, err)
	}
	read := scopedReadOutcome(true, "")
	read.Refs[0].Attributes["structure_generation"] = "tree-generation"
	read.Refs[0].Attributes["scope_extent"] = "whole_document"
	read.Refs[0].Attributes["task_mode"] = "calculation"
	if assessment := (documentworkflow.ReadProfile{}).Assess(state, read); assessment.Status != app.AssessmentComplete || state.Route.Facts[documentworkflow.DocumentReadFactPrefix+"task_mode"] != "calculation" {
		t.Fatalf("actual content read did not commit its selected mode: %+v", assessment)
	}
}

func TestDocumentReadR9OutlineCursorCannotCrossContainers(t *testing.T) {
	for _, requested := range []string{"section-a", "section-b", ""} {
		t.Run(requested, func(t *testing.T) {
			state := scopedReadState()
			state.Plan.ProfileRevision = 9
			for key, value := range map[string]string{"source_sha256": "source", "structure_generation": "tree-generation", "outline_node_id": "section-a", "outline_next_cursor": "trusted-a-cursor"} {
				state.Route.Facts[documentworkflow.DocumentReadFactPrefix+key] = value
			}
			args := map[string]any{"source_sha256": "forged-source", "structure_generation": "forged-generation", "cursor": "forged-cursor"}
			if requested != "" {
				args["node_id"] = requested
			}
			args, err := documentworkflow.BindScopedReadArguments(state, app.ToolCapabilityDocumentOutline, args)
			if err != nil || args["source_sha256"] != "source" || args["structure_generation"] != "tree-generation" {
				t.Fatalf("source pin changed: %v %v", args, err)
			}
			if requested == "section-a" {
				if args["cursor"] != "trusted-a-cursor" {
					t.Fatalf("same container did not resume: %v", args)
				}
			} else if args["cursor"] != nil {
				t.Fatalf("another container reused the old cursor: %v", args)
			}
		})
	}
}
