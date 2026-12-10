package toolhub

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/config"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/infinimeshinfo"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/storetest"
	toolweather "github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub/weather"
)

type weatherInfoStub struct {
	request  infinimeshinfo.WeatherRequest
	response infinimeshinfo.WeatherResponse
	err      error
}

func (s *weatherInfoStub) Weather(_ context.Context, request infinimeshinfo.WeatherRequest) (infinimeshinfo.WeatherResponse, error) {
	s.request = request
	return s.response, s.err
}

func weatherFloat(value float64) *float64 {
	return &value
}

func dedicatedWeatherResponse() infinimeshinfo.WeatherResponse {
	return infinimeshinfo.WeatherResponse{
		RequestID: "weather-request",
		Status:    "ok",
		Weather: infinimeshinfo.WeatherReport{
			Provider:   "caiyun_weather",
			Location:   infinimeshinfo.WeatherCoordinates{Name: "杭州市", Latitude: weatherFloat(30.2741), Longitude: weatherFloat(120.1551)},
			Timezone:   "Asia/Shanghai",
			ObservedAt: "2026-07-29T05:00:00Z",
			Current: &infinimeshinfo.WeatherCurrent{
				TemperatureC: weatherFloat(31.2), ApparentTemperatureC: weatherFloat(33),
				Condition: "partly_cloudy", HumidityPercent: weatherFloat(62),
				WindSpeedKPH: weatherFloat(12.6), PrecipitationMMH: weatherFloat(0),
			},
			Hourly: []infinimeshinfo.WeatherHour{{
				Time: "2026-07-29T06:00:00Z", TemperatureC: weatherFloat(32),
				Condition: "partly_cloudy", PrecipitationProbabilityPercent: weatherFloat(10),
			}},
			Daily: []infinimeshinfo.WeatherDay{{
				Date: "2026-07-29", TemperatureMinC: weatherFloat(27), TemperatureMaxC: weatherFloat(35),
				Condition: "partly_cloudy", PrecipitationProbabilityPercent: weatherFloat(20),
			}},
		},
		Sources: []infinimeshinfo.WeatherSource{{
			ID: "weather-source", SourceType: "weather", Provider: "caiyun_weather", RetrievedAt: "2026-07-29T05:00:01Z",
		}},
		Usage: infinimeshinfo.Usage{CostCredits: 1, TokenType: "info.basic", CacheHit: true},
	}
}

func TestWeatherLookupMapsDedicatedTypedResponseWithoutCoordinates(t *testing.T) {
	cfg := config.Default()
	cfg.Tools.Web.Search.Enabled = true
	configureTestInfoCredentials(&cfg)
	stub := &weatherInfoStub{response: dedicatedWeatherResponse()}
	hub := New(cfg, store.NewMemoryStore()).WithWeatherInfoAdapter(stub)

	result, err := hub.Execute(context.Background(), "weather.lookup", map[string]any{"location": " 杭州 "}, "session", "run")
	if err != nil {
		t.Fatal(err)
	}
	if stub.request.Location.Name != "杭州" || len(stub.request.Granularity) != 3 ||
		stub.request.Days != 3 || stub.request.HourlySteps != 24 ||
		stub.request.Units != infinimeshinfo.WeatherUnitsMetric ||
		stub.request.Language != cfg.Plugins.Entries.InfinimeshInfo.Config.Language {
		t.Fatalf("weather lookup did not preserve the dedicated request contract: %#v", stub.request)
	}
	payload, ok := result.Output.(toolweather.Payload)
	if !ok || payload.SchemaVersion != toolweather.PayloadSchemaVersion || payload.RequestID != "weather-request" ||
		payload.Location != "杭州市" || payload.Provider != "caiyun_weather" ||
		payload.Current.TemperatureC == nil || *payload.Current.TemperatureC != 31.2 ||
		len(payload.Hourly) != 1 || len(payload.Daily) != 1 || payload.SourceCount != 1 ||
		!payload.CacheHit || !payload.Untrusted {
		t.Fatalf("weather lookup did not produce the typed Workflow payload: %#v", result.Output)
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), `"lat"`) || strings.Contains(string(raw), `"lon"`) ||
		strings.Contains(string(raw), "30.2741") || strings.Contains(string(raw), "120.1551") {
		t.Fatalf("weather Workflow payload leaked provider coordinates: %s", raw)
	}
}

