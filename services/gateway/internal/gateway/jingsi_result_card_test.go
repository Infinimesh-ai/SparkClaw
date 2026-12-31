package gateway

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/jingsiruntime"
)

func (f *jingSiFixture) card() map[string]any {
	f.Helper()
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		result := f.wait("succeeded")["result"].(map[string]any)
		if result["result_card_pending"] == nil {
			card, _ := result["result_card"].(map[string]any)
			return card
		}
	}
	f.Fatal("the result card stayed pending")
	return nil
}

func TestJingSiResultCardNamesTheRealSources(t *testing.T) {
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	defer slog.SetDefault(previous)
	model := &jingSiModel{prefer: []string{"browser.weather#read"}, pieces: []string{"杭州当天有雪。"}, card: `{"title":"杭州天气","summary":"查询了杭州的天气。","archive":true,"items":[
		{"kind":"event","statement":"用户计划2026年12月30日去杭州。","origin":"owner","subject":"用户","occurred_at":"2026-12-30","sources":[0,9]},
		{"kind":"fact","statement":"登录验证码是 493817。","origin":"owner","subject":"","occurred_at":"","sources":[]}]}`}
	f := newJingSiModelFixture(t, model, &jingSiWeather{})
	f.capabilities = []string{"delta", "result_card"}
	f.grantWeather()
	f.submit(jingSiWeatherGoal, &jingsiruntime.ContextPackage{ClientTimezone: "Asia/Shanghai"})
	card := f.card()
	raw, _ := json.Marshal(card)
	sources, items := card["sources"].([]any), card["items"].([]any)
	if len(sources) != 1 || sources[0].(map[string]any)["ref"] != "weather.lookup" || sources[0].(map[string]any)["kind"] != "tool" {
		t.Fatalf("sources = %s", raw)
	}
	if len(items) != 1 || items[0].(map[string]any)["occurred_at"] != "2026-12-29T16:00:00Z" || strings.Contains(string(raw), "493817") {
		t.Fatalf("items = %s", raw)
	}
	if text := logs.String(); strings.Contains(text, "杭州") || strings.Contains(text, "493817") {
		t.Fatalf("the log holds task content: %s", text)
	}
}

func TestJingSiResultCardNeedsReadableModelOutput(t *testing.T) {
	f := newJingSiModelFixture(t, &jingSiModel{prefer: []string{"conversation.answer#answer"}, pieces: []string{"好的。"}, card: "sorry"}, nil)
	f.capabilities = []string{"result_card"}
	f.submit("你好", nil)
	if card := f.card(); card != nil {
		t.Fatalf("card = %v", card)
	}
}

func TestJingSiResultCardLeavesOutWhatOnlyTheAnswerSays(t *testing.T) {
	model := &jingSiModel{prefer: []string{"conversation.answer#answer"}, pieces: []string{"验收组有 43 人。"}, card: `{"title":"验收组人数","summary":"回答了验收组的人数。","items":[
		{"kind":"fact","statement":"验收组有 43 人。","origin":"answer","subject":"","occurred_at":"","sources":[]},
		{"kind":"fact","statement":"官网说验收组有 43 人。","origin":"source","subject":"","occurred_at":"","sources":[0]}],"archive":true}`}
	f := newJingSiModelFixture(t, model, nil)
	f.capabilities = []string{"result_card"}
	f.submit("验收组有几个人？", nil)
	card := f.card()
	if card == nil || len(card["items"].([]any)) != 0 || card["archive"] != false {
		t.Fatalf("card = %v", card)
	}
}

func TestResultCardDecidesOnTheArchiveAfterTheItems(t *testing.T) {
	raw, err := json.Marshal(resultCardSchema())
	if err != nil {
		t.Fatal(err)
	}
	var schema struct {
		Required   []string        `json:"required"`
		Properties json.RawMessage `json:"properties"`
	}
	if err := json.Unmarshal(raw, &schema); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(schema.Required, " "); got != "title summary items archive" {
		t.Fatalf("required = %s", got)
	}
	items, archive := bytes.Index(schema.Properties, []byte(`"items":{"`)), bytes.LastIndex(schema.Properties, []byte(`"archive":`))
	if items < 0 || archive < items {
		t.Fatalf("the model is asked for archive before items: %s", schema.Properties)
	}
}

func TestCardSources(t *testing.T) {
	at := time.Date(2026, 12, 22, 8, 0, 0, 0, time.UTC)
	call := func(run, tool string, status app.ToolCallStatus, arguments map[string]any, result any) app.ToolCall {
		return app.ToolCall{RunID: run, Tool: tool, Status: status, Arguments: arguments, Result: result, StartedAt: at}
	}
	done := app.ToolCallStatusCompleted
	sources := cardSourcesOf("run", []app.ToolCall{
		call("run", "web.search", done, nil, map[string]any{"results": []any{
			map[string]any{"title": "News", "url": "https://user:secret@example.com/a#top"}, map[string]any{"title": "Bad", "url": "javascript:alert(1)"},
		}}),
		call("run", "web.search", app.ToolCallStatusFailed, nil, map[string]any{"url": "https://failed.example"}),
		call("other", "web.search", done, nil, map[string]any{"url": "https://other.example"}),
		call("run", "files.read", done, map[string]any{"path": "notes/plan.md"}, map[string]any{"path": "/Users/owner/notes/plan.md"}),
		call("run", "observation.read", done, nil, nil),
		call("run", "weather.lookup", done, nil, map[string]any{"url": "https://weather.example"}),
	})
	want := []jingsiruntime.ResultCardSource{
		{Kind: "web", Title: "News", Ref: "https://example.com/a", FetchedAt: at},
		{Kind: "file", Ref: "notes/plan.md", FetchedAt: at},
		{Kind: "tool", Ref: "weather.lookup", FetchedAt: at},
	}
	got, _ := json.Marshal(sources)
	expected, _ := json.Marshal(want)
	if string(got) != string(expected) {
		t.Fatalf("sources = %s, want %s", got, expected)
	}
}
