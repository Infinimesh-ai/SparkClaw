package agent

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/configtest"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/modelrouter"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
)

func TestSplitIntentRequestCallsOnceWithoutRepair(t *testing.T) {
	valid := `{"deferred":false,"business_span":"完善一下","delivery_mode":"current_route","delivery_object_kind":"business_result","object_span":"","provider_span":"","recipient_span":""}`
	cases := []struct {
		name      string
		responses []string
		calls     int32
		success   bool
	}{
		{"valid", []string{valid}, 1, true},
		{"invalid is not repaired", []string{`{"deferred":false}`, valid}, 1, false},
		{"invalid", []string{`{}`}, 1, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				var body map[string]any
				if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
					t.Error(err)
					return
				}
				messages, _ := json.Marshal(body["messages"])
				if strings.Contains(string(messages), "Semantic graph:") || strings.Contains(string(messages), "registered candidates") {
					t.Error("split prompt exposed scoring graph or contract")
				}
				responseFormat, _ := body["response_format"].(map[string]any)
				schema, _ := responseFormat["json_schema"].(map[string]any)
				if responseFormat["type"] != "json_schema" || schema["strict"] != true {
					t.Errorf("missing strict schema: %#v", responseFormat)
				}
				index := int(calls.Add(1)) - 1
				if index >= len(tc.responses) {
					index = len(tc.responses) - 1
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"choices": []map[string]any{{"message": map[string]string{"content": tc.responses[index]}}}})
			}))
			defer server.Close()
			cfg := configtest.MustLoadDefault()
			cfg.Model.Mock = false
			cfg.Model.Fast.BaseURL = server.URL
			cfg.Model.Fast.Name = "sparkclaw-fast"
			cfg.Model.Fast.Model = "Qwen/Fast"
			runtime := Runtime{store: store.NewMemoryStore(), models: modelrouter.New(cfg)}
			result, err := runtime.splitIntentRequest(t.Context(), "session", "run", "完善一下发给我", app.MessageSourceWeb, treeRoutingPromptContext{}, false, 5*time.Second)
			if (err == nil) != tc.success {
				t.Fatalf("error=%v result=%#v", err, result)
			}
			if calls.Load() != tc.calls {
				t.Fatalf("calls=%d want=%d", calls.Load(), tc.calls)
			}
			if tc.success && result.BusinessSpan != "完善一下" {
				t.Fatalf("result=%#v", result)
			}
		})
	}
}

// Models often escape Chinese curly quotes as ASCII quotes inside a JSON
// string. The verbatim check treats them as one character and takes the span
// from the owner's original text.
func TestSplitAcceptsCurlyQuotesWrittenAsASCII(t *testing.T) {
	text := "把标题改成“季度复盘”，然后发给我"
	runtime, calls := scriptedSplitRuntime(t, `{"deferred":false,"business_span":"把标题改成\"季度复盘\"","delivery_mode":"current_route","delivery_object_kind":"business_result","object_span":"","provider_span":"","recipient_span":""}`)
	result, err := runtime.splitIntentRequest(t.Context(), "session", "run", text, app.MessageSourceWeb, treeRoutingPromptContext{}, false, 5*time.Second)
	if err != nil || calls.Load() != 1 || result.BusinessSpan != "把标题改成“季度复盘”" {
		t.Fatalf("curly quote split = %#v err=%v calls=%d", result, err, calls.Load())
	}
	// Folding never makes up characters: a span that differs in anything but
	// the quote character still fails.
	if restored := restoreSplitQuotes(text, requestSplit{BusinessSpan: `把标题改成"季度总结"`}); restored.BusinessSpan != `把标题改成"季度总结"` {
		t.Fatalf("non-matching span was rewritten: %#v", restored)
	}
	// One folded span that maps to two different originals is left unchanged.
	ambiguous := `说“好”和“好"`
	if restored := restoreSplitQuotes(ambiguous, requestSplit{BusinessSpan: `"好"`}); restored.BusinessSpan != `"好"` {
		t.Fatalf("ambiguous span was rewritten: %#v", restored)
	}
	if restored := restoreSplitQuotes(ambiguous, requestSplit{BusinessSpan: `“好”`}); restored.BusinessSpan != `“好”` {
		t.Fatalf("verbatim span was changed: %#v", restored)
	}
}

