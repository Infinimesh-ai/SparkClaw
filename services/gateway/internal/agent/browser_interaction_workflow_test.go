package agent

import (
	"context"
	"strings"
	"testing"
	"time"

	browserworkflow "github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/browser"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/storetest"
)

func useRegisteredBrowserDestination(t *testing.T, destination browserworkflow.BrowserDestination) {
	t.Helper()
	previous := browserworkflow.RegisteredBrowserDestinations
	browserworkflow.RegisteredBrowserDestinations = []browserworkflow.BrowserDestination{destination}
	t.Cleanup(func() {
		browserworkflow.RegisteredBrowserDestinations = previous
	})
}

func TestAdaptBrowserHealthOutcomeAcceptsStableAndAgentBrowserResults(t *testing.T) {
	for _, test := range []struct {
		name    string
		payload map[string]any
		want    app.OutcomeSignal
	}{
		{name: "stable boolean", payload: map[string]any{"ok": true}, want: app.OutcomeSignalBrowserHealthy},
		{name: "Playwright status", payload: map[string]any{"status": "ok", "provider": "playwright-extension"}, want: app.OutcomeSignalBrowserHealthy},
		{name: "explicit failure wins", payload: map[string]any{"ok": false, "status": "ok"}, want: app.OutcomeSignalBrowserUnavailable},
	} {
		t.Run(test.name, func(t *testing.T) {
			outcome := workflowOutcomeAdapters[app.OutcomeAdapterBrowserHealth](app.ToolCall{
				ID: "tc_health", Tool: "browser.status", Status: app.ToolCallStatusCompleted,
				Result: map[string]any{"output": test.payload},
			}, "browser_interaction")
			if len(outcome.Signals) != 1 || outcome.Signals[0] != test.want {
				t.Fatalf("unexpected browser health outcome: %#v", outcome)
			}
		})
	}
}

func TestAdaptBrowserFocusOutcomeCarriesFocusedPageWithoutPagesArray(t *testing.T) {
	outcome := workflowOutcomeAdapters[app.OutcomeAdapterBrowserFocus](app.ToolCall{
		ID: "tc_focus", Tool: "browser.focus", Status: app.ToolCallStatusCompleted,
		Arguments: map[string]any{"page_id": "page_7"},
		Result: map[string]any{"output": map[string]any{
			"tabId": "t7", "url": "https://example.test/workspace", "title": "Workspace",
		}},
	}, "browser_interaction")
	if len(outcome.Signals) != 1 || outcome.Signals[0] != app.OutcomeSignalFocusCompleted || len(outcome.Refs) != 1 {
		t.Fatalf("focused page outcome is incomplete: %#v", outcome)
	}
	ref := outcome.Refs[0]
	if ref.Kind != "browser_page" || ref.Ref != "page_7" || ref.Attributes["url"] != "https://example.test/workspace" {
		t.Fatalf("focused page was not normalized for the snapshot stage: %#v", ref)
	}
}

func TestBrowserInteractionExposesOnlyActiveStageWhilePersistingFullBoundary(t *testing.T) {
	runtime, st, session, closeRuntime := newWorkflowE2ERuntime(t, func(cfg *testRuntimeConfig) {
		cfg.config.Tools.BrowserAutomation.Enabled = true
		cfg.browserAdapter = &fakeInteractionBrowserAdapter{}
	})
	defer closeRuntime()

	route, err := runtime.routeIntentForTest(session.ID, "turn", "打开 https://example.com/mail 并点击草稿箱", agentContextSnapshot{})
	if err != nil {
		t.Fatal(err)
	}
	if route.Status != app.RouteMatched || route.CapabilityPath[1] != app.CapabilityBrowserInteraction {
		t.Fatalf("explicit URL interaction did not select browser.interaction: %#v", route)
	}
	run := app.AgentRun{ID: app.NewID("run"), SessionID: session.ID, StartedAt: time.Now().UTC()}
	dispatch, err := runtime.dispatchMatchedWorkflow(context.Background(), run, route, app.ReturnRoute{Mode: app.ReturnToSource}, "turn")
	if err != nil {
		t.Fatal(err)
	}
	if got := visibleToolNames(dispatch.Tools); len(got) != 1 || got[0] != "browser.status" {
		t.Fatalf("health_check exposed an out-of-stage browser tool: %#v", got)
	}
	if dispatch.Context.Capability != app.ToolCapabilityBrowserHealth {
		t.Fatalf("health_check stage context selected the wrong capability: %#v", dispatch.Context)
	}
	stored, ok := testGetRun(st, dispatch.Run.ID)
	if !ok || stored.Workflow == nil {
		t.Fatal("browser interaction workflow was not persisted")
	}
	node := stored.Workflow.Nodes["browser_result"]
	// 13 business and support entries plus the screenshot fallback's
	// browser.visual_locate and browser.click_point, on by default.
	if len(node.SelectedEntries) != 15 {
		t.Fatalf("stage projection changed the fixed revision-5 business-plus-support boundary: %#v", node.SelectedEntries)
	}
}

