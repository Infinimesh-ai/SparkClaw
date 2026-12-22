package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/config"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/infinimeshinfo"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/jingsiruntime"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub"
)

// jingSiModel is an OpenAI-compatible endpoint. It routes to the first
// preferred candidate that the request offers and streams the answer piece by
// piece; before each piece but the first it waits for release.
type jingSiModel struct {
	prefer  []string
	pieces  []string
	release chan struct{}

	mu      sync.Mutex
	offered []string
	routing string   // the instructions of the last routing decision
	answers []string // the prompts of the streamed answers
}

func (m *jingSiModel) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Stream   bool `json:"stream"`
		Messages []struct {
			Content string `json:"content"`
		} `json:"messages"`
		ResponseFormat struct {
			JSONSchema struct {
				Name   string          `json:"name"`
				Schema json.RawMessage `json:"schema"`
			} `json:"json_schema"`
		} `json:"response_format"`
	}
	_ = json.NewDecoder(r.Body).Decode(&request)
	if strings.HasSuffix(r.URL.Path, "/tokenize") {
		_ = json.NewEncoder(w).Encode(map[string]any{"count": 100, "max_model_len": 131072})
		return
	}
	if request.Stream && request.ResponseFormat.JSONSchema.Name == "" {
		m.stream(w, r, request.Messages[0].Content+"\n"+request.Messages[1].Content)
		return
	}
	// An unreadable split leaves the whole request as the business text.
	content := "{}"
	if request.ResponseFormat.JSONSchema.Name == "intent_routing_decision" {
		content = `{"decision":"no_route"}`
		m.mu.Lock()
		m.routing = request.Messages[0].Content
		for _, id := range []string{"browser.internet_search#search", "browser.weather#read", "conversation.answer#answer", "document.read#read"} {
			if strings.Contains(string(request.ResponseFormat.JSONSchema.Schema), `"`+id+`"`) {
				m.offered = append(m.offered, id)
			}
		}
		for _, id := range m.prefer {
			if slices.Contains(m.offered, id) {
				content = `{"decision":"route","candidate_id":"` + id + `"}`
				break
			}
		}
		m.mu.Unlock()
	}
	if request.Stream {
		text, _ := json.Marshal(content)
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"content\":%s},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n", text)
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": content}, "finish_reason": "stop"}}})
}

func (m *jingSiModel) stream(w http.ResponseWriter, r *http.Request, prompt string) {
	m.mu.Lock()
	m.answers = append(m.answers, prompt)
	m.mu.Unlock()
	w.Header().Set("Content-Type", "text/event-stream")
	for index, piece := range m.pieces {
		if index > 0 && m.release != nil {
			select {
			case <-m.release:
			case <-r.Context().Done():
				return
			}
		}
		text, _ := json.Marshal(piece)
		fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"content\":%s}}]}\n\n", text)
		w.(http.Flusher).Flush()
	}
	fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
}

func newJingSiModelFixture(t *testing.T, model *jingSiModel, weather toolhub.WeatherInfoAdapter, customize ...func(*config.Config)) *jingSiFixture {
	t.Helper()
	server := httptest.NewServer(model)
	t.Cleanup(server.Close)
	return newJingSiFixtureWith(t, func(cfg *config.Config) {
		cfg.Model.Mock = false
		cfg.Model.Fast.BaseURL, cfg.Model.Deep.BaseURL = server.URL+"/v1", server.URL+"/v1"
		cfg.Model.Guard.BaseURL = server.URL + "/v1"
		for _, change := range customize {
			change(cfg)
		}
	}, weather)
}

type jingSiWeather struct{ asked []string }

func (s *jingSiWeather) Weather(_ context.Context, request infinimeshinfo.WeatherRequest) (infinimeshinfo.WeatherResponse, error) {
	s.asked = append(s.asked, request.Location.Name)
	number := func(value float64) *float64 { return &value }
	return infinimeshinfo.WeatherResponse{RequestID: "weather-request", Status: "ok", Weather: infinimeshinfo.WeatherReport{
		Provider: "test", Location: infinimeshinfo.WeatherCoordinates{Name: "杭州市"}, Timezone: "Asia/Shanghai", ObservedAt: "2026-12-22T05:00:00Z",
		Current: &infinimeshinfo.WeatherCurrent{TemperatureC: number(6), Condition: "cloudy"},
		Hourly:  []infinimeshinfo.WeatherHour{{Time: "2026-12-22T14:00", TemperatureC: number(6), Condition: "cloudy"}},
		Daily: []infinimeshinfo.WeatherDay{{
			Date: "2026-12-30", TemperatureMinC: number(-3), TemperatureMaxC: number(4), Condition: "snow", PrecipitationProbabilityPercent: number(87),
		}},
	}}, nil
}

// The events of a running execution must already hold the text the model wrote
// so far, not only once the answer is complete.
func TestJingSiDeltasAreReadableWhileTheModelStillWrites(t *testing.T) {
	model := &jingSiModel{
		prefer: []string{"conversation.answer#answer"}, pieces: []string{"春眠不觉晓，", "处处闻啼鸟。", "夜来风雨声，", "花落知多少。"},
		release: make(chan struct{}),
	}
	f := newJingSiModelFixture(t, model, nil)
	f.submit("写一首关于春天的诗", nil)
	want := ""
	for index, piece := range model.pieces {
		want += piece
		if index > 0 {
			model.release <- struct{}{}
		}
		if index == len(model.pieces)-1 {
			break
		}
		deadline := time.Now().Add(10 * time.Second)
		for {
			text, _ := f.streamed()
			if text == want {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("after piece %d the events hold %q, want %q", index+1, text, want)
			}
			time.Sleep(10 * time.Millisecond)
		}
		if events := f.events(); events[len(events)-1].Type != "delta" {
			t.Fatalf("last event = %+v while the model still writes", events[len(events)-1])
		}
	}
	summary := f.wait("succeeded")["result"].(map[string]any)["summary"]
	if text, _ := f.streamed(); text != want || summary != want {
		t.Fatalf("streamed %q, summary %q, want %q", text, summary, want)
	}
}

