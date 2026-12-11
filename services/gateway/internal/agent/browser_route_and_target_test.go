package agent

import (
	"context"
	"fmt"
	"strings"
	"testing"

	browserworkflow "github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/browser"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/browserautomation"
)

// browserR4RouteState is a merged browser.interaction run sent to targetURL
// whose single node sits at stage with the given refs.
func browserR4RouteState(t *testing.T, targetURL, stage string, refs []app.ResourceRef) *app.WorkflowState {
	t.Helper()
	_, plan, err := (browserworkflow.BrowserInteractionProfile{}).ResolveWithCapacity(app.RouteDecision{Slots: app.RouteSlots{
		Operation: app.RouteOperationInteract, Query: "点击 More information",
		TargetKind: "url", TargetRef: targetURL,
	}}, "turn", workflowprofile.Capacity{CompactionBytes: 110000})
	if err != nil {
		t.Fatal(err)
	}
	return &app.WorkflowState{
		Plan: plan, PlanDigest: workflowPlanDigest(plan), Status: app.WorkflowStatusRunning,
		Route: app.RouteDecision{Slots: app.RouteSlots{Query: "点击 More information", TargetKind: "url", TargetRef: targetURL}},
		Browser: &app.BrowserWorkflowState{
			SchemaVersion: app.BrowserWorkflowStateSchemaVersion,
			Target:        app.BrowserTargetDescriptor{TargetKind: app.BrowserTargetExplicitURL, CanonicalURL: targetURL, QueryProvenance: app.BrowserQueryOwnerSupplied},
		},
		ActiveNodeIDs: []app.WorkflowNodeID{"browser_result"},
		Nodes: map[app.WorkflowNodeID]app.WorkflowNodeState{
			"browser_result": {
				Status: app.WorkflowNodeActive, Stage: stage, CurrentScope: plan.Nodes[0].InitialScope, ScopeRevision: 1,
				TransitionActivations: map[app.TransitionID]int{}, OutcomeRefs: refs,
			},
		},
	}
}

func browserRouteSnapshotOutcome(pageURL string) app.ToolOutcome {
	return app.ToolOutcome{
		ID: "outcome_snapshot", ToolCallID: "tc_snapshot", Tool: "browser.snapshot", NodeID: "browser_result", Status: app.ToolCallStatusCompleted,
		Signals: []app.OutcomeSignal{app.OutcomeSignalSnapshotAvailable},
		Refs: []app.ResourceRef{
			{Kind: "browser_page", Ref: "page_1", Attributes: map[string]string{"url": pageURL}},
			{Kind: "browser_snapshot", Ref: "snapshot_2", Attributes: map[string]string{
				"digest": "digest_2", "content_digest": "content_2", "session_generation": "7", "presentation": "hidden", "previous_snapshot_id": "snapshot_1",
			}},
			{Kind: "browser_element", Ref: "snapshot_2:e1:0123456789abcdef", Attributes: map[string]string{"snapshot_id": "snapshot_2", "role": "link", "name": "Domains"}},
		},
	}
}

