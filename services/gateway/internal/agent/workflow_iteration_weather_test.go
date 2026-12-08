package agent

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

func newIterationWeatherInfo(t *testing.T, failing map[string]bool) (*httptest.Server, func() []string) {
	t.Helper()
	var mu sync.Mutex
	requested := []string{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/info/tokens/issue":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"epoch":           time.Now().UTC().Format("2006-01-02"),
				"issued_tokens":   []map[string]any{{"type": "info.basic", "token_mode": "internal_opaque", "token": "weather-token", "expires_at": time.Now().UTC().Add(time.Hour).Format(time.RFC3339)}},
				"quota_remaining": map[string]int{"info.basic": 99},
			})
		case "/v1/info/weather":
			var request struct {
				Location struct {
					Name string `json:"name"`
				} `json:"location"`
			}
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
				t.Error(err)
			}
			mu.Lock()
			requested = append(requested, request.Location.Name)
			mu.Unlock()
			daily := []map[string]any{{"date": "2026-07-29", "temp_min_c": 27.0, "temp_max_c": 35.0, "condition": "partly_cloudy", "precipitation_probability_percent": 20}}
			if failing[request.Location.Name] {
				daily = nil
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"request_id": r.Header.Get("X-Request-Id"), "status": "ok",
				"weather": map[string]any{
					"provider": "caiyun_weather", "location": map[string]any{"lat": 1.0, "lon": 1.0, "name": request.Location.Name},
					"timezone": "Asia/Shanghai", "observed_at": "2026-07-29T05:00:00Z",
					"current": map[string]any{"temp_c": 31.2, "apparent_temp_c": 33.0, "condition": "partly_cloudy", "humidity_percent": 62, "wind_speed_kph": 12.6, "precipitation_mm_h": 0},
					"hourly":  []map[string]any{{"time": "2026-07-29T06:00:00Z", "temp_c": 32.0, "condition": "partly_cloudy", "precipitation_probability_percent": 10}},
					"daily":   daily,
				},
				"sources": []map[string]any{{"id": "src", "source_type": "weather", "provider": "caiyun_weather", "retrieved_at": "2026-07-29T05:00:01Z"}},
				"usage":   map[string]any{"cost_credits": 1, "token_type": "info.basic", "cache_hit": false},
			})
		default:
			t.Errorf("unexpected Infinimesh path: %s", r.URL.Path)
		}
	}))
	return server, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), requested...)
	}
}

func newIterationWeatherRuntime(t *testing.T, info *httptest.Server) (Runtime, app.Session, func()) {
	runtime, _, session, closeRuntime := newWorkflowE2ERuntime(t, func(cfg *testRuntimeConfig) {
		cfg.config.Tools.Web.Search.Enabled = true
		infoCfg := &cfg.config.Plugins.Entries.InfinimeshInfo.Config
		infoCfg.BaseURL = info.URL
		infoCfg.LicenseID = "lic_test"
		infoCfg.LicenseKey = "ilk_v1.lic_test.test-key"
		infoCfg.MaxAttempts = 1
	})
	return runtime, session, closeRuntime
}

func TestWeatherIterationRendersOneCardPerNamedPlace(t *testing.T) {
	info, requested := newIterationWeatherInfo(t, nil)
	defer info.Close()
	runtime, session, closeRuntime := newIterationWeatherRuntime(t, info)
	defer closeRuntime()

	result, err := runtime.HandleMessage(context.Background(), session.ID, "北京和上海明天的天气")
	if err != nil {
		t.Fatal(err)
	}
	if got := requested(); !slices.Equal(got, []string{"北京", "上海"}) {
		t.Fatalf("each named place should be read once in order, got %q", got)
	}
	tools := []string{}
	for _, call := range result.ToolCalls {
		tools = append(tools, call.Tool)
	}
	if !slices.Equal(tools, []string{"weather.lookup", "media.render_weather_card", "weather.lookup", "media.render_weather_card"}) {
		t.Fatalf("unexpected tool sequence %q", tools)
	}
	if result.ToolCalls[3].Arguments["weather_payload_ref"] != result.ToolCalls[2].ID {
		t.Fatalf("second card must bind the second payload: %#v", result.ToolCalls[3].Arguments)
	}
	if result.Run.Workflow == nil || result.Run.Workflow.Status != app.WorkflowStatusSucceeded {
		t.Fatalf("workflow should succeed: %#v", result.Run.Workflow)
	}
	it := result.Run.Workflow.Nodes["weather"].Iteration
	if it == nil || len(it.Items) != 2 || it.Items[0].Status != app.IterationItemSucceeded || it.Items[1].Status != app.IterationItemSucceeded {
		t.Fatalf("coverage was not recorded: %#v", it)
	}
	if result.WorkflowResult == nil || len(result.WorkflowResult.Content.Parts) != 2 {
		t.Fatalf("expected two weather cards, got %#v", result.WorkflowResult)
	}
}

func TestWeatherIterationReportsFailedPlaceAndKeepsOthers(t *testing.T) {
	info, requested := newIterationWeatherInfo(t, map[string]bool{"上海": true})
	defer info.Close()
	runtime, session, closeRuntime := newIterationWeatherRuntime(t, info)
	defer closeRuntime()

	result, err := runtime.HandleMessage(context.Background(), session.ID, "北京、上海和广州明天的天气")
	if err != nil {
		t.Fatal(err)
	}
	if got := requested(); !slices.Equal(got, []string{"北京", "上海", "广州"}) {
		t.Fatalf("every place should be tried once, got %q", got)
	}
	it := result.Run.Workflow.Nodes["weather"].Iteration
	if it == nil || len(it.Items) != 3 || it.Items[1].Status != app.IterationItemFailed ||
		it.Items[0].Status != app.IterationItemSucceeded || it.Items[2].Status != app.IterationItemSucceeded {
		t.Fatalf("coverage should mark only 上海 failed: %#v", it)
	}
	if result.WorkflowResult == nil || len(result.WorkflowResult.Content.Parts) != 3 ||
		result.WorkflowResult.Content.Parts[0].Kind != app.MessagePartImage || result.WorkflowResult.Content.Parts[1].Kind != app.MessagePartImage {
		t.Fatalf("the two available cards should still be returned: %#v", result.WorkflowResult)
	}
	if notice := result.WorkflowResult.Content.Parts[2]; notice.Kind != app.MessagePartText || notice.Text != "以下项目没有完成：上海。其余结果见上。" {
		t.Fatalf("the failed place should be named: %#v", notice)
	}
}
