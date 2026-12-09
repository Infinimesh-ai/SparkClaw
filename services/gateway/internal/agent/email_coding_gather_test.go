package agent

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/modelrouter"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/policy"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/storetest"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub"
)

// matchingEmailLister serves the mails whose sender or subject contains the
// query, in pages; the cursor is the index of the next match.
type matchingEmailLister struct {
	mu       sync.Mutex
	mails    []app.EmailListItem
	requests []string
}

func (l *matchingEmailLister) ListMailForOwner(_ context.Context, _, query, cursor string, limit int) (app.EmailListPage, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.requests = append(l.requests, query+"|"+cursor)
	matches := []app.EmailListItem{}
	for _, mail := range l.mails {
		if query == "" || strings.Contains(strings.ToLower(mail.From+" "+mail.Subject), strings.ToLower(query)) {
			matches = append(matches, mail)
		}
	}
	start, _ := strconv.Atoi(cursor)
	page := app.EmailListPage{}
	for index := start; index < len(matches) && index < start+limit; index++ {
		page.Messages = append(page.Messages, matches[index])
	}
	if start+limit < len(matches) {
		page.NextCursor = strconv.Itoa(start + limit)
	}
	return page, nil
}

func (l *matchingEmailLister) queries() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.requests...)
}

func newMatchingEmailLister(count int) *matchingEmailLister {
	lister := &matchingEmailLister{}
	for index := 0; index < count; index++ {
		lister.mails = append(lister.mails, app.EmailListItem{ID: fmt.Sprintf("mail_%d", index), From: "Alice Zhang <alice.zhang@corp.example>", Subject: fmt.Sprintf("Weekly report %d", index), ArrivedAt: "2026-12-01T00:00:00Z"})
	}
	return lister
}

func runEmailQueryForTest(t *testing.T, runtime Runtime, st *store.MemoryStore, session app.Session, request, goal string) app.AgentRun {
	t.Helper()
	route := app.RouteDecision{
		SchemaVersion: app.RouteDecisionSchemaVersion, Status: app.RouteMatched, CatalogRevision: runtime.capabilities.Revision(),
		CapabilityPath: []app.CapabilityID{"email", app.CapabilityEmailQuery},
		Slots:          app.RouteSlots{Operation: app.RouteOperationSearch, Query: request},
	}
	if err := runtime.capabilities.ValidateDecision(route); err != nil {
		t.Fatal(err)
	}
	profile := emailQueryProfile{}
	intent, plan, err := profile.Resolve(route, "turn-email-gather")
	if err != nil {
		t.Fatal(err)
	}
	freezeWorkflowGatherCaps(&plan, runtime.profiles.capacity)
	workflow := newWorkflowState(route, app.ReturnRoute{Mode: app.ReturnToSource}, intent, plan)
	if err := prepareWorkflowState(profile, workflow); err != nil {
		t.Fatal(err)
	}
	run, err := st.SaveRun(t.Context(), app.AgentRun{ID: app.NewID("run"), SessionID: session.ID, State: "running", StartedAt: time.Now().UTC(), Workflow: workflow})
	if err != nil {
		t.Fatal(err)
	}
	if _, handled, err := runtime.resumeMatchedWorkflow(t.Context(), run, goal, nil, "test.email_gather"); err != nil || !handled {
		t.Fatalf("resume: %v %v", handled, err)
	}
	stored, _ := testGetRun(st, run.ID)
	return stored
}

func TestEmailQueryTriesAnotherFilterAfterZeroMatches(t *testing.T) {
	runtime, st, session, closeRuntime := newWorkflowE2ERuntime(t, nil)
	defer closeRuntime()
	lister := newMatchingEmailLister(25)
	runtime.tools.WithEmailLister(lister)

	const request = "我一共收到过几封 alice@example.com 的邮件"
	run := runEmailQueryForTest(t, runtime, st, session, request, gatherScriptGoal(request,
		`call email.list {"query":"alice@example.com"}`, `call email.list {"query":"Alice Zhang"}`, "final sufficient"))
	requests := lister.queries()
	if len(requests) < 3 || requests[0] != "alice@example.com|" || requests[1] != "Alice Zhang|" {
		t.Fatalf("expected the zero-match filter, then the other filter's pages: %q", requests)
	}
	for _, request := range requests[2:] {
		if !strings.HasPrefix(request, "Alice Zhang|") || strings.HasSuffix(request, "|") {
			t.Fatalf("later pages must continue the second filter with its cursor: %q", requests)
		}
	}
	state := run.Workflow.Nodes[emailQueryNodeID]
	if run.Workflow.Status != app.WorkflowStatusSucceeded || state.Gather == nil || state.Gather.Rounds != 1 ||
		state.Gather.Verdict == nil || state.Gather.Verdict.Reason != app.GatherReasonStructural || state.Gather.Calls[app.ToolCapabilityEmailList] != 2 {
		t.Fatalf("a matching second listing ends the node structurally: workflow=%s gather=%#v", run.Workflow.Status, state.Gather)
	}
	if evidence := workflowIterationEvidence(run.Workflow); !strings.Contains(evidence, "messages_matched=25") {
		t.Fatalf("the count must come from the second listing only: %s", evidence)
	}
}

