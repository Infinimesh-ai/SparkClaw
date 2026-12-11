package agent

import (
	"context"
	"testing"
	"time"

	browserworkflow "github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/browser"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

func TestAdaptBrowserFormOutcomePreservesFrozenDraftLineage(t *testing.T) {
	outcome := workflowOutcomeAdapters[app.OutcomeAdapterBrowserForm](app.ToolCall{
		ID: "tc_type", Tool: "browser.type", Status: app.ToolCallStatusCompletedAfterApproval,
		Arguments: map[string]any{
			"uid": "snapshot_1:e1:name", "page_id": "page_1", "snapshot_id": "snapshot_1",
			"session_generation": "1785922510882919", "page_generation": "9",
		},
		Result: map[string]any{
			"draft_action_id": "browser_draft_1", "page_id": "page_1", "snapshot_id": "snapshot_1",
			"session_generation": float64(1785922510882919), "page_generation": 9, "snapshot_digest": "digest_1",
			"role": "textbox", "accessible_name": "Name", "form_context": "Contact form",
			"value_source": "owner_request", "value_digest": "value_digest_1",
			"output": map[string]any{
				"page_id": "page_1", "snapshot_id": "snapshot_1",
				"session_generation": float64(1785922510882919), "page_generation": 10, "role": "textbox",
			},
		},
	}, "browser_form_draft")
	if len(outcome.Signals) != 1 || outcome.Signals[0] != app.OutcomeSignalDraftActionCompleted || len(outcome.Refs) != 1 {
		t.Fatalf("draft action outcome is incomplete: %#v", outcome)
	}
	ref := outcome.Refs[0]
	if ref.Kind != "browser_draft" || ref.Ref != "snapshot_1:e1:name" || ref.Provenance != "tc_type" {
		t.Fatalf("draft action identity was not preserved: %#v", ref)
	}
	want := map[string]string{
		"action_id": "browser_draft_1", "operation": "type", "page_id": "page_1", "snapshot_id": "snapshot_1",
		"session_generation": "1785922510882919", "page_generation": "9", "snapshot_digest": "digest_1", "role": "textbox",
		"name": "Name", "container": "Contact form", "value_source": "owner_request", "value_digest": "value_digest_1",
	}
	for key, expected := range want {
		if actual := ref.Attributes[key]; actual != expected {
			t.Fatalf("draft action attribute %s = %q, want %q; ref=%#v", key, actual, expected, ref)
		}
	}
}

func TestBrowserFillActionsRunWithoutApprovalInsideFrozenBoundary(t *testing.T) {
	for _, test := range []struct {
		name       string
		profile    workflowprofile.Profile
		capability app.CapabilityID
		operation  app.RouteOperation
		stage      string
	}{
		{name: "interaction r4", profile: browserworkflow.BrowserInteractionProfile{}, capability: app.CapabilityBrowserInteraction, operation: app.RouteOperationInteract, stage: browserworkflow.BrowserStageChooseAndAct},
	} {
		t.Run(test.name, func(t *testing.T) {
			runtime, st, session, closeRuntime := newWorkflowE2ERuntime(t, func(cfg *testRuntimeConfig) {
				cfg.browser = true
				cfg.config.Tools.BrowserAutomation.Enabled = true
			})
			defer closeRuntime()

			route := app.RouteDecision{
				SchemaVersion: app.RouteDecisionSchemaVersion, Status: app.RouteMatched,
				CatalogRevision: runtime.capabilities.Revision(),
				CapabilityPath:  []app.CapabilityID{"browser", test.capability},
				Slots: app.RouteSlots{
					Operation: test.operation, Query: "Fill Name with Alice Example and Topic with Technical Support",
					TargetKind: string(app.TargetKindBrowserCurrentTab), TargetRef: "selected",
				},
			}
			intent, plan, err := test.profile.Resolve(route, "turn")
			if err != nil {
				t.Fatal(err)
			}
			state := newWorkflowState(route, app.ReturnRoute{Mode: app.ReturnToSource}, intent, plan)
			if _, err := test.profile.Prepare(state); err != nil {
				t.Fatal(err)
			}
			nodeID := state.ActiveNodeIDs[0]
			node := state.Nodes[nodeID]
			node.Stage = test.stage
			node.OutcomeRefs = browserFormDraftApprovalRefs()
			node.SelectedEntries = []app.ToolDirectoryEntryID{
				browserFormDraftTestEntry(t, runtime, "browser.type", app.ToolCapabilityBrowserFormType),
				browserFormDraftTestEntry(t, runtime, "browser.select", app.ToolCapabilityBrowserFormSelect),
			}
			state.Nodes[nodeID] = node
			run := app.AgentRun{
				ID: app.NewID("run"), SessionID: session.ID, State: "executing",
				StartedAt: time.Now().UTC(), Workflow: state,
			}
			testSaveRun(st, run)

			for _, plan := range []toolPlan{
				{Name: "browser.type", Args: map[string]any{"uid": "snapshot_1:e1:name", "text": "Alice Example"}, Capability: app.ToolCapabilityBrowserFormType},
				{Name: "browser.select", Args: map[string]any{"uid": "snapshot_1:e2:topic", "value": "Technical Support"}, Capability: app.ToolCapabilityBrowserFormSelect},
			} {
				plan.WorkflowID, plan.WorkflowNodeID, plan.ScopeRevision = state.Plan.ProfileID, nodeID, node.ScopeRevision
				call, approval, _, _ := runtime.runToolPlan(context.Background(), session.ID, run.ID, plan)
				if approval != nil || call.Status == app.ToolCallStatusApprovalPending || call.ApprovalID != "" {
					t.Fatalf("%s asked for an approval the merged contract removed: call=%#v approval=%#v", plan.Name, call, approval)
				}
				// The fixture refs carry no live page generation, so ToolHub
				// rejects them as stale: the action passed the workflow
				// boundary and Policy and reached the executor.
				if call.ErrorCode != "draft_action_stale" {
					t.Fatalf("%s did not reach the ToolHub executor: %#v", plan.Name, call)
				}
			}
		})
	}
}

func TestBrowserFormDraftMaterializesCurrentAllowedUIDEnums(t *testing.T) {
	nameRef := "snapshot_2:e1:name"
	topicRef := "snapshot_2:e2:topic"
	submitRef := "snapshot_2:e3:submit"
	run := app.AgentRun{Workflow: &app.WorkflowState{
		Plan: app.WorkflowPlan{ProfileID: app.WorkflowBrowserInteraction, ProfileRevision: browserworkflow.BrowserInteractionRevision4},
		Nodes: map[app.WorkflowNodeID]app.WorkflowNodeState{
			"browser_form_draft": {
				Stage: browserworkflow.BrowserStageChooseAndAct,
				OutcomeRefs: []app.ResourceRef{
					{Kind: "browser_snapshot", Ref: "snapshot_2", Attributes: map[string]string{"page_id": "page_1", "session_generation": "7", "page_generation": "10"}},
					{Kind: "browser_element", Ref: nameRef, Attributes: map[string]string{"snapshot_id": "snapshot_2", "role": "textbox", "name": "Name"}},
					{Kind: "browser_element", Ref: topicRef, Attributes: map[string]string{"snapshot_id": "snapshot_2", "role": "combobox", "name": "Topic"}},
					{Kind: "browser_element", Ref: submitRef, Attributes: map[string]string{"snapshot_id": "snapshot_2", "role": "button", "name": "Submit request"}},
				},
			},
		},
		Browser: &app.BrowserWorkflowState{DraftActions: []app.BrowserDraftAction{{
			ElementRef: "snapshot_1:e1:name", Role: "textbox", AccessibleName: "Name", Completed: true,
		}}},
	}}
	properties := map[string]any{
		"uid": map[string]any{"type": "string"}, "page_id": map[string]any{"type": "string"},
		"snapshot_id": map[string]any{"type": "string"}, "session_generation": map[string]any{"type": []any{"string", "number"}},
		"page_generation": map[string]any{"type": []any{"string", "number"}},
	}
	definitions := []app.ToolDefinition{
		{Name: "browser.type", Description: "Type", InputSchema: map[string]any{"type": "object", "properties": workflowprofile.CloneAnyMap(properties)}},
		{Name: "browser.select", Description: "Select", InputSchema: map[string]any{"type": "object", "properties": workflowprofile.CloneAnyMap(properties)}},
	}
	materialized := browserworkflow.MaterializeFormDraftSchemas(definitions, run.Workflow, "browser_form_draft")
	propertyEnum := func(definition app.ToolDefinition, key string) []any {
		properties, _ := workflowprofile.AnyMap(definition.InputSchema["properties"])
		property, _ := workflowprofile.AnyMap(properties[key])
		values, _ := property["enum"].([]any)
		return values
	}
	if got := propertyEnum(materialized[0], "uid"); len(got) != 1 || got[0] != topicRef {
		t.Fatalf("browser.type uid enum = %#v, want remaining current text controls", got)
	}
	if got := propertyEnum(materialized[1], "uid"); len(got) != 1 || got[0] != topicRef {
		t.Fatalf("browser.select uid enum = %#v, want current select controls", got)
	}
	originalProperties, _ := workflowprofile.AnyMap(definitions[0].InputSchema["properties"])
	uid, _ := workflowprofile.AnyMap(originalProperties["uid"])
	if uid["enum"] != nil {
		t.Fatalf("materialization mutated the registered schema: %#v", definitions[0].InputSchema)
	}
}

func TestBrowserFormDraftMaterializesCurrentSnapshotBindings(t *testing.T) {
	runtime, st, session, closeRuntime := newWorkflowE2ERuntime(t, func(cfg *testRuntimeConfig) {
		cfg.config.Tools.BrowserAutomation.Enabled = true
	})
	defer closeRuntime()

	_, plan, err := (browserworkflow.BrowserInteractionProfile{}).Resolve(app.RouteDecision{Slots: app.RouteSlots{
		Operation: app.RouteOperationInteract, Query: "Fill Topic with Technical Support",
		TargetKind: string(app.TargetKindBrowserCurrentTab), TargetRef: "selected",
	}}, "turn")
	if err != nil {
		t.Fatal(err)
	}
	nodeID := plan.Nodes[0].ID
	state := newWorkflowState(app.RouteDecision{}, app.ReturnRoute{Mode: app.ReturnToSource}, app.IntentEnvelope{}, plan)
	state.Browser = &app.BrowserWorkflowState{}
	node := state.Nodes[nodeID]
	node.Stage = browserworkflow.BrowserStageChooseAndAct
	node.ScopeRevision = 15
	node.OutcomeRefs = []app.ResourceRef{
		{Kind: "browser_snapshot", Ref: "snapshot_old", Attributes: map[string]string{
			"page_id": "page_old", "session_generation": "6", "page_generation": "2",
		}},
		{Kind: "browser_snapshot", Ref: "snapshot_current", Attributes: map[string]string{
			"page_id": "page_1", "session_generation": "1785923761219871", "page_generation": "3",
		}},
		{Kind: "browser_element", Ref: "snapshot_current:e4:topic", Attributes: map[string]string{
			"snapshot_id": "snapshot_current", "page_id": "page_1", "role": "combobox", "name": "Topic",
		}},
	}
	state.Nodes[nodeID] = node
	run := app.AgentRun{ID: app.NewID("run"), SessionID: session.ID, Workflow: state, StartedAt: time.Now().UTC()}
	testSaveRun(st, run)
	stageContext := (browserworkflow.BrowserInteractionProfile{}).StageContext(state)
	tools, err := runtime.materializeActiveWorkflowTools(context.Background(), run, runtime.workflowActorRef(run), &stageContext)
	if err != nil {
		t.Fatal(err)
	}
	for _, definition := range tools {
		if definition.Name != "browser.type" && definition.Name != "browser.select" {
			continue
		}
		properties, _ := workflowprofile.AnyMap(definition.InputSchema["properties"])
		for _, key := range []string{"page_id", "snapshot_id", "session_generation", "page_generation"} {
			if _, visible := properties[key]; visible {
				t.Fatalf("%s exposes runtime-bound %s: %#v", definition.Name, key, definition.InputSchema)
			}
		}
	}
	for _, semantic := range []string{"eligible_tool", "browser.type.uid", "browser.select.uid"} {
		if !containsString(stageContext.SemanticVariables, semantic) {
			t.Fatalf("browser draft stage did not declare semantic variable %s: %#v", semantic, stageContext.SemanticVariables)
		}
	}

	materialized, err := runtime.materializeWorkflowBoundArguments(t.Context(), run.ID, toolPlan{
		Name: "browser.select", Args: map[string]any{
			"uid": "snapshot_current:e4:topic", "value": "Technical Support",
			"page_id": "page_wrong", "snapshot_id": "snapshot_wrong",
			"session_generation": 1, "page_generation": 1,
		},
		WorkflowID: app.WorkflowBrowserInteraction, WorkflowNodeID: nodeID, ScopeRevision: 15,
		Capability: app.ToolCapabilityBrowserFormSelect,
	})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"page_id": "page_1", "snapshot_id": "snapshot_current",
		"session_generation": "1785923761219871", "page_generation": "3",
	}
	for key, expected := range want {
		if actual := materialized.Args[key]; actual != expected {
			t.Fatalf("materialized %s = %#v, want %#v; args=%#v", key, actual, expected, materialized.Args)
		}
	}
}

