package agent

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/storetest"
)

// newInternetSearchGatherInfo serves Info queries; a query containing a
// failing term answers with a server error.
func newInternetSearchGatherInfo(t *testing.T, failing string) (*httptest.Server, func() []string) {
	t.Helper()
	var mu sync.Mutex
	queries := []string{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/info/tokens/issue":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"epoch":           time.Now().UTC().Format("2006-01-02"),
				"issued_tokens":   []map[string]any{{"type": "info.basic", "token_mode": "internal_opaque", "token": "gather-token", "expires_at": time.Now().UTC().Add(time.Hour).Format(time.RFC3339)}},
				"quota_remaining": map[string]int{"info.basic": 9},
			})
		case "/v1/info/query":
			var request struct {
				Query string `json:"query"`
			}
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
				t.Fatal(err)
			}
			mu.Lock()
			queries = append(queries, request.Query)
			mu.Unlock()
			if failing != "" && strings.Contains(request.Query, failing) {
				w.WriteHeader(http.StatusInternalServerError)
				_ = json.NewEncoder(w).Encode(map[string]any{"status": "error", "error": map[string]any{"code": "upstream_failed", "message": "upstream failed"}})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"request_id": r.Header.Get("X-Request-Id"), "status": "ok",
				"answer_context": map[string]any{
					"summary":   "Evidence for " + request.Query,
					"key_facts": []map[string]any{{"claim": "FACT-" + request.Query, "confidence": "high", "sources": []string{"src-1"}}},
					"freshness": map[string]any{"status": "current", "staleness_risk": "low"},
				},
				"sources": []map[string]any{{"id": "src-1", "title": "Source for " + request.Query, "url": "https://example.com/" + strings.ReplaceAll(request.Query, " ", "-"), "source_type": "official_documentation", "retrieved_at": "2026-08-14T00:00:00Z", "authority_score": 0.9, "snippets": []string{"snippet for " + request.Query}}},
				"usage":   map[string]any{"cost_credits": 1, "token_type": "info.basic"},
			})
		default:
			t.Fatalf("unexpected Infinimesh path: %s", r.URL.Path)
		}
	}))
	return server, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), queries...)
	}
}

func newInternetSearchGatherRuntime(t *testing.T, info *httptest.Server) (Runtime, *store.MemoryStore, app.Session, func()) {
	t.Helper()
	return newWorkflowE2ERuntime(t, func(cfg *testRuntimeConfig) {
		cfg.config.Tools.Web.Search.Enabled = true
		infoCfg := &cfg.config.Plugins.Entries.InfinimeshInfo.Config
		infoCfg.BaseURL = info.URL
		infoCfg.LicenseID = "lic_test"
		infoCfg.LicenseKey = "ilk_v1.lic_test.test-key"
		infoCfg.MaxAttempts = 1
	})
}

func internetSearchNodeState(t *testing.T, st *store.MemoryStore, runID string) (app.WorkflowNode, app.WorkflowNodeState) {
	t.Helper()
	run, ok := testGetRun(st, runID)
	if !ok || run.Workflow == nil || len(run.Workflow.Plan.Nodes) != 1 {
		t.Fatalf("search run has no single-node workflow: %#v", run.Workflow)
	}
	node := run.Workflow.Plan.Nodes[0]
	return node, run.Workflow.Nodes[node.ID]
}

func TestInternetSearchFollowUpQueriesRenderEachQuery(t *testing.T) {
	info, queries := newInternetSearchGatherInfo(t, "")
	defer info.Close()
	runtime, st, session, closeRuntime := newInternetSearchGatherRuntime(t, info)
	defer closeRuntime()

	const request = "Search online for Rust and Go garbage collection"
	result, err := runtime.HandleMessage(t.Context(), session.ID, gatherScriptGoal(request,
		`call web.search {"query":"ignored"}`, `call web.search {"query":"Go garbage collector design"}`, "final sufficient"))
	if err != nil {
		t.Fatal(err)
	}
	got := queries()
	if len(got) != 2 || !strings.HasPrefix(got[0], request) || got[1] != "Go garbage collector design" {
		t.Fatalf("routed query then one follow-up expected: %#v", got)
	}
	node, state := internetSearchNodeState(t, st, result.Run.ID)
	if node.Gather == nil || !node.Gather.FrozenFirst || node.Gather.Caps[app.ToolCapabilityWebDiscovery] != internetSearchMaxQueries {
		t.Fatalf("revision 3 search node lacks its frozen gathering contract: %#v", node.Gather)
	}
	if state.Gather == nil || state.Gather.Verdict == nil || state.Gather.Verdict.Status != app.GatherSufficient || state.Gather.Calls[app.ToolCapabilityWebDiscovery] != 2 {
		t.Fatalf("judged verdict or call count missing: %#v", state.Gather)
	}
	summary := result.Run.Summary
	if !strings.Contains(summary, "搜索“"+got[0]+"”") || !strings.Contains(summary, "搜索“Go garbage collector design”") ||
		strings.Index(summary, got[0]) > strings.Index(summary, "Go garbage collector design") {
		t.Fatalf("both queries must render in order: %q", summary)
	}
	if strings.Contains(summary, "不完整") || strings.Contains(summary, "incomplete") {
		t.Fatalf("sufficient search added a gap statement: %q", summary)
	}
}