func TestBrowserWorkflowStageContextsStayHiddenUntilPresentation(t *testing.T) {
	for _, workflowID := range []app.WorkflowID{app.WorkflowBrowserAutomation, app.WorkflowBrowserInteraction} {
		state := &app.WorkflowState{
			Plan:          app.WorkflowPlan{ProfileID: workflowID},
			ActiveNodeIDs: []app.WorkflowNodeID{"browser"},
			Nodes: map[app.WorkflowNodeID]app.WorkflowNodeState{
				"browser": {Stage: "scan_tabs"},
			},
		}
		var stageContext workflowprofile.StageContext
		if workflowID == app.WorkflowBrowserAutomation {
			stageContext = (browserworkflow.BrowserAutomationProfile{}).StageContext(state)
		} else {
			stageContext = (browserworkflow.BrowserInteractionLoopProfile{}).StageContext(state)
		}
		plan := enrichPlanWithBrowserMode(stageContext, toolPlan{Name: "browser.list_tabs", Args: map[string]any{}})
		if plan.Args["browser_mode"] != "autonomous" || plan.Args["presentation"] != "hidden" || workflowprofile.BoolValue(plan.Args["surface_visible"]) {
			t.Fatalf("%s execution stage was not hidden: %#v", workflowID, plan.Args)
		}
	}
}

func TestBrowserInteractionReusesOnlyMatchingTargetTabs(t *testing.T) {
	useRegisteredBrowserDestination(t, browserworkflow.BrowserDestination{
		ID: "example_app", Name: "Example App", URL: "https://example.com/", Aliases: []string{"example app"},
	})
	registeredRoute := app.RouteDecision{
		Slots: app.RouteSlots{TargetKind: "url", TargetRef: "https://example.com/"},
		Facts: map[string]string{"browser_destination": "example_app"},
	}
	for _, test := range []struct {
		name       string
		route      app.RouteDecision
		refs       []app.ResourceRef
		wantRef    string
		wantSignal app.OutcomeSignal
	}{
		{
			name:  "selected registered subdomain page",
			route: registeredRoute,
			refs: []app.ResourceRef{{Kind: "browser_tab", Ref: "page_1", Attributes: map[string]string{
				"url": "https://workspace.example.com/home", "selected": "true",
			}}},
			wantRef: "page_1", wantSignal: app.OutcomeSignalTargetTabExists,
		},
		{
			name:  "matching page instead of selected unrelated page",
			route: registeredRoute,
			refs: []app.ResourceRef{
				{Kind: "browser_tab", Ref: "page_1", Attributes: map[string]string{"url": "https://other.example/", "selected": "true"}},
				{Kind: "browser_tab", Ref: "page_2", Attributes: map[string]string{"url": "https://workspace.example.com/home"}},
			},
			wantRef: "page_2", wantSignal: app.OutcomeSignalTargetTabExists,
		},
		{
			name:  "lookalike host is rejected",
			route: registeredRoute,
			refs: []app.ResourceRef{{Kind: "browser_tab", Ref: "page_1", Attributes: map[string]string{
				"url": "https://example.com.evil.invalid/home", "selected": "true",
			}}},
			wantSignal: app.OutcomeSignalTargetTabMissing,
		},
		{
			name:  "explicit URL still requires exact match",
			route: app.RouteDecision{Slots: app.RouteSlots{TargetKind: "url", TargetRef: "https://example.com/a"}},
			refs: []app.ResourceRef{{Kind: "browser_tab", Ref: "page_1", Attributes: map[string]string{
				"url": "https://example.com/b", "selected": "true",
			}}},
			wantSignal: app.OutcomeSignalTargetTabMissing,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			selected, signal, reason := browserworkflow.SelectBrowserInteractionTab(test.route, test.refs)
			if reason != "" || signal != test.wantSignal {
				t.Fatalf("unexpected target-tab decision: selected=%#v signal=%q reason=%q", selected, signal, reason)
			}
			if test.wantRef == "" {
				if selected != nil {
					t.Fatalf("non-matching tab was reused: %#v", selected)
				}
				return
			}
			if selected == nil || selected.Ref != test.wantRef {
				t.Fatalf("matching target tab was not selected: %#v", selected)
			}
		})
	}
}