func TestRenderWeatherCardCreatesMediaPNGFromDedicatedLookup(t *testing.T) {
	root := t.TempDir()
	cfg := config.Default()
	cfg.Tools.Web.Search.Enabled = true
	configureTestInfoCredentials(&cfg)
	cfg.Workspaces.DefaultRoot = root
	cfg.Workspaces.Allowlist = []string{root}
	st := store.NewMemoryStore()
	session := storetest.MustCreateSessionWithScope(t, st, "weather", app.DefaultOwnerID, root, "web", false)
	runID := "run_weather"
	testSaveRun(st, app.AgentRun{
		ID: runID, SessionID: session.ID,
		MessageContext: &app.MessageRunContext{ClientTimezone: "America/New_York"},
	})

	hub := New(cfg, st).WithWeatherInfoAdapter(&weatherInfoStub{response: dedicatedWeatherResponse()})
	lookup, err := hub.Execute(context.Background(), "weather.lookup", map[string]any{"location": "杭州"}, session.ID, runID)
	if err != nil {
		t.Fatal(err)
	}
	testSaveToolCall(st, app.ToolCall{
		ID: "tc_weather", SessionID: session.ID, RunID: runID,
		Tool: "weather.lookup", Status: app.ToolCallStatusCompleted, Result: lookup.Output,
	})

	result, err := hub.Execute(context.Background(), "media.render_weather_card", map[string]any{
		"weather_payload_ref": "tc_weather",
	}, session.ID, runID)
	if err != nil {
		t.Fatal(err)
	}
	output, ok := result.Output.(map[string]any)
	if !ok {
		t.Fatalf("unexpected output type %T", result.Output)
	}
	mediaPath, _ := output["media_path"].(string)
	if !strings.HasPrefix(mediaPath, "media/") || !strings.HasSuffix(mediaPath, ".png") {
		t.Fatalf("unexpected media path: %#v", output)
	}
	if output["content_type"] != "image/png" || output["width"] != toolweather.CardWidth || output["height"] != toolweather.CardHeight {
		t.Fatalf("unexpected weather card metadata: %#v", output)
	}
	if _, err := os.Stat(filepath.Join(root, mediaPath)); err != nil {
		t.Fatalf("weather card was not written: %v", err)
	}
	if call, ok := testGetToolCall(st, "tc_weather"); !ok || call.Tool != "weather.lookup" {
		t.Fatalf("repository did not persist the weather lookup boundary: %#v ok=%t", call, ok)
	}
}

func TestRenderWeatherCardRejectsIncompleteOrLegacyPayloadReferences(t *testing.T) {
	st := store.NewMemoryStore()
	session := storetest.MustCreateSessionWithScope(t, st, "weather invalid", app.DefaultOwnerID, t.TempDir(), "web", false)
	testSaveToolCall(st, app.ToolCall{
		ID: "tc_incomplete", SessionID: session.ID, RunID: "run", Tool: "weather.lookup", Status: app.ToolCallStatusCompleted,
		Result: toolweather.Payload{Status: "completed", SchemaVersion: toolweather.PayloadSchemaVersion, RequestID: "request", Location: "杭州"},
	})

	testSaveToolCall(st, app.ToolCall{
		ID: "tc_wrong_tool", SessionID: session.ID, RunID: "run", Tool: "web.search", Status: app.ToolCallStatusCompleted,
		Result: dedicatedWeatherResponse(),
	})

	hub := New(config.Default(), st)
	for _, ref := range []string{"tc_incomplete", "tc_wrong_tool"} {
		_, err := hub.Execute(context.Background(), "media.render_weather_card", map[string]any{
			"weather_payload_ref": ref,
		}, session.ID, "run")
		if err == nil {
			t.Fatalf("weather card accepted invalid payload reference %q", ref)
		}
	}
}

func TestRenderWeatherCardRejectsLegacyWeatherInputs(t *testing.T) {
	hub := New(config.Default(), store.NewMemoryStore())
	for _, field := range []string{"location", "raw_json", "raw_json_ref", "snapshot_ref"} {
		err := hub.Validate("media.render_weather_card", map[string]any{
			"weather_payload_ref": "tc_payload",
			field:                 `{"current_condition":[{"temp_C":"30"}]}`,
		})
		if err == nil {
			t.Fatalf("expected legacy weather input %q to be rejected", field)
		}
	}
}