// 2026-12-09 Mac retest: "打开 example.org，点击 More information" clicked a
// link to iana.org, the fresh snapshot loaded, and the run was blocked as
// browser_route_diverged because the page left the starting origin.
func TestBrowserInteractionR4AcceptsCrossSiteRouteReachedByAction(t *testing.T) {
	const iana = "https://www.iana.org/help/example-domains"
	settled := []app.ResourceRef{{Kind: "browser_page", Ref: "page_1", Attributes: map[string]string{"url": iana, "state_digest": "settled"}}}
	state := browserR4RouteState(t, "https://example.org/", browserworkflow.BrowserStageSnapshotAfterAction, settled)
	state.Browser.Actions = []app.BrowserActionRecord{{Operation: "click", ElementRef: "snapshot_1:e6:0123456789abcdef", Role: "link", AccessibleName: "More information..."}}

	assessment := (browserworkflow.BrowserInteractionProfile{}).Assess(state, browserRouteSnapshotOutcome(iana))
	if assessment.Status != app.AssessmentNeedsMoreEvidence || assessment.ReasonCode != browserworkflow.BrowserStageValidateTransition {
		t.Fatalf("snapshot after a cross-site link click must go on to validation, got %#v", assessment)
	}
	if got := state.Browser.Actions[0].RouteOrigin; got != "https://www.iana.org" {
		t.Fatalf("action route origin = %q", got)
	}
	if browserworkflow.BrowserPresentationURLMatchesRoute(state, iana) {
		t.Fatal("an unvalidated action's site must not count as the run's route")
	}
	browserworkflow.MarkLastBrowserActionValidated(state)
	if !browserworkflow.BrowserPresentationURLMatchesRoute(state, iana) || !browserworkflow.BrowserPresentationURLMatchesRoute(state, "https://www.iana.org/domains") {
		t.Fatal("the validated action's site must count as the run's route for the handed-off page")
	}
	if browserworkflow.BrowserPresentationURLMatchesRoute(state, "https://evil.example/") {
		t.Fatal("a third site must still diverge")
	}
	if got := browserworkflow.BrowserSafeResultURL(state.Browser.Target, iana+"?session=secret"); got != iana {
		t.Fatalf("result URL on another site = %q, want the live route without any query", got)
	}
}

// A page that leaves the target before any action is still a divergence.
func TestBrowserInteractionR4StillRejectsForeignSiteBeforeAnyAction(t *testing.T) {
	settled := []app.ResourceRef{{Kind: "browser_page", Ref: "page_1", Attributes: map[string]string{"url": "https://evil.example/", "state_digest": "settled"}}}
	state := browserR4RouteState(t, "https://example.org/", browserworkflow.BrowserStageSnapshotHidden, settled)
	assessment := (browserworkflow.BrowserInteractionProfile{}).Assess(state, browserRouteSnapshotOutcome("https://evil.example/"))
	if assessment.Status != app.AssessmentBlocked || assessment.ReasonCode != "browser_route_diverged" {
		t.Fatalf("a foreign page before any action must diverge, got %#v", assessment)
	}
}

// 2026-12-09 Mac retest: a Bing search URL redirected from bing.com to
// www.bing.com; that redirect stays on the owner's site.
func TestBrowserInteractionAcceptsSameSiteRedirect(t *testing.T) {
	state := browserR4RouteState(t, "https://bing.com/search?q=SparkClaw", browserworkflow.BrowserStageSnapshotHidden, nil)
	if !browserworkflow.BrowserPresentationURLMatchesRoute(state, "https://www.bing.com/search?q=SparkClaw&form=QBLH") {
		t.Fatal("same-site redirect was treated as divergence")
	}
	if browserworkflow.BrowserPresentationURLMatchesRoute(state, "https://bing.com.evil.example/search") || browserworkflow.BrowserPresentationURLMatchesRoute(state, "http://www.bing.com/search") {
		t.Fatal("another registrable domain or an https downgrade must diverge")
	}
	if got := browserworkflow.BrowserSafeResultURL(state.Browser.Target, "https://www.bing.com/search?q=SparkClaw&form=QBLH"); got != "https://www.bing.com/search?q=SparkClaw" {
		t.Fatalf("same-site result keeps the owner's own query, got %q", got)
	}
}