func browserFormDraftTestEntry(t *testing.T, runtime Runtime, tool, capability string) app.ToolDirectoryEntryID {
	t.Helper()
	definition, ok := runtime.tools.Definition(tool)
	if !ok {
		t.Fatalf("%s is unavailable", tool)
	}
	for _, descriptor := range definition.Capabilities {
		if descriptor.Name == capability {
			return directoryEntryID(definition, descriptor)
		}
	}
	t.Fatalf("%s does not register capability %s", tool, capability)
	return ""
}

func browserFormDraftApprovalRefs() []app.ResourceRef {
	return []app.ResourceRef{
		{Kind: "browser_page", Ref: "page_1", Attributes: map[string]string{"url": "https://example.com/contact"}},
		{Kind: "browser_snapshot", Ref: "snapshot_1", Attributes: map[string]string{
			"page_id": "page_1", "digest": "digest_1", "session_generation": "7", "page_generation": "9",
		}},
		{Kind: "browser_element", Ref: "snapshot_1:e1:name", Attributes: map[string]string{
			"snapshot_id": "snapshot_1", "page_id": "page_1", "role": "textbox", "name": "Name", "container": "Contact form",
		}},
		{Kind: "browser_element", Ref: "snapshot_1:e2:topic", Attributes: map[string]string{
			"snapshot_id": "snapshot_1", "page_id": "page_1", "role": "combobox", "name": "Topic", "container": "Contact form",
		}},
	}
}