// The prompt shows corner brackets, so spans come back with them; the owner's
// characters are restored and names lose their quotes.
func TestSplitRestoresCornerBracketQuotes(t *testing.T) {
	if got := splitPromptQuotes.Replace("把“甲”改成“乙”"); got != "把「甲」改成「乙」" {
		t.Fatalf("prompt quotes = %q", got)
	}
	text := "把“甲”改成“乙”，然后用微信发给“项目群”"
	runtime, _ := scriptedSplitRuntime(t, `{"deferred":false,"business_span":"把「甲」改成「乙」","delivery_mode":"explicit_external","delivery_object_kind":"business_result","object_span":"","provider_span":"微信","recipient_span":"「项目群」"}`)
	result, err := runtime.splitIntentRequest(t.Context(), "session", "run", text, app.MessageSourceWeb, treeRoutingPromptContext{}, false, 5*time.Second)
	if err != nil || result.BusinessSpan != "把“甲”改成“乙”" || result.RecipientSpan != "项目群" {
		t.Fatalf("corner quote split = %#v err=%v", result, err)
	}
}

func scriptedSplitRuntime(t *testing.T, responses ...string) (Runtime, *atomic.Int32) {
	t.Helper()
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		index := int(calls.Add(1)) - 1
		if index >= len(responses) {
			index = len(responses) - 1
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []map[string]any{{"message": map[string]string{"content": responses[index]}}}})
	}))
	t.Cleanup(server.Close)
	cfg := configtest.MustLoadDefault()
	cfg.Model.Mock = false
	cfg.Model.Fast.BaseURL = server.URL
	cfg.Model.Fast.Name = "sparkclaw-fast"
	cfg.Model.Fast.Model = "Qwen/Fast"
	return Runtime{store: store.NewMemoryStore(), models: modelrouter.New(cfg)}, &calls
}

// Separated business pieces that together with the target cover the request
// are scored as the joined business, exactly as safe as an ordinary split.
func TestExternalSendJoinsSeparatedBusinessPieces(t *testing.T) {
	text := "总结这份报告，通过微信发给张三，不要附带草稿"
	runtime, _ := scriptedSplitRuntime(t, `{"deferred":false,"business_span":"总结这份报告，不要附带草稿","delivery_mode":"explicit_external","delivery_object_kind":"business_result","object_span":"","provider_span":"微信","recipient_span":"张三"}`)
	result, err := runtime.splitIntentRequest(t.Context(), "session", "run", text, app.MessageSourceWeb, treeRoutingPromptContext{}, false, 5*time.Second)
	if err != nil || result.WholeRequest || result.BusinessSpan != "总结这份报告，不要附带草稿" || result.ProviderSpan != "微信" || result.RecipientSpan != "张三" {
		t.Fatalf("separated business was not joined: %#v %v", result, err)
	}
	// A joined business that drops or invents text is not accepted as joined.
	for _, business := range []string{"总结这份报告，附带草稿", "总结这份报告，不要附带草稿，加上封面"} {
		if _, ok := joinedBusinessExternalSplit(text, requestSplit{BusinessSpan: business, DeliveryMode: "explicit_external", DeliveryObjectKind: "business_result", ProviderSpan: "微信", RecipientSpan: "张三"}); ok {
			t.Fatalf("joined business %q was accepted", business)
		}
	}
}

// A constraint outside the business span used to fail the split and silently
// return an external send to this conversation. The whole request now stays the
// business, with the verbatim channel and recipient as the delivery target.
func TestExternalSendWithConstraintKeepsWholeRequest(t *testing.T) {
	for _, tc := range []struct{ text, output, provider, recipient string }{
		{"总结这份报告，通过微信发给张三，不要附带草稿",
			`{"deferred":false,"business_span":"总结这份报告","delivery_mode":"explicit_external","delivery_object_kind":"business_result","object_span":"","provider_span":"微信","recipient_span":"张三"}`, "微信", "张三"},
		{"Summarize this report and send it via email to Alice to review",
			`{"deferred":false,"business_span":"Summarize this report","delivery_mode":"explicit_external","delivery_object_kind":"business_result","object_span":"this report","provider_span":"email","recipient_span":"Alice"}`, "email", "Alice"},
	} {
		t.Run(tc.text, func(t *testing.T) {
			runtime, calls := scriptedSplitRuntime(t, tc.output)
			result, err := runtime.splitIntentRequest(t.Context(), "session", "run", tc.text, app.MessageSourceWeb, treeRoutingPromptContext{}, false, 5*time.Second)
			if err != nil || calls.Load() != 1 {
				t.Fatalf("err=%v calls=%d", err, calls.Load())
			}
			if !result.WholeRequest || result.BusinessSpan != tc.text || result.DeliveryMode != "explicit_external" ||
				result.DeliveryObjectKind != "business_result" || result.ProviderSpan != tc.provider || result.RecipientSpan != tc.recipient {
				t.Fatalf("constrained external send lost its business or target: %#v", result)
			}
			directive, err := splitDeliveryDirective(result)
			if err != nil || !directive.ExplicitExternal {
				t.Fatalf("whole request lost its external directive: %#v %v", directive, err)
			}
		})
	}
}

