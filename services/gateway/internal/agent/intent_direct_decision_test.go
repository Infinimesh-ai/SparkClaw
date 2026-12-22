package agent

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/capability"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/configtest"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/modelrouter"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/semanticrouting"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
)

func TestIntentDecisionSchemaClosesTheThreeAnswersOverEligibleCandidates(t *testing.T) {
	graph, err := defaultWorkflowProfileRegistry().SemanticGraph(capability.MustDefaultCatalog())
	if err != nil {
		t.Fatal(err)
	}
	eligible := graph.EligibleCandidates(app.MessageSourceWeb)[:3]
	options := intentDecisionChatOptions(eligible, false)
	if options.StrictJSONSchema == nil || options.StrictJSONSchema.Name != "intent_routing_decision" {
		t.Fatalf("decision options are not a strict schema: %#v", options)
	}
	raw, err := json.Marshal(options.StrictJSONSchema.Schema)
	if err != nil {
		t.Fatal(err)
	}
	ids := `"enum":["` + eligible[0].ID + `","` + eligible[1].ID + `","` + eligible[2].ID + `"]`
	for _, want := range []string{
		`"properties":{"decision":{"enum":["route"],"type":"string"},"candidate_id":{` + ids,
		`"properties":{"decision":{"enum":["clarify"],"type":"string"},"candidate_ids":{"items":{` + ids + `,"type":"string"},"maxItems":2,"minItems":2,"type":"array"}}`,
		`"properties":{"decision":{"enum":["no_route"],"type":"string"}}`,
	} {
		if !bytes.Contains(raw, []byte(want)) {
			t.Fatalf("decision schema is missing %s:\n%s", want, raw)
		}
	}
	if bytes.Contains(raw, []byte("tree_score")) || bytes.Contains(raw, []byte("graph_revision")) {
		t.Fatalf("decision schema kept the scoring contract: %s", raw)
	}
}

func TestParseIntentDecisionRejectsMixedShapes(t *testing.T) {
	graph, err := defaultWorkflowProfileRegistry().SemanticGraph(capability.MustDefaultCatalog())
	if err != nil {
		t.Fatal(err)
	}
	eligible := graph.EligibleCandidates(app.MessageSourceWeb)
	first, second := eligible[0].ID, eligible[1].ID
	for _, content := range []string{
		`{"decision":"route","candidate_ids":["` + first + `"]}`,
		`{"decision":"clarify","candidate_id":"` + first + `","candidate_ids":["` + first + `","` + second + `"]}`,
		`{"decision":"no_route","candidate_id":"` + first + `"}`,
		`{"decision":"route","candidate_id":"` + first + `","reason":"x"}`,
		`{"decision":"route","candidate_id":"` + first + `"} {}`,
		`not json`,
	} {
		if decision, _, err := parseIntentDecision(content, eligible, false); err == nil {
			t.Fatalf("accepted %s as %#v", content, decision)
		}
	}
	decision, _, err := parseIntentDecision(`{"decision":"clarify","candidate_ids":["`+second+`","`+first+`"]}`, eligible, false)
	if err != nil || decision.Verdict != semanticrouting.VerdictAmbiguous || decision.Candidates[0].ID != second {
		t.Fatalf("clarify decision = %#v, %v", decision, err)
	}
}

