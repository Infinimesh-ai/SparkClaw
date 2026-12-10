package agent

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	mcdworkflow "github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/mcd"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/modelrouter"
)

func TestMCDMenuNotesAreShownAndResolvedByOriginalConfigurationForm(t *testing.T) {
	f := &mcdFlowFixture{}
	runtime, st, session := newMCDFlowRuntime(t, f, true)
	note := "不要可乐，也不要冰"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request map[string]any
		_ = json.NewDecoder(r.Body).Decode(&request)
		name := mcdworkflow.McdMap(mcdworkflow.McdMap(request["response_format"])["json_schema"])["name"]
		response := `{"ranked_ids":["menu-1"],"unique_match":true}`
		if name == "mcd_order_intent_v1" {
			response = `{"items":[{"text":"麦辣鸡腿堡套餐","quantity":null,"notes":"` + note + `"}],"store_text":"","pickup_method_text":"","pickup_time_text":"","max_amount_text":""}`
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": response}}}})
	}))
	defer server.Close()
	cfg := agentTestConfig()
	cfg.Model.Mock, cfg.Model.Fast.BaseURL, cfg.Model.Fast.Model = false, server.URL, "menu-test"
	runtime.models = modelrouter.New(cfg)
	run, started := dispatchMCDTest(t, runtime, st, session, app.MessageSourceWeb)
	if len(started.Approvals) != 1 {
		t.Fatal("store confirmation missing")
	}
	configured := answerMCD(t, runtime, st, run, started.Approvals[0], app.ApprovalInputValues{"context": {"store": "3330613"}}, false)
	if len(configured.Approvals) != 1 || configured.Approvals[0].InputForm == nil {
		t.Fatal("configuration confirmation missing", configured.Run.Summary)
	}
	form := configured.Approvals[0].InputForm
	if len(form.Entries) != 1 || !strings.Contains(form.Entries[0].Summary, note) || !strings.Contains(form.Entries[0].Summary, "不另行应用备注") {
		t.Fatalf("original note and explicit selection semantics missing: %#v", form)
	}
	// The user can explicitly accept an official option despite the earlier
	// note, or choose the unchanged cancellation option shown beside it.
	confirmed := answerMCD(t, runtime, st, configured.Run, configured.Approvals[0], app.ApprovalInputValues{"item_1": {"group_1_0": "2001"}}, false)
	if len(confirmed.Approvals) != 1 || confirmed.Approvals[0].Tool != "mcd.purchase.commit" || !mcdworkflow.McdHasChoice(confirmed.Run.Workflow.MCDOrder.Lines[0].Selection, "_notes_confirmed") {
		t.Fatal("explicit configuration did not resume the original order", confirmed.Run.Summary)
	}
	for _, call := range confirmed.ToolCalls {
		if call.Tool == "mcd.cart.write" && call.Arguments["operation"] == "cart_add_configured" {
			for _, item := range mcdworkflow.McdRows(call.Arguments["items"]) {
				if item["_notes_confirmed"] != nil || item["_notes_matched"] != nil {
					t.Fatal("private note binding leaked into cart write", item)
				}
			}
		}
	}
}