// External sends that cannot be kept whole must ask, never fall back to an
// ordinary reply in this conversation.
func TestIncompleteExternalSplitAsksInsteadOfReplyingHere(t *testing.T) {
	for _, tc := range []struct{ name, text, output string }{
		{"pure delivery with constraint", "通过微信把刚才的文件发给张三，不要带封面",
			`{"deferred":false,"business_span":"","delivery_mode":"explicit_external","delivery_object_kind":"conversation_file","object_span":"刚才的文件","provider_span":"微信","recipient_span":"张三"}`},
		{"invented recipient", "总结这份报告，通过微信发出去，不要附带草稿",
			`{"deferred":false,"business_span":"总结这份报告","delivery_mode":"explicit_external","delivery_object_kind":"business_result","object_span":"","provider_span":"微信","recipient_span":"李四"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runtime, _ := scriptedSplitRuntime(t, tc.output)
			result, err := runtime.splitIntentRequest(t.Context(), "session", "run", tc.text, app.MessageSourceWeb, treeRoutingPromptContext{}, false, 5*time.Second)
			if !errors.Is(err, errExternalRequestIncomplete) || result.WholeRequest {
				t.Fatalf("incomplete external send was not reported: %#v %v", result, err)
			}
		})
	}
	runtime, _ := scriptedSplitRuntime(t, `{}`)
	if _, err := runtime.splitIntentRequest(t.Context(), "session", "run", "完善一下发给我", app.MessageSourceWeb, treeRoutingPromptContext{}, false, 5*time.Second); err == nil || errors.Is(err, errExternalRequestIncomplete) {
		t.Fatalf("a non-external split failure became an external clarification: %v", err)
	}
}

func TestRouterAsksWhenExternalSplitIsIncomplete(t *testing.T) {
	runtime, st, session := defaultWorkflowRuntime(t)
	scripted, _ := scriptedSplitRuntime(t, `{"deferred":false,"business_span":"","delivery_mode":"explicit_external","delivery_object_kind":"conversation_file","object_span":"刚才的文件","provider_span":"微信","recipient_span":"张三"}`)
	runtime.models = scripted.models
	envelope := app.MessageRunContext{
		Source: app.MessageSourceContext{Kind: app.MessageSourceWeb}, OwnerID: session.OwnerID,
		Authorization: app.MessageAuthorization{PrincipalID: session.OwnerID},
		ReturnRoute:   app.ReturnRoute{Mode: app.ReturnToSource, SourceEndpointID: app.EndpointID("session:" + session.ID)},
	}
	testSaveRun(st, app.AgentRun{ID: "run_incomplete_external", SessionID: session.ID, StartedAt: time.Now().UTC(), MessageContext: &envelope})
	routing, err := runtime.routeIntent(t.Context(), session.ID, "run_incomplete_external", "通过微信把刚才的文件发给张三，不要带封面")
	if err != nil {
		t.Fatal(err)
	}
	if routing.Route.Status != app.RouteClarify || routing.Route.Reason != "delivery_split_unavailable" || routing.Delivery.ExplicitExternal {
		t.Fatalf("incomplete external send was not turned into a question: %#v", routing)
	}
}

// A page word read as a channel is not a delivery: the request names no
// send, so the split fails as an ordinary invalid split and the whole request
// enters routing, instead of stopping at "cannot tell the send target".
// The response is the one Qwen4 gave on 2026-12-13 (2 of 3 seeds).
func TestSplitDropsExternalDeliveryWhenTheRequestNamesNoSend(t *testing.T) {
	text := "打开 https://demo.example.net/ax-nav ，点击导航里的“设置”"
	runtime, _ := scriptedSplitRuntime(t, `{"business_span":"打开 https://demo.example.net/ax-nav ，点击导航里的","deferred":false,"delivery_mode":"explicit_external","delivery_object_kind":"business_result","object_span":"","provider_span":"设置","recipient_span":""}`)
	result, err := runtime.splitIntentRequest(t.Context(), "session", "run", text, app.MessageSourceWeb, treeRoutingPromptContext{}, false, 5*time.Second)
	if !errors.Is(err, errInvalidRequestSplit) || errors.Is(err, errExternalRequestIncomplete) {
		t.Fatalf("a delivery without a send must fail as an ordinary invalid split: result=%#v err=%v", result, err)
	}
	for _, sent := range []string{"总结这份报告，通过微信发出去", "Summarize report.md and email it to Alice", "用微信告诉张三会议改到三点", "Text Bob the summary"} {
		if !requestNamesDelivery(sent) {
			t.Fatalf("a real send was not recognized: %q", sent)
		}
	}
	for _, page := range []string{text, "打开设置页面，点击“通用”", "Open https://example.org and click Settings"} {
		if requestNamesDelivery(page) {
			t.Fatalf("a page request was read as a send: %q", page)
		}
	}
}
