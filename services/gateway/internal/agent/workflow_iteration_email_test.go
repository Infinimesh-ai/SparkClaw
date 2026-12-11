package agent

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"testing"

	mailworkflow "github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/mail"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolspec"
)

// pagedEmailLister serves total matching mails in pages; the cursor is the
// index of the next mail.
type pagedEmailLister struct {
	mu       sync.Mutex
	total    int
	requests []string
}

func (l *pagedEmailLister) ListMailForOwner(_ context.Context, _, query, cursor string, limit int) (app.EmailListPage, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.requests = append(l.requests, query+"|"+cursor)
	start := 0
	if cursor != "" {
		start, _ = strconv.Atoi(cursor)
	}
	page := app.EmailListPage{}
	for index := start; index < l.total && index < start+limit; index++ {
		page.Messages = append(page.Messages, app.EmailListItem{ID: fmt.Sprintf("mail_%d", index), From: "alice@example.com", Subject: fmt.Sprintf("Report %d", index), ArrivedAt: "2026-12-01T00:00:00Z"})
	}
	if start+limit < l.total {
		page.NextCursor = strconv.Itoa(start + limit)
	}
	return page, nil
}

func TestEmailQueryPagesEveryCursorAndCountsInRuntime(t *testing.T) {
	runtime, st, session, closeRuntime := newWorkflowE2ERuntime(t, nil)
	defer closeRuntime()
	lister := &pagedEmailLister{total: 95}
	runtime.tools.WithEmailLister(lister)
	route := app.RouteDecision{
		SchemaVersion: app.RouteDecisionSchemaVersion, Status: app.RouteMatched, CatalogRevision: runtime.capabilities.Revision(),
		CapabilityPath: []app.CapabilityID{"email", app.CapabilityEmailQuery},
		Slots:          app.RouteSlots{Operation: app.RouteOperationSearch, Query: "我一共收到过几封 alice@example.com 的邮件"},
	}
	if err := runtime.capabilities.ValidateDecision(route); err != nil {
		t.Fatal(err)
	}
	dispatch, err := runtime.dispatchMatchedWorkflow(t.Context(), app.AgentRun{ID: app.NewID("run"), SessionID: session.ID}, route, app.ReturnRoute{Mode: app.ReturnToSource}, "turn-email-query")
	if err != nil {
		t.Fatal(err)
	}
	for _, definition := range dispatch.Tools {
		if definition.Name == toolspec.EmailList {
			properties, _ := workflowprofile.AnyMap(definition.InputSchema["properties"])
			if _, visible := properties["cursor"]; visible {
				t.Fatalf("the cursor must stay runtime-owned: %#v", properties)
			}
		}
	}
	run, _ := testGetRun(st, dispatch.Run.ID)
	node := run.Workflow.Nodes[mailworkflow.QueryNodeID]
	// The model step chooses only the filter; an invented cursor is dropped.
	call, approval, _, err := runtime.runToolPlan(t.Context(), session.ID, run.ID, toolPlan{
		Name: toolspec.EmailList, Args: map[string]any{"query": "alice@example.com", "cursor": "80"},
		WorkflowID: app.WorkflowEmailQuery, WorkflowNodeID: mailworkflow.QueryNodeID, ScopeRevision: node.ScopeRevision, Capability: app.ToolCapabilityEmailList,
	})
	if err != nil || approval != nil || call.Status != app.ToolCallStatusCompleted {
		t.Fatalf("first page: %#v %v", call, err)
	}
	profile := mailworkflow.QueryProfile{}
	apply := func(call app.ToolCall) {
		t.Helper()
		stored, _ := testGetRun(st, run.ID)
		outcome, err := adaptWorkflowOutcome(mustToolDefinition(t, runtime, toolspec.EmailList), call)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := applyWorkflowOutcome(&stored, outcome, profile.Assess(stored.Workflow, outcome)); err != nil {
			t.Fatal(err)
		}
		if _, err := runtime.saveRun(t.Context(), stored); err != nil {
			t.Fatal(err)
		}
		run = stored
	}
	apply(call)
	for page := 2; run.Workflow.Status == app.WorkflowStatusRunning; page++ {
		if page > 10 {
			t.Fatal("paging did not stop")
		}
		stageContext := profile.StageContext(run.Workflow)
		if _, err := runtime.materializeActiveWorkflowTools(t.Context(), run, runtime.workflowActorRef(run), &stageContext); err != nil {
			t.Fatal(err)
		}
		run, _ = testGetRun(st, run.ID)
		args, ok := workflowIterationDirectArguments(run.Workflow)
		if !ok {
			t.Fatalf("page %d should run directly: %#v", page, run.Workflow.Nodes[mailworkflow.QueryNodeID].Iteration)
		}
		node = run.Workflow.Nodes[mailworkflow.QueryNodeID]
		next, _, _, err := runtime.runToolPlan(t.Context(), session.ID, run.ID, toolPlan{
			Name: toolspec.EmailList, Args: args,
			WorkflowID: app.WorkflowEmailQuery, WorkflowNodeID: mailworkflow.QueryNodeID, ScopeRevision: node.ScopeRevision, Capability: app.ToolCapabilityEmailList,
		})
		if err != nil || next.Status != app.ToolCallStatusCompleted {
			t.Fatalf("page %d: %#v %v", page, next, err)
		}
		apply(next)
	}
	want := []string{"alice@example.com|", "alice@example.com|20", "alice@example.com|40", "alice@example.com|60", "alice@example.com|80"}
	if strings.Join(lister.requests, ",") != strings.Join(want, ",") {
		t.Fatalf("pages requested %q, want %q", lister.requests, want)
	}
	if run.Workflow.Status != app.WorkflowStatusSucceeded {
		t.Fatalf("paging should finish: %#v", run.Workflow.Status)
	}
	evidence := workflowIterationEvidence(run.Workflow)
	if !strings.Contains(evidence, "pages_total=5 succeeded=5") || !strings.Contains(evidence, "messages_matched=95") {
		t.Fatalf("runtime count evidence: %s", evidence)
	}
}

func mustToolDefinition(t *testing.T, runtime Runtime, name string) app.ToolDefinition {
	t.Helper()
	definition, ok := runtime.tools.Definition(name)
	if !ok {
		t.Fatalf("tool %s not registered", name)
	}
	return definition
}