// The owner reads why the run stopped. browser_route_diverged is a workflow
// decision, so the reply must not say the browser is unavailable, and it
// never borrows the model-outage sentence.
func TestBrowserRouteDivergedOwnerTextIsTruthful(t *testing.T) {
	state := &app.WorkflowState{
		ActiveNodeIDs: []app.WorkflowNodeID{"browser_result"},
		Nodes: map[app.WorkflowNodeID]app.WorkflowNodeState{
			"browser_result": {LastAssessment: &app.NodeAssessment{ReasonCode: "browser_route_diverged"}},
		},
	}
	settleFailure := []app.ToolCall{{
		Tool: "browser.wait", WorkflowNodeID: "browser_result", Status: app.ToolCallStatusFailed,
		Error: "browser_route_diverged: browser left the frozen target site",
	}}
	for _, calls := range [][]app.ToolCall{nil, settleFailure} {
		zh := ownerBlockedWorkflowText(state, "打开 example.org，点击 More information", calls)
		if strings.Contains(zh, "浏览器暂时不可用") || strings.Contains(zh, "模型暂时不可用") || !strings.Contains(zh, "跳到了这次任务目标之外的网站") {
			t.Fatalf("route divergence reply is misleading: %q", zh)
		}
		en := ownerBlockedWorkflowText(state, "Open example.org and click More information", calls)
		if strings.Contains(en, "unavailable") || !strings.Contains(en, "outside this request's target") {
			t.Fatalf("English route divergence reply is misleading: %q", en)
		}
	}
	for code, want := range map[string]string{
		"browser_action_failed":       "这一步操作没有成功",
		"interaction_target_mismatch": "没能在网页上找到适合这一步的输入框或按钮",
		"interaction_loop_detected":   "重复操作了同一个控件",
	} {
		if got := blockedReasonSentence(code).zh; !strings.Contains(got, want) {
			t.Fatalf("%s owner sentence = %q", code, got)
		}
	}
}

func TestBrowserSnapshotOutcomeRecordsWhatEachControlAccepts(t *testing.T) {
	call := app.ToolCall{ID: "tc_snapshot", Tool: "browser.snapshot", Status: app.ToolCallStatusCompleted, Result: map[string]any{"snapshot": map[string]any{
		"snapshot_id": "snapshot_1", "page_id": "page_1", "url": "https://www.wikipedia.org/", "digest": "d", "content_digest": "c",
		"controls": []any{
			map[string]any{"ref": "snapshot_1:e57:a", "short_ref": "e57", "role": "combobox", "accessible_name": "Search language",
				"options": []any{map[string]any{"name": "English", "selected": true}}},
			map[string]any{"ref": "snapshot_1:e1:b", "short_ref": "e1", "role": "searchbox", "accessible_name": "Search Wikipedia"},
		},
	}}}
	outcome := workflowOutcomeAdapters[app.OutcomeAdapterBrowserSnapshot](call, "browser_result")
	accepts := map[string]string{}
	for _, ref := range outcome.Refs {
		if ref.Kind == "browser_element" {
			accepts[ref.Attributes["short_ref"]] = ref.Attributes["accepts"] + "/" + ref.Attributes["option_count"]
		}
	}
	if accepts["e57"] != "select,click/1" || accepts["e1"] != "type,click/0" {
		t.Fatalf("element accepts = %#v", accepts)
	}
	projection := workflowprofile.BrowserInteractionSnapshotProjection(call.Result.(map[string]any)["snapshot"].(map[string]any))
	if got := fmt.Sprint(workflowprofile.AnySlice(projection["controls"])[0].(map[string]any)["accepts"]); got != "[select click]" {
		t.Fatalf("model projection accepts = %s", got)
	}
}