func TestBrowserAutomationReusesRegisteredDestinationPage(t *testing.T) {
	useRegisteredBrowserDestination(t, browserworkflow.BrowserDestination{
		ID: "example_app", Name: "Example App", URL: "https://example.com/", Aliases: []string{"example app"},
	})
	state := &app.WorkflowState{
		Route: app.RouteDecision{
			Slots: app.RouteSlots{TargetKind: "url", TargetRef: "https://example.com/"},
			Facts: map[string]string{"browser_destination": "example_app"},
		},
		Browser: &app.BrowserWorkflowState{SchemaVersion: app.BrowserWorkflowStateSchemaVersion},
		Nodes: map[app.WorkflowNodeID]app.WorkflowNodeState{
			"browser_result": {Stage: "scan_tabs"},
		},
	}
	outcome := app.ToolOutcome{
		NodeID:  "browser_result",
		Signals: []app.OutcomeSignal{app.OutcomeSignalTabsScanned},
		Refs: []app.ResourceRef{{Kind: "browser_tab", Ref: "page_7", Attributes: map[string]string{
			"url": "https://workspace.example.com/home", "selected": "true",
		}}},
	}
	assessment := (browserworkflow.BrowserAutomationProfile{}).Assess(state, outcome)
	if assessment.Status != app.AssessmentNeedsMoreEvidence ||
		!workflowprofile.ContainsOutcomeSignal(assessment.Signals, app.OutcomeSignalTargetTabExists) ||
		len(assessment.SelectedRefs) != 1 || assessment.SelectedRefs[0].Ref != "page_7" {
		t.Fatalf("registered target page was not reused by browser.automation: %#v", assessment)
	}
}

func TestBrowserInteractionMaterializesFrozenBlankTabNavigationArguments(t *testing.T) {
	runtime, st, session, closeRuntime := newWorkflowE2ERuntime(t, func(cfg *testRuntimeConfig) {
		cfg.config.Tools.BrowserAutomation.Enabled = true
		cfg.browserAdapter = &fakeInteractionBrowserAdapter{}
	})
	defer closeRuntime()

	route, err := runtime.routeIntentForTest(session.ID, "turn", "打开 https://example.com/mail 并点击草稿箱", agentContextSnapshot{})
	if err != nil {
		t.Fatal(err)
	}
	run := app.AgentRun{ID: app.NewID("run"), SessionID: session.ID, StartedAt: time.Now().UTC()}
	dispatch, err := runtime.dispatchMatchedWorkflow(context.Background(), run, route, app.ReturnRoute{Mode: app.ReturnToSource}, "turn")
	if err != nil {
		t.Fatal(err)
	}
	stored, ok := testGetRun(st, dispatch.Run.ID)
	if !ok || stored.Workflow == nil {
		t.Fatal("browser interaction workflow was not persisted")
	}
	node := stored.Workflow.Nodes["browser_result"]
	node.Stage = "navigate_blank"
	node.ScopeRevision = 3
	node.OutcomeRefs = []app.ResourceRef{{Kind: "browser_tab", Ref: "page_1", Attributes: map[string]string{"url": "about:blank"}}}
	stored.Workflow.Nodes["browser_result"] = node
	testSaveRun(st, stored)

	plan, err := runtime.materializeWorkflowBoundArguments(t.Context(), stored.ID, toolPlan{
		Name: "browser.navigate", Args: map[string]any{"url": "https://example.invalid/"},
		WorkflowID: app.WorkflowBrowserInteraction, WorkflowNodeID: "browser_result", ScopeRevision: 3,
		Capability: app.ToolCapabilityBrowserNavigate,
	})
	if err != nil {
		t.Fatal(err)
	}
	if plan.Args["url"] != "https://example.com/mail" || plan.Args["page_id"] != "page_1" {
		t.Fatalf("blank-tab navigation did not use the frozen URL and tab ref: %#v", plan.Args)
	}
}