const jingSiWeatherGoal = "查询2026年12月30日（下周三）杭州的天气情况，然后根据天气列一个三条以内的行李清单"

func (f *jingSiFixture) grantWeather() {
	f.authorization.ToolScope = []string{"observation.read", "weather.lookup"}
	f.authorization.NetworkScope = []string{"external.read"}
}

// JingSi grants the lookup but no card tool; the answer is text that covers
// the whole request.
func TestJingSiWeatherIsAnsweredInWords(t *testing.T) {
	model := &jingSiModel{prefer: []string{"browser.weather#read"}, pieces: []string{"羽绒服、", "雨伞、", "防滑鞋"}}
	weather := &jingSiWeather{}
	f := newJingSiModelFixture(t, model, weather)
	f.grantWeather()
	f.submit(jingSiWeatherGoal, nil)
	summary := f.wait("succeeded")["result"].(map[string]any)["summary"]
	text, progress := f.streamed()
	if summary != "羽绒服、雨伞、防滑鞋" || text != summary || !slices.Equal(progress, []string{"weather.lookup:started", "weather.lookup:completed"}) {
		t.Fatalf("summary %q, streamed %q, progress %v", summary, text, progress)
	}
	if !slices.Equal(weather.asked, []string{"杭州"}) {
		t.Fatalf("looked up %q", weather.asked)
	}
	if len(model.answers) != 1 || !strings.Contains(model.answers[0], "行李清单") || !strings.Contains(model.answers[0], "2026-12-30") || !strings.Contains(model.answers[0], "87") ||
		!strings.Contains(model.answers[0], "covers only the listed dates") {
		t.Fatalf("answer prompt lacks the request or the forecast: %q", model.answers)
	}
}

func TestJingSiWeatherWithoutCredentialsSaysSo(t *testing.T) {
	model := &jingSiModel{prefer: []string{"browser.weather#read"}}
	f := newJingSiModelFixture(t, model, nil)
	f.grantWeather()
	f.submit(jingSiWeatherGoal, nil)
	summary := f.wait("failed")["result"].(map[string]any)["summary"].(string)
	if !strings.Contains(summary, "还没有配置凭据") {
		t.Fatalf("summary = %q", summary)
	}
}

// A follow-up that the model would answer by searching goes to a route the
// grant covers instead of failing at its first stage.
func TestJingSiRoutesOnlyToGrantedCapabilities(t *testing.T) {
	model := &jingSiModel{
		prefer: []string{"browser.internet_search#search", "conversation.answer#answer"}, pieces: []string{"带好雨伞和厚外套。"},
	}
	f := newJingSiModelFixture(t, model, nil)
	f.grantWeather()
	f.submit("根据之前的行李清单精简成一句话；如果之前没有成功生成清单，则先查询杭州天气再生成", &jingsiruntime.ContextPackage{
		RecentMessages: []jingsiruntime.ContextMessage{{Role: "assistant", Content: "1. 雨伞 2. 厚外套", At: time.Now().UTC()}},
	})
	if summary := f.wait("succeeded")["result"].(map[string]any)["summary"]; summary != "带好雨伞和厚外套。" {
		t.Fatalf("summary = %q", summary)
	}
	if want := []string{"browser.weather#read", "conversation.answer#answer"}; !slices.Equal(model.offered, want) {
		t.Fatalf("offered %v, want %v", model.offered, want)
	}
	if !strings.Contains(model.routing, "This task may use only the listed candidates") {
		t.Fatal("the routing prompt does not say that the candidates were narrowed")
	}
}

func TestJingSiUngrantedRequestSaysSo(t *testing.T) {
	model := &jingSiModel{prefer: []string{"browser.internet_search#search"}}
	f := newJingSiModelFixture(t, model, nil)
	f.submit("搜索今天的金价", nil)
	if summary := f.wait("failed")["result"].(map[string]any)["summary"].(string); !strings.Contains(summary, "没有授权") {
		t.Fatalf("summary = %q", summary)
	}
}

func TestJingSiAssistantNameReplacesSparkClaw(t *testing.T) {
	for _, name := range []string{"", "小境"} {
		model := &jingSiModel{prefer: []string{"conversation.answer#answer"}, pieces: []string{"你好。"}}
		f := newJingSiModelFixture(t, model, nil, func(cfg *config.Config) { cfg.JingSiRuntime.AssistantName = name })
		f.submit("你是谁", nil)
		f.wait("succeeded")
		prompt := model.answers[0]
		if named := strings.Contains(prompt, `The owner knows you as "小境"`); named != (name != "") {
			t.Fatalf("name %q: prompt = %q", name, prompt)
		}
		if plain := strings.Contains(prompt, "one simple SparkClaw conversation request"); plain != (name == "") {
			t.Fatalf("name %q: prompt = %q", name, prompt)
		}
	}
}