func TestBrowserFormActionPlanRefusesOptionListForTyping(t *testing.T) {
	state := browserR4RouteState(t, "https://www.wikipedia.org/", browserworkflow.BrowserStageChooseAndAct, []app.ResourceRef{
		{Kind: "browser_snapshot", Ref: "snapshot_1", Attributes: map[string]string{"page_id": "page_1", "session_generation": "7", "page_generation": "3"}},
		{Kind: "browser_element", Ref: "snapshot_1:e57:a", Attributes: map[string]string{
			"snapshot_id": "snapshot_1", "page_id": "page_1", "short_ref": "e57", "role": "combobox", "name": "Search language", "option_count": "3", "accepts": "select,click",
		}},
		{Kind: "browser_element", Ref: "snapshot_1:e1:b", Attributes: map[string]string{
			"snapshot_id": "snapshot_1", "page_id": "page_1", "short_ref": "e1", "role": "searchbox", "name": "Search Wikipedia", "option_count": "0", "accepts": "type,click",
		}},
	})
	state.Route.Slots.Query = "在搜索框输入 SparkClaw"
	run := app.AgentRun{Workflow: state}
	plan := workflowprofile.ToolPlan{Name: "browser.type", Capability: app.ToolCapabilityBrowserFormType, WorkflowNodeID: "browser_result", Args: map[string]any{
		"uid": "snapshot_1:e57:a", "page_id": "page_1", "snapshot_id": "snapshot_1", "session_generation": "7", "page_generation": "3", "text": "SparkClaw",
	}}
	err := browserworkflow.ValidateFormActionPlan(run.Workflow, plan)
	if app.ToolErrorCodeFrom(err) != app.ToolErrorBrowserActionTargetMismatch || !strings.Contains(err.Error(), "e57") {
		t.Fatalf("typing into an option list was not refused as correctable: %v", err)
	}
	plan.Args["uid"] = "snapshot_1:e1:b"
	if err := browserworkflow.ValidateFormActionPlan(run.Workflow, plan); err != nil {
		t.Fatalf("typing into the search field was refused: %v", err)
	}
	schemas := browserworkflow.MaterializeFormDraftSchemas([]app.ToolDefinition{{Name: "browser.type", InputSchema: map[string]any{
		"properties": map[string]any{"uid": map[string]any{"type": "string"}},
	}}}, run.Workflow, "browser_result")
	if got := fmt.Sprint(schemas[0].InputSchema["properties"].(map[string]any)["uid"].(map[string]any)["enum"]); got != "[snapshot_1:e1:b]" {
		t.Fatalf("browser.type uid enum = %s", got)
	}
}

// A refused action returns to the action stage with an explanation, at most
// browserworkflow.BrowserActionTargetCorrectionLimit times; then the run stops honestly.
func TestBrowserInteractionR4CorrectsRefusedActionWithinBound(t *testing.T) {
	element := app.ResourceRef{Kind: "browser_element", Ref: "snapshot_1:e57:a", Attributes: map[string]string{
		"snapshot_id": "snapshot_1", "short_ref": "e57", "role": "combobox", "name": "Search language", "accepts": "select,click",
	}}
	state := browserR4RouteState(t, "https://www.wikipedia.org/", browserworkflow.BrowserStageChooseAndAct, []app.ResourceRef{
		{Kind: "browser_snapshot", Ref: "snapshot_1", Attributes: map[string]string{"page_id": "page_1"}}, element,
	})
	state.Browser.Actions = []app.BrowserActionRecord{{Operation: "click", Role: "searchbox", AccessibleName: "Search", Validated: true}}
	run := app.AgentRun{Workflow: state}
	for attempt := 1; attempt <= browserworkflow.BrowserActionTargetCorrectionLimit+1; attempt++ {
		call := app.ToolCall{
			ID: fmt.Sprintf("tc_type_%d", attempt), Tool: "browser.type", Status: app.ToolCallStatusBlocked,
			ErrorCode: string(app.ToolErrorBrowserActionTargetMismatch), Arguments: map[string]any{"uid": element.Ref, "snapshot_id": "snapshot_1"},
		}
		outcome := workflowOutcomeAdapters[app.OutcomeAdapterBrowserForm](call, "browser_result")
		assessment := (browserworkflow.BrowserInteractionProfile{}).Assess(run.Workflow, outcome)
		if attempt > browserworkflow.BrowserActionTargetCorrectionLimit {
			if assessment.Status != app.AssessmentBlocked || assessment.ReasonCode != "interaction_target_mismatch" {
				t.Fatalf("correction beyond the bound must stop, got %#v", assessment)
			}
			return
		}
		if assessment.Status != app.AssessmentNeedsMoreEvidence {
			t.Fatalf("attempt %d: refused action must return to the action stage, got %#v", attempt, assessment)
		}
		if _, err := applyWorkflowOutcome(&run, outcome, assessment); err != nil {
			t.Fatal(err)
		}
		node := run.Workflow.Nodes["browser_result"]
		if node.Stage != browserworkflow.BrowserStageChooseAndAct || node.TransitionActivations[browserworkflow.BrowserActionTargetCorrectedTransition] != attempt {
			t.Fatalf("attempt %d: node = %#v", attempt, node)
		}
		reason := (browserworkflow.BrowserInteractionProfile{}).StageContext(run.Workflow).Reason
		for _, want := range []string{"Runtime refused the previous choice", `combobox "Search language"`, "accepts only select,click", `click on searchbox "Search"`, "its next step is browser.type"} {
			if !strings.Contains(reason, want) {
				t.Fatalf("attempt %d: action stage context lacks %q: %s", attempt, want, reason)
			}
		}
	}
}