func TestBrowserInteractionMaterializesSnapshotAndExpandsFrozenElementShortRef(t *testing.T) {
	runtime, st, session, closeRuntime := newWorkflowE2ERuntime(t, func(cfg *testRuntimeConfig) {
		cfg.config.Tools.BrowserAutomation.Enabled = true
		cfg.browserAdapter = &fakeInteractionBrowserAdapter{}
	})
	defer closeRuntime()

	route, err := runtime.routeIntentForTest(session.ID, "turn", "打开 https://example.com/mail 并点击草稿箱", agentContextSnapshot{})
	if err != nil {
		t.Fatal(err)
	}
	run := app.AgentRun{ID: app.NewID("run"), SessionID: session.ID, StartedAt: time.Now().UTC()}
	dispatch, err := runtime.dispatchMatchedWorkflow(context.Background(), run, route, app.ReturnRoute{Mode: app.ReturnToSource}, "turn")
	if err != nil {
		t.Fatal(err)
	}
	stored, ok := testGetRun(st, dispatch.Run.ID)
	if !ok || stored.Workflow == nil {
		t.Fatal("browser interaction workflow was not persisted")
	}
	snapshotCall := app.ToolCall{ID: "tc_snapshot", Tool: "browser.snapshot", Status: app.ToolCallStatusCompleted, Result: map[string]any{"output": map[string]any{
		"snapshot": map[string]any{
			"snapshot_id": "snapshot_1", "page_id": "page_1", "url": "https://example.com/mail",
			"controls": []any{map[string]any{"ref": "snapshot_1:e7:fingerprint", "short_ref": "e7", "role": "link", "accessible_name": "草稿箱", "fingerprint": "fingerprint"}},
		},
	}}}
	outcome := workflowOutcomeAdapters[app.OutcomeAdapterBrowserSnapshot](snapshotCall, "browser_result")
	node := stored.Workflow.Nodes["browser_result"]
	node.Stage = browserworkflow.BrowserStageAct
	node.ScopeRevision = 5
	node.OutcomeRefs = outcome.Refs
	stored.Workflow.Nodes["browser_result"] = node
	testSaveRun(st, stored)

	plan, err := runtime.materializeWorkflowBoundArguments(t.Context(), stored.ID, toolPlan{
		Name: "browser.click", Args: map[string]any{"uid": "e7"},
		WorkflowID: app.WorkflowBrowserInteraction, WorkflowNodeID: "browser_result", ScopeRevision: 5,
		Capability: app.ToolCapabilityBrowserClick,
	})
	if err != nil {
		t.Fatal(err)
	}
	if plan.Args["page_id"] != "page_1" || plan.Args["snapshot_id"] != "snapshot_1" || plan.Args["uid"] != "snapshot_1:e7:fingerprint" {
		t.Fatalf("click arguments did not bind to the current snapshot ref: %#v", plan.Args)
	}
	definition, ok := runtime.tools.Definition("browser.click")
	if !ok {
		t.Fatal("browser.click is unavailable")
	}
	if err := runtime.validateWorkflowToolPlan(context.Background(), stored.ID, plan, definition); err != nil {
		t.Fatalf("materialized short ref did not pass the frozen workflow boundary: %v", err)
	}
}