func TestInternetSearchFollowUpWithAddedTimeScopeIsRejected(t *testing.T) {
	info, queries := newInternetSearchGatherInfo(t, "")
	defer info.Close()
	runtime, st, session, closeRuntime := newInternetSearchGatherRuntime(t, info)
	defer closeRuntime()

	result, err := runtime.HandleMessage(t.Context(), session.ID, gatherScriptGoal("Search online for Rust garbage collection designs",
		`call web.search {"query":"ignored"}`, `call web.search {"query":"latest Rust GC 2026"}`, `call web.search {"query":"Rust tracing GC crates"}`, "final sufficient"))
	if err != nil {
		t.Fatal(err)
	}
	got := queries()
	if len(got) != 2 || got[1] != "Rust tracing GC crates" {
		t.Fatalf("the time-scoped follow-up must not reach Info: %#v", got)
	}
	rejected := 0
	for _, event := range storetest.MustListAudit(t, st, session.ID) {
		if event.Type == "workflow_gather.call_rejected" {
			rejected++
			if reason := stringValue(event.Fields["reason"]); !strings.Contains(reason, "2026") || !strings.Contains(reason, "latest") {
				t.Fatalf("rejection must name the added time scope: %q", reason)
			}
		}
	}
	if rejected != 1 {
		t.Fatalf("expected one audited rejection, got %d", rejected)
	}
	_, state := internetSearchNodeState(t, st, result.Run.ID)
	if state.Gather.Calls[app.ToolCapabilityWebDiscovery] != 2 || state.Gather.Duplicates != 1 {
		t.Fatalf("a rejection counts with duplicates and consumes no call budget: %#v", state.Gather)
	}
}

func TestInternetSearchFailedFollowUpKeepsEarlierResults(t *testing.T) {
	info, queries := newInternetSearchGatherInfo(t, "BROKEN")
	defer info.Close()
	runtime, st, session, closeRuntime := newInternetSearchGatherRuntime(t, info)
	defer closeRuntime()

	result, err := runtime.HandleMessage(t.Context(), session.ID, gatherScriptGoal("Search online for SparkClaw release notes",
		`call web.search {"query":"ignored"}`, `call web.search {"query":"SparkClaw BROKEN notes"}`, "final partial follow-up search"))
	if err != nil {
		t.Fatal(err)
	}
	if got := queries(); len(got) != 2 {
		t.Fatalf("expected the routed query and the failing follow-up: %#v", got)
	}
	run, _ := testGetRun(st, result.Run.ID)
	_, state := internetSearchNodeState(t, st, result.Run.ID)
	if run.Workflow.Status != app.WorkflowStatusSucceeded || state.Gather.Verdict == nil || state.Gather.Verdict.Status != app.GatherPartial {
		t.Fatalf("a failed follow-up must keep the first results: workflow=%s gather=%#v", run.Workflow.Status, state.Gather)
	}
	if !strings.Contains(result.Run.Summary, "FACT-Search online for SparkClaw release notes") || !strings.Contains(result.Run.Summary, "follow-up search") {
		t.Fatalf("answer must render the first results and close with the gap: %q", result.Run.Summary)
	}
}

func TestInternetSearchFollowUpTakesTheRoutedDate(t *testing.T) {
	state := &app.WorkflowState{Plan: app.WorkflowPlan{ProfileID: app.WorkflowBrowserInternetSearch, ProfileRevision: 3}}
	state.Route.Slots.Query = "今天杭州新闻 2026-12-09"
	args, rejection := browserInternetSearchProfile{}.GatherCallCheck(state, "web.search", map[string]any{"query": "杭州 交通 新闻", "max_results": 5})
	if rejection != "" || args["query"] != canonicalizeWebSearchQuery("杭州 交通 新闻", "2026-12-09") || args["max_results"] != 5 {
		t.Fatalf("follow-up must take the routed date: %#v %q", args, rejection)
	}
	for _, query := range []string{"杭州新闻 最新", "杭州新闻 2025年", "Hangzhou news this week", "杭州新闻 2026-11-30"} {
		if _, rejection := (browserInternetSearchProfile{}).GatherCallCheck(state, "web.search", map[string]any{"query": query}); rejection == "" && !strings.Contains(query, "今天") {
			t.Fatalf("query %q adds a time scope and must be rejected", query)
		}
	}
	if _, rejection := (browserInternetSearchProfile{}).GatherCallCheck(state, "web.search", map[string]any{"query": "今天 杭州 天气"}); rejection != "" {
		t.Fatalf("a term the request states is admitted: %q", rejection)
	}
	legacy := &app.WorkflowState{Plan: app.WorkflowPlan{ProfileID: app.WorkflowBrowserInternetSearch, ProfileRevision: 2}}
	if args, rejection := (browserInternetSearchProfile{}).GatherCallCheck(legacy, "web.search", map[string]any{"query": "2025"}); rejection != "" || args["query"] != "2025" {
		t.Fatalf("revision 2 calls are not checked: %#v %q", args, rejection)
	}
}

func TestInternetSearchRevision2PlanKeepsTheDirectQuery(t *testing.T) {
	route := app.RouteDecision{Status: app.RouteMatched, CapabilityPath: []app.CapabilityID{app.CapabilityBrowserInternetSearch}}
	route.Slots.Query = "Search online for SparkClaw 2026-12-09"
	_, plan, err := browserInternetSearchProfile{}.ResolveRevision(route, "turn-1", 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Nodes) != 1 || plan.Nodes[0].Gather != nil || len(plan.Nodes[0].ArgumentBindings) == 0 {
		t.Fatalf("revision 2 plan must keep its bound direct query: %#v", plan.Nodes)
	}
	_, current, err := browserInternetSearchProfile{}.ResolveRevision(route, "turn-1", 3)
	if err != nil {
		t.Fatal(err)
	}
	if current.Nodes[0].Gather == nil || len(current.Nodes[0].ArgumentBindings) != 0 {
		t.Fatalf("revision 3 plan must gather with model-written follow-ups: %#v", current.Nodes)
	}
}