func TestIntentDecisionCallsTheModelOnceWithoutRepairOrFallback(t *testing.T) {
	graph, err := defaultWorkflowProfileRegistry().SemanticGraph(capability.MustDefaultCatalog())
	if err != nil {
		t.Fatal(err)
	}
	eligible := graph.EligibleCandidates(app.MessageSourceWeb)[:2]
	tests := []struct {
		name        string
		response    string
		status      int
		wantVerdict semanticrouting.Verdict
		wantFailure string
	}{
		{name: "route", response: `{"decision":"route","candidate_id":"` + eligible[1].ID + `"}`, wantVerdict: semanticrouting.VerdictClear},
		{name: "no route", response: `{"decision":"no_route"}`, wantVerdict: semanticrouting.VerdictLow},
		{name: "invalid output", response: `{"decision":"route","candidate_id":"missing#x"}`, wantVerdict: semanticrouting.VerdictBlocked, wantFailure: "decision_output_invalid"},
		{name: "model failure", status: http.StatusServiceUnavailable, wantVerdict: semanticrouting.VerdictBlocked, wantFailure: "decision_call_failed"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
				var body map[string]any
				if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
					t.Error(err)
					return
				}
				calls.Add(1)
				kwargs, _ := body["chat_template_kwargs"].(map[string]any)
				if kwargs["enable_thinking"] != false {
					t.Errorf("decision call did not follow the profile's thinking switch: %#v", kwargs)
				}
				responseFormat, _ := body["response_format"].(map[string]any)
				jsonSchema, _ := responseFormat["json_schema"].(map[string]any)
				if jsonSchema["name"] != "intent_routing_decision" || jsonSchema["strict"] != true {
					t.Errorf("decision call omitted its strict schema: %#v", responseFormat)
				}
				messages, _ := body["messages"].([]any)
				user, _ := messages[len(messages)-1].(map[string]any)["content"].(string)
				if !strings.HasPrefix(user, "INTENT_ROUTING_DECISION_REQUEST") || !strings.HasSuffix(user, "Return the routing decision now.") {
					t.Errorf("decision request is not labelled: %q", user)
				}
				if test.status != 0 {
					w.WriteHeader(test.status)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]any{
					"choices": []map[string]any{{"message": map[string]string{"content": test.response}, "finish_reason": "stop"}},
				})
			}))
			defer server.Close()
			cfg := configtest.MustLoadDefault()
			cfg.Model.Mock = false
			cfg.Model.Fast.BaseURL = server.URL
			cfg.Model.Fast.Name = "sparkclaw-fast"
			cfg.Model.Fast.Model = "Qwen/Fast"
			st := store.NewMemoryStore()
			runtime := Runtime{store: st, models: modelrouter.New(cfg), semanticRouter: newSemanticIntentRouter(graph.CatalogRevision(), graph)}

			result := runtime.decideIntent(t.Context(), "session", "run", "owner question", treeRoutingPromptContext{}, app.MessageSourceWeb, eligible, false)
			if got := calls.Load(); got != 1 {
				t.Fatalf("decision model calls = %d, want 1", got)
			}
			if result.decision.Verdict != test.wantVerdict || result.failure != test.wantFailure {
				t.Fatalf("decision = %#v failure=%q", result.decision, result.failure)
			}
			if test.wantVerdict == semanticrouting.VerdictBlocked && result.decision.ReasonCode != "model_unavailable" {
				t.Fatalf("failed decision must reply model unavailable, got %q", result.decision.ReasonCode)
			}
			persisted := persistedIntentDecision(runtime.semanticRouter, result)
			if persisted.SchemaVersion != app.IntentDecisionSchemaVersion || persisted.FailureCode != test.wantFailure || persisted.Verdict != string(test.wantVerdict) {
				t.Fatalf("persisted decision = %#v", persisted)
			}
			recorded := testListModelCalls(st, "session", "run")
			if len(recorded) != 1 || recorded[0].Operation != "intent_decision" {
				t.Fatalf("decision model call record = %#v", recorded)
			}
		})
	}
}

// Only a provided task's no_route says what the request needs; every other
// source keeps the closed shape it had.
func TestIntentDecisionNeedsBelongToProvidedTasks(t *testing.T) {
	graph, err := defaultWorkflowProfileRegistry().SemanticGraph(capability.MustDefaultCatalog())
	if err != nil {
		t.Fatal(err)
	}
	eligible := graph.EligibleCandidates(app.MessageSourceWeb)
	const unserved = `{"decision":"no_route","needs":"send"}`
	if _, need, err := parseIntentDecision(unserved, eligible, true); err != nil || need != needSend {
		t.Fatalf("provided need = %q, %v", need, err)
	}
	if _, _, err := parseIntentDecision(unserved, eligible, false); err == nil {
		t.Fatal("another source accepted needs")
	}
	if _, _, err := parseIntentDecision(`{"decision":"route","candidate_id":"`+eligible[0].ID+`","needs":"send"}`, eligible, true); err == nil {
		t.Fatal("a route accepted needs")
	}
	plain, _ := json.Marshal(intentDecisionChatOptions(eligible, false).StrictJSONSchema.Schema)
	if strings.Contains(string(plain), "needs") {
		t.Fatal("the schema of other sources changed")
	}
}