func TestStructuredLoginSnapshotCreatesVisibleLoginHandoff(t *testing.T) {
	st := store.NewMemoryStore()
	session := storetest.MustCreateSession(t, st, "browser login handoff")
	run := app.AgentRun{ID: app.NewID("run"), SessionID: session.ID, StartedAt: time.Now().UTC()}
	testSaveRun(st, run)
	runtime := Runtime{store: st}
	call := app.ToolCall{
		ID: "tc_snapshot", SessionID: session.ID, RunID: run.ID, Tool: "browser.snapshot", Status: app.ToolCallStatusCompleted,
		Arguments: map[string]any{"browser_mode": "collaborative", "presentation": "visible", "surface_visible": true},
		Result: map[string]any{"output": map[string]any{"snapshot": map[string]any{
			"title": "Sign in", "url": "https://auth.example.com/login", "snapshot_id": "snapshot_1", "page_id": "page_1",
		}}},
	}
	block, ok, err := runtime.recordBrowserLoginBlockFromToolCall(t.Context(), browserworkflow.BrowserAutomationProfile{}, session.ID, run.ID, "打开受保护页面", toolPlan{Name: "browser.snapshot", Args: call.Arguments}, call)
	if err != nil {
		t.Fatal(err)
	}
	if !ok || block.Status != app.BrowserLoginBlockStatusWaiting || block.BrowserAuthStatus != "handoff_waiting" {
		t.Fatalf("structured login page did not create a visible login handoff: %#v ok=%v", block, ok)
	}
}

func TestBrowserInteractionHandoffResetDiscardsPreLoginRefsAndPreservesClickBudget(t *testing.T) {
	state := &app.WorkflowState{
		Plan:          browserLoopTestPlan(t),
		ActiveNodeIDs: []app.WorkflowNodeID{"browser_result"},
		Status:        app.WorkflowStatusRunning,
		Browser:       &app.BrowserWorkflowState{SchemaVersion: 2, CompletedClicks: 1},
		Nodes: map[app.WorkflowNodeID]app.WorkflowNodeState{
			"browser_result": {
				Status: app.WorkflowNodeActive, Stage: "snapshot_after_action", Attempts: 8,
				CurrentScope: browserLoopTestPlan(t).Nodes[0].InitialScope, ScopeRevision: 9,
				OutcomeRefs: []app.ResourceRef{
					{Kind: "browser_page", Ref: "page_pre_login"},
					{Kind: "browser_snapshot", Ref: "snapshot_pre_login"},
					{Kind: "browser_click", Ref: "snapshot_pre_login:e1"},
				},
				TransitionActivations: map[app.TransitionID]int{
					"reuse_existing": 1, "focus_acquired": 1, "hidden_settled": 1,
					"hidden_snapshot_drifted":  browserworkflow.BrowserSnapshotSettleRetryLimit,
					"visible_snapshot_drifted": 1, "visible_opened": 1, "visible_settled": 1,
					"action_recorded": 1, "action_settled": 1,
				},
			},
		},
	}
	state.PlanDigest = workflowPlanDigest(state.Plan)
	run := app.AgentRun{Workflow: state}

	if err := resetBrowserWorkflowAfterHandoff(&run, "browser_result", browserworkflow.BrowserAutomationProfile{}); err != nil {
		t.Fatal(err)
	}
	node := run.Workflow.Nodes["browser_result"]
	if node.Stage != "scan_tabs" || node.ScopeRevision != 10 || len(node.OutcomeRefs) != 0 {
		t.Fatalf("handoff reset did not require fresh hidden acquisition: %#v", node)
	}
	if run.Workflow.Browser.CompletedClicks != 1 {
		t.Fatalf("handoff reset widened the click budget: %#v", run.Workflow.Browser)
	}
	for _, reset := range []app.TransitionID{
		"reuse_existing", "focus_acquired", "hidden_settled",
		// The pre-fix reset omitted the drift-retry and presentation budgets,
		// so a run that used them before login resumed already exhausted.
		"hidden_snapshot_drifted", "visible_snapshot_drifted", "visible_opened", "visible_settled",
	} {
		if node.TransitionActivations[reset] != 0 {
			t.Fatalf("handoff reset kept transition %s consumed: %#v", reset, node.TransitionActivations)
		}
	}
	if node.TransitionActivations["action_recorded"] != 1 || node.TransitionActivations["action_settled"] != 1 {
		t.Fatalf("handoff reset widened the click accounting bounds: %#v", node.TransitionActivations)
	}
}