// End to end with the deterministic test model: the first choice types into
// the page's option list (the wikipedia failure); Runtime refuses it before
// the browser sees it, the action stage explains the refusal, and the
// corrected choice fills the search field.
func TestBrowserInteractionR4RecoversFromTypingIntoOptionList(t *testing.T) {
	filledRef := ""
	adapter := &fakeFormBrowserAdapter{}
	adapter.controls = func(a *fakeFormBrowserAdapter, snapshotID string) []any {
		search := map[string]any{
			"ref": snapshotID + ":e2:bbbbbbbbbbbbbbbb", "short_ref": "e2", "role": "combobox", "accessible_name": "Search Wikipedia",
			"visible": true, "enabled": true, "container": "search", "in_viewport": true, "fingerprint": "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
		}
		if strings.Contains(filledRef, ":e2:") {
			search["value"] = a.filled
		}
		return []any{map[string]any{
			"ref": snapshotID + ":e1:aaaaaaaaaaaaaaaa", "short_ref": "e1", "role": "combobox", "accessible_name": "Search language",
			"visible": true, "enabled": true, "container": "search", "in_viewport": true, "fingerprint": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
			"options": []any{map[string]any{"name": "English", "selected": true, "enabled": true}, map[string]any{"name": "Deutsch", "selected": false, "enabled": true}},
		}, search}
	}
	runtime, st, session, closeRuntime := newWorkflowE2ERuntime(t, func(cfg *testRuntimeConfig) {
		cfg.config.Tools.BrowserAutomation.Enabled = true
		cfg.browserAdapter = &recordingFillAdapter{fakeFormBrowserAdapter: adapter, filledRef: &filledRef}
		cfg.config.Model.Fast.ContextTokens = 262144
		cfg.config.Model.Deep.ContextTokens = 262144
	})
	defer closeRuntime()

	result, err := runtime.HandleMessage(context.Background(), session.ID, "在当前页面的搜索框输入 SparkClaw")
	if err != nil {
		t.Fatal(err)
	}
	calls := toolCallsForRun(testListToolCalls(st, session.ID), result.Run.ID)
	refused := 0
	for _, call := range calls {
		if call.Tool == "browser.type" && call.ErrorCode == string(app.ToolErrorBrowserActionTargetMismatch) {
			refused++
		}
	}
	if refused != 1 || strings.Join(adapter.actions, ",") != "browser.type" || !strings.Contains(filledRef, ":e2:") {
		t.Fatalf("expected one refused choice and one fill of the search field: refused=%d actions=%v filled=%q calls=%s", refused, adapter.actions, filledRef, workflowCallDebug(calls))
	}
	if result.Run.Workflow == nil || result.Run.Workflow.Status != app.WorkflowStatusSucceeded {
		t.Fatalf("corrected run did not complete: %#v message=%q calls=%s", result.Run.Workflow, result.Message.Content, workflowCallDebug(calls))
	}
}

// recordingFillAdapter remembers which control the browser actually filled.
type recordingFillAdapter struct {
	*fakeFormBrowserAdapter
	filledRef *string
}

func (a *recordingFillAdapter) Call(ctx context.Context, tool string, args map[string]any) (browserautomation.Result, error) {
	if tool == "browser.type" || tool == "browser.select" {
		*a.filledRef = workflowprofile.StringValue(args["uid"])
	}
	return a.fakeFormBrowserAdapter.Call(ctx, tool, args)
}