func TestEmailQueryWithMatchesEndsWithoutJudgment(t *testing.T) {
	runtime, st, session, closeRuntime := newWorkflowE2ERuntime(t, nil)
	defer closeRuntime()
	lister := newMatchingEmailLister(25)
	runtime.tools.WithEmailLister(lister)

	const request = "我一共收到过几封 Alice Zhang 的邮件"
	run := runEmailQueryForTest(t, runtime, st, session, request, gatherScriptGoal(request,
		`call email.list {"query":"Alice Zhang"}`, `call email.list {"query":"never"}`, "final sufficient"))
	for _, request := range lister.queries() {
		if !strings.HasPrefix(request, "Alice Zhang|") {
			t.Fatalf("a listing with matches must not be judged or refiltered: %q", lister.queries())
		}
	}
	state := run.Workflow.Nodes[emailQueryNodeID]
	if run.Workflow.Status != app.WorkflowStatusSucceeded || state.Gather == nil || state.Gather.Rounds != 0 ||
		state.Gather.Verdict == nil || state.Gather.Verdict.Reason != app.GatherReasonStructural || len(state.Gather.Past) != 0 {
		t.Fatalf("pages of one listing are gathered as a whole: workflow=%s gather=%#v", run.Workflow.Status, state.Gather)
	}
	if evidence := workflowIterationEvidence(run.Workflow); !strings.Contains(evidence, "messages_matched=25") {
		t.Fatalf("runtime count evidence: %s", evidence)
	}
}

func TestEmailQueryZeroMatchesTwiceEndsAtTheFilterCap(t *testing.T) {
	runtime, st, session, closeRuntime := newWorkflowE2ERuntime(t, nil)
	defer closeRuntime()
	lister := newMatchingEmailLister(3)
	runtime.tools.WithEmailLister(lister)

	const request = "我收到过 bob@example.com 的邮件吗"
	run := runEmailQueryForTest(t, runtime, st, session, request, gatherScriptGoal(request,
		`call email.list {"query":"bob@example.com"}`, `call email.list {"query":"Bob"}`, `call email.list {"query":"Robert"}`, "final sufficient"))
	if got := lister.queries(); strings.Join(got, ",") != "bob@example.com|,Bob|" {
		t.Fatalf("at most two filters may run: %q", got)
	}
	state := run.Workflow.Nodes[emailQueryNodeID]
	if run.Workflow.Status != app.WorkflowStatusSucceeded || state.Gather == nil || state.Gather.Verdict == nil ||
		state.Gather.Verdict.Status != app.GatherPartial || state.Gather.Verdict.Reason != app.GatherReasonExhausted {
		t.Fatalf("two empty listings end at the cap with the evidence kept: workflow=%s gather=%#v", run.Workflow.Status, state.Gather)
	}
}

func TestEmailQueryRevisionsDeclareTheirPlans(t *testing.T) {
	route := app.RouteDecision{Status: app.RouteMatched, CapabilityPath: []app.CapabilityID{"email", app.CapabilityEmailQuery}, Slots: app.RouteSlots{Operation: app.RouteOperationSearch, Query: "count mail"}}
	_, legacy, err := emailQueryProfile{}.ResolveRevision(route, "turn-1", 1)
	if err != nil || legacy.ProfileRevision != 1 || legacy.Nodes[0].Gather != nil || legacy.Budget.MaxToolCalls != emailQueryMaxPages+2 {
		t.Fatalf("revision 1 keeps its single filter: %#v %v", legacy, err)
	}
	_, current, err := emailQueryProfile{}.Resolve(route, "turn-1")
	if err != nil {
		t.Fatal(err)
	}
	gather := current.Nodes[0].Gather
	if current.ProfileRevision != 2 || gather == nil || gather.Round == nil || gather.Round.Stage != emailQueryStage || gather.MaxActions != emailQueryMaxFilters {
		t.Fatalf("revision 2 gathers one listing per round: %#v", current.Nodes[0])
	}
	freezeWorkflowGatherCaps(&current, workflowCapacity{CompactionBytes: 114278, MaxObservationBytes: 228556, EnvelopeBytes: 57139})
	if err := validateNodeGather(current.Nodes[0]); err != nil {
		t.Fatalf("revision 2 node must validate: %v", err)
	}
}