func TestBrowserInteractionHandoffResetRejectsForeignActiveNode(t *testing.T) {
	plan := browserLoopTestPlan(t)
	state := &app.WorkflowState{
		Plan: plan, PlanDigest: workflowPlanDigest(plan), Status: app.WorkflowStatusRunning,
		ActiveNodeIDs: []app.WorkflowNodeID{"browser_result"},
		Nodes: map[app.WorkflowNodeID]app.WorkflowNodeState{
			"browser_result": {Status: app.WorkflowNodeActive, Stage: "snapshot_hidden"},
		},
	}
	run := app.AgentRun{Workflow: state}
	if err := resetBrowserWorkflowAfterHandoff(&run, "other_node", browserworkflow.BrowserAutomationProfile{}); err == nil {
		t.Fatal("foreign handoff node unexpectedly reset the persisted workflow")
	}
}

func TestBrowserSettleArgumentsCarryFrozenRegisteredDestinationKind(t *testing.T) {
	state := &app.WorkflowState{
		Browser: &app.BrowserWorkflowState{
			Target: app.BrowserTargetDescriptor{
				TargetKind:    app.BrowserTargetRegisteredDestination,
				CanonicalURL:  "https://example.com/",
				DestinationID: "example_app",
			},
		},
		ActiveNodeIDs: []app.WorkflowNodeID{"browser_result"},
		Nodes: map[app.WorkflowNodeID]app.WorkflowNodeState{
			"browser_result": {Stage: "settle_hidden"},
		},
	}

	args := (browserworkflow.BrowserInteractionLoopProfile{}).DirectStageArguments(state)
	if args["expected_url"] != "https://example.com/" ||
		args["target_kind"] != string(app.BrowserTargetRegisteredDestination) {
		t.Fatalf("registered destination settle args = %#v", args)
	}
}

func TestBrowserPostActionSettleAllowsNavigationAwayFromAcquisitionURL(t *testing.T) {
	state := &app.WorkflowState{
		Browser: &app.BrowserWorkflowState{Target: app.BrowserTargetDescriptor{
			TargetKind: app.BrowserTargetExplicitURL, CanonicalURL: "https://example.com/paginated-1.html",
		}},
		ActiveNodeIDs: []app.WorkflowNodeID{"browser_result"},
		Nodes: map[app.WorkflowNodeID]app.WorkflowNodeState{
			"browser_result": {
				Stage: browserworkflow.BrowserStageSettleAfterAction,
				OutcomeRefs: []app.ResourceRef{{Kind: "browser_snapshot", Ref: "snapshot_before", Attributes: map[string]string{
					"content_digest": "page-1", "session_generation": "7",
				}}},
			},
		},
	}

	args := (browserworkflow.BrowserInteractionLoopProfile{}).DirectStageArguments(state)
	if _, exists := args["expected_url"]; exists || args["require_url_stable"] != true ||
		args["allow_no_change"] != true || args["before_digest"] != "page-1" {
		t.Fatalf("post-action settle still binds the acquisition URL or lost stability checks: %#v", args)
	}
}

func TestBrowserVisibleSettleArgumentsUseVerifiedHiddenResultURL(t *testing.T) {
	state := &app.WorkflowState{
		Browser: &app.BrowserWorkflowState{
			Target: app.BrowserTargetDescriptor{
				TargetKind:    app.BrowserTargetRegisteredDestination,
				CanonicalURL:  "https://example.com/",
				DestinationID: "example_app",
			},
			Result: &app.BrowserResultEvidence{
				Target: app.BrowserTargetDescriptor{
					TargetKind:    app.BrowserTargetRegisteredDestination,
					CanonicalURL:  "https://workspace.example.com/home",
					DestinationID: "example_app",
				},
			},
		},
		ActiveNodeIDs: []app.WorkflowNodeID{"browser_result"},
		Nodes: map[app.WorkflowNodeID]app.WorkflowNodeState{
			"browser_result": {Stage: "settle_visible"},
		},
	}

	args := (browserworkflow.BrowserInteractionLoopProfile{}).DirectStageArguments(state)
	if args["expected_url"] != "https://workspace.example.com/home" ||
		args["target_kind"] != string(app.BrowserTargetRegisteredDestination) {
		t.Fatalf("visible settle args = %#v", args)
	}
}

func TestBrowserInteractionRetriesSnapshotThatChangedAfterSettle(t *testing.T) {
	for _, test := range []struct {
		name           string
		settledURL     string
		snapshotURL    string
		includeElement bool
	}{
		{
			name:           "route changed after settle",
			settledURL:     "https://example.com/before",
			snapshotURL:    "https://example.com/after",
			includeElement: true,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			plan := browserLoopTestPlan(t)
			initialRefs := []app.ResourceRef{{
				Kind: "browser_page", Ref: "page_1",
				Attributes: map[string]string{"url": test.settledURL, "state_digest": "settled"},
			}}
			state := &app.WorkflowState{
				Plan: plan, PlanDigest: workflowPlanDigest(plan), Status: app.WorkflowStatusRunning,
				Route: app.RouteDecision{
					Slots: app.RouteSlots{TargetKind: "url", TargetRef: "https://example.com/"},
				},
				Browser: &app.BrowserWorkflowState{Target: app.BrowserTargetDescriptor{
					TargetKind: app.BrowserTargetExplicitURL, CanonicalURL: "https://example.com/",
				}},
				ActiveNodeIDs: []app.WorkflowNodeID{"browser_result"},
				Nodes: map[app.WorkflowNodeID]app.WorkflowNodeState{
					"browser_result": {
						Status: app.WorkflowNodeActive, Stage: "snapshot_hidden",
						CurrentScope: plan.Nodes[0].InitialScope, ScopeRevision: 1,
						TransitionActivations: map[app.TransitionID]int{}, OutcomeRefs: initialRefs,
					},
				},
			}
			refs := []app.ResourceRef{
				{
					Kind: "browser_page", Ref: "page_1",
					Attributes: map[string]string{"url": test.snapshotURL},
				},
				{
					Kind: "browser_snapshot", Ref: "snapshot_1",
					Attributes: map[string]string{
						"digest": "digest_1", "content_digest": "content_1", "session_generation": "7", "presentation": "hidden",
					},
				},
			}
			if test.includeElement {
				refs = append(refs, app.ResourceRef{Kind: "browser_element", Ref: "snapshot_1:e1"})
			}
			outcome := app.ToolOutcome{
				ID: "outcome_snapshot", ToolCallID: "tc_snapshot", Tool: "browser.snapshot",
				NodeID: "browser_result", Status: "completed",
				Signals: []app.OutcomeSignal{app.OutcomeSignalSnapshotAvailable}, Refs: refs,
			}

			assessment := (browserworkflow.BrowserInteractionLoopProfile{}).Assess(state, outcome)
			if assessment.Status != app.AssessmentNeedsMoreEvidence ||
				assessment.ReasonCode != "settle_hidden" ||
				len(assessment.Signals) != 1 ||
				assessment.Signals[0] != app.OutcomeSignalHiddenSnapshotDrifted ||
				assessment.SelectedRefs == nil || len(assessment.SelectedRefs) != 0 {
				t.Fatalf("snapshot retry assessment = %#v", assessment)
			}
			run := app.AgentRun{Workflow: state}
			transitioned, err := applyWorkflowOutcome(&run, outcome, assessment)
			if err != nil {
				t.Fatal(err)
			}
			node := run.Workflow.Nodes["browser_result"]
			if !transitioned || node.Stage != "settle_hidden" || len(node.OutcomeRefs) != len(initialRefs) {
				t.Fatalf("snapshot retry persisted drifting evidence: transitioned=%t node=%#v", transitioned, node)
			}
		})
	}
}

func TestBrowserInteractionConsequentialWordsDoNotOverrideSemanticRouting(t *testing.T) {
	runtime, _, _, closeRuntime := newWorkflowE2ERuntime(t, nil)
	defer closeRuntime()
	for _, goal := range []string{
		"点击当前页面的删除账户按钮",
		"click Send on the current page",
		"点击当前页面的确认订单按钮",
	} {
		route := mustRouteIntent(t, runtime, goal)
		if route.Status != app.RouteMatched || len(route.CapabilityPath) != 2 || route.CapabilityPath[1] != app.CapabilityBrowserInteraction {
			t.Fatalf("consequential control words overrode semantic routing: goal=%q route=%#v", goal, route)
		}
	}
}