func newCodingAgentGatherRuntime(t *testing.T, executed *[]string) (Runtime, *store.MemoryStore, app.Session, func()) {
	t.Helper()
	cfg := agentTestConfig()
	st := store.NewMemoryStore()
	hub := toolhub.New(cfg, st)
	register := func(local, remote string, risk app.RiskLevel, approval bool) toolhub.DynamicToolRegistration {
		return toolhub.DynamicToolRegistration{
			Definition: codingAgentTestTool(local, risk, approval), RemoteName: remote,
			Execute: func(context.Context, map[string]any, string, string) (toolhub.Result, error) {
				*executed = append(*executed, remote)
				return toolhub.Result{Output: map[string]any{"items": []any{map[string]any{"id": "task_1", "title": "Write unit tests", "status": remote}}}}, nil
			},
		}
	}
	if err := hub.ReplaceDynamicTools("fixture", []toolhub.DynamicToolRegistration{
		register("mcp.happy-tasks.list_tasks", "list_tasks", app.RiskRead, false),
		register("mcp.happy-tasks.get_task", "get_task", app.RiskRead, false),
		register("mcp.happy-tasks.create_task", "create_task", app.RiskReversible, true),
	}); err != nil {
		t.Fatal(err)
	}
	runtime := NewRuntime(st, hub, policy.New(cfg), modelrouter.New(cfg), nil)
	return runtime, st, storetest.MustCreateSession(t, st, "coding gather"), func() { hub.Close() }
}

func TestCodingAgentReadCallsReadOnlyToolsInTurn(t *testing.T) {
	executed := []string{}
	runtime, st, session, closeRuntime := newCodingAgentGatherRuntime(t, &executed)
	defer closeRuntime()

	result, err := runtime.HandleMessage(t.Context(), session.ID, gatherScriptGoal("列出 Happy Team 里的编码任务",
		`call mcp.happy-tasks.list_tasks {}`, `call mcp.happy-tasks.get_task {}`, "final sufficient"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(executed, ",") != "list_tasks,get_task" {
		for _, event := range storetest.MustListAudit(t, st, session.ID) {
			t.Logf("audit %s %s %v", event.Type, event.Summary, event.Fields)
		}
		t.Fatalf("expected two read-only calls in turn: %#v", executed)
	}
	run, _ := testGetRun(st, result.Run.ID)
	node := run.Workflow.Plan.Nodes[0]
	state := run.Workflow.Nodes[node.ID]
	if run.Workflow.Plan.ProfileID != app.WorkflowCodingAgentManage || run.Workflow.Status != app.WorkflowStatusSucceeded ||
		node.Gather == nil || len(node.AllowedRisks) != 1 || node.AllowedRisks[0] != app.RiskRead {
		t.Fatalf("a coding read gathers over read-only tools: workflow=%#v", run.Workflow)
	}
	if state.Gather == nil || state.Gather.Verdict == nil || state.Gather.Verdict.Status != app.GatherSufficient || state.Gather.Calls[app.ToolCapabilityMCPExternal] != 2 {
		t.Fatalf("judged verdict or call count missing: %#v", state.Gather)
	}
	if approvals := storetest.MustListApprovals(t, st, ""); len(approvals) != 0 {
		t.Fatalf("a read request created approvals: %#v", approvals)
	}
}

func TestCodingAgentReadCannotReachMutatingTools(t *testing.T) {
	executed := []string{}
	runtime, st, session, closeRuntime := newCodingAgentGatherRuntime(t, &executed)
	defer closeRuntime()

	result, err := runtime.HandleMessage(t.Context(), session.ID, gatherScriptGoal("列出 Happy Team 里的编码任务",
		`call mcp.happy-tasks.list_tasks {}`, `call mcp.happy-tasks.create_task {}`, "final sufficient"))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range executed {
		if name == "create_task" {
			t.Fatalf("a read request ran a mutating tool: %#v", executed)
		}
	}
	if approvals := storetest.MustListApprovals(t, st, ""); len(approvals) != 0 {
		t.Fatalf("a read request queued an approval: %#v", approvals)
	}
	if result.Run.Workflow == nil || len(executed) == 0 || executed[0] != "list_tasks" {
		t.Fatalf("the first read must still run: %#v %#v", executed, result.Run.Workflow)
	}
}

func TestCodingAgentInteractStaysASingleCall(t *testing.T) {
	route := app.RouteDecision{Status: app.RouteMatched, CapabilityPath: []app.CapabilityID{"coding", app.CapabilityCodingAgentManage}, Slots: app.RouteSlots{Operation: app.RouteOperationInteract, Query: "create a task"}}
	_, plan, err := codingAgentManageProfile{}.Resolve(route, "turn-1")
	if err != nil || plan.ProfileRevision != 3 || plan.Nodes[0].Gather != nil || len(plan.Nodes[0].AllowedRisks) != 3 {
		t.Fatalf("interact requests stay single approved calls: %#v %v", plan.Nodes[0], err)
	}
	route.Slots.Operation = app.RouteOperationRead
	_, legacy, err := codingAgentManageProfile{}.ResolveRevision(route, "turn-1", 2)
	if err != nil || legacy.ProfileRevision != 2 || legacy.Nodes[0].Gather != nil {
		t.Fatalf("revision 2 reads keep the single call: %#v %v", legacy.Nodes[0], err)
	}
}