func TestWorkflowPromptContextKeepsStageAndProvidedToolList(t *testing.T) {
	stageContext := workflowprofile.StageContext{WorkflowID: app.WorkflowBrowserInteraction, Reason: "workflow_stage: act. Act on the latest snapshot."}
	tools := []app.ToolDefinition{{Name: "browser.snapshot"}, {Name: "browser.click"}, {Name: "browser.finish"}}
	prompt := appendWorkflowStepContext("WORKFLOW_STEP_REQUEST", stageContext, tools)
	for _, expected := range []string{"workflow_stage: act", "browser.snapshot", "browser.click", "browser.finish"} {
		if !strings.Contains(prompt, expected) {
			t.Fatalf("workflow prompt context lost %q: %s", expected, prompt)
		}
	}
}

func TestAdaptBrowserClickOutcomeClassifiesFailuresByTypedCodeWithProseFallback(t *testing.T) {
	for _, test := range []struct {
		name string
		call app.ToolCall
		want app.OutcomeSignal
	}{
		{
			// The typed code decides even when the redacted prose carries none
			// of the legacy marker words.
			name: "typed unsafe click code",
			call: app.ToolCall{Tool: "browser.click", Status: app.ToolCallStatusFailed, ErrorCode: string(app.ToolErrorUnsafeClickTarget), Error: "rejected"},
			want: app.OutcomeSignalUnsafeClickTarget,
		},
		{
			name: "typed stale snapshot code",
			call: app.ToolCall{Tool: "browser.click", Status: app.ToolCallStatusFailed, ErrorCode: string(app.ToolErrorSnapshotStale), Error: "rejected"},
			want: app.OutcomeSignalSnapshotStale,
		},
		{
			// Records persisted before ErrorCode existed still classify
			// through the documented prose fallback.
			name: "legacy record falls back to prose",
			call: app.ToolCall{Tool: "browser.click", Status: app.ToolCallStatusFailed, Error: "stale or unknown snapshot; take a new browser.snapshot"},
			want: app.OutcomeSignalSnapshotStale,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			outcome := workflowOutcomeAdapters[app.OutcomeAdapterBrowserClick](test.call, "browser_result")
			if len(outcome.Signals) != 1 || outcome.Signals[0] != test.want {
				t.Fatalf("click failure was misclassified: %#v", outcome.Signals)
			}
		})
	}
}

func TestUnsafeBrowserClickGroundingUsesTypedErrorCode(t *testing.T) {
	calls := []app.ToolCall{{
		Tool: "browser.click", Status: app.ToolCallStatusFailed,
		ErrorCode: string(app.ToolErrorUnsafeClickTarget), Error: "交互被拒绝",
	}}
	answer, ok := browserworkflow.GroundedAutomationSummary("点击当前页面的下一步", "fallback", calls)
	if !ok || answer != "页面交互已阻止：目标点击可能产生不允许的后果。" {
		t.Fatalf("typed unsafe click code was not grounded: %q ok=%v", answer, ok)
	}
}

func TestUnsafeBrowserClickGroundingOverridesEarlierTabEvidence(t *testing.T) {
	calls := []app.ToolCall{
		{Tool: "browser.list_tabs", Status: app.ToolCallStatusCompleted, Result: map[string]any{"pages": []any{map[string]any{"page_id": "page_1", "selected": true}}}},
		{Tool: "browser.click", Status: app.ToolCallStatusFailed, Error: `unsafe click target "Delete account" is outside browser.interaction revision 2`},
	}
	answer, ok := browserworkflow.GroundedAutomationSummary("点击当前页面的下一步", "fallback", calls)
	if !ok || answer != "页面交互已阻止：目标点击可能产生不允许的后果。" {
		t.Fatalf("unsafe click failure was hidden by earlier browser evidence: %q ok=%v", answer, ok)
	}
}

func browserLoopTestPlan(t *testing.T) app.WorkflowPlan {
	t.Helper()
	_, plan, err := (browserworkflow.BrowserInteractionLoopProfile{}).ResolveWithCapacity(app.RouteDecision{Slots: app.RouteSlots{
		Operation: app.RouteOperationInteract, Query: "点击下一步", TargetKind: "url", TargetRef: "https://example.com/",
	}}, "turn", workflowprofile.Capacity{CompactionBytes: 110000})
	if err != nil {
		t.Fatal(err)
	}
	return plan
}
