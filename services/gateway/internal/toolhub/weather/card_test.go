package weather

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/config"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/infinimeshinfo"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/storetest"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub/core"
)

// testHost serves the Host methods weather calls; the embedded nil Host
// panics if any other method is reached.
type testHost struct {
	core.Host
	cfg        config.Config
	repository core.Repository
}

func (h testHost) Config() config.Config       { return h.cfg }
func (h testHost) Repository() core.Repository { return h.repository }
func (testHost) LookupWeather(context.Context, string, infinimeshinfo.WeatherRequest) (infinimeshinfo.WeatherResponse, error) {
	return infinimeshinfo.WeatherResponse{}, nil
}

func TestWeatherCardDisplayLocationPrefersClientTimezone(t *testing.T) {
	st := store.NewMemoryStore()
	runID := "run_weather"
	storetest.SaveRun(st, app.AgentRun{
		ID: runID, SessionID: "session",
		MessageContext: &app.MessageRunContext{ClientTimezone: "America/New_York"},
	})
	location, err := weatherCardDisplayLocation(testHost{cfg: config.Default(), repository: st}, t.Context(), runID, "Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	if got := location.String(); got != "America/New_York" {
		t.Fatalf("weather display timezone = %q; want client timezone", got)
	}
}

func TestSplitTemperatureDisplayDropsCelsiusLetter(t *testing.T) {
	cases := []string{
		"30°C",
		"30°c",
		"30° C",
		"30 ℃",
		"30 C",
		"30c",
		"30 摄氏度",
		"30 celsius",
	}
	for _, input := range cases {
		number, unit := splitTemperatureDisplay(input)
		if number != "30" || unit != "°" {
			t.Fatalf("splitTemperatureDisplay(%q) = %q, %q; want 30, °", input, number, unit)
		}
	}
}

func TestWeatherForecastSlotsUseHoursOnly(t *testing.T) {
	slots := weatherForecastSlots(weatherCardData{
		Temperature: "35°C",
		Condition:   "Partly cloudy",
		UpdatedAt:   "2026-07-03 16:30",
		Hourly: []weatherForecastHour{
			{Time: "1700", Temp: "35°C", Condition: "Partly cloudy"},
			{Time: "1800", Temp: "32°C", Condition: "Cloudy"},
			{Time: "1900", Temp: "30°C", Condition: "Sunny"},
		},
		Forecast: []weatherForecastDay{
			{Date: "2026-07-04", MaxTemp: "36°C", Condition: "Rain"},
		},
	}, "partly")
	labels := []string{}
	for _, slot := range slots {
		labels = append(labels, slot.Label)
	}
	joined := strings.Join(labels, ",")
	if strings.Contains(joined, "明日") || strings.Contains(joined, "后天") {
		t.Fatalf("hourly slots must not include daily labels: %v", labels)
	}
	for _, want := range []string{"现在", "17时", "18时", "19时"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing hourly label %q in %v", want, labels)
		}
	}
}

func TestWeatherForecastSlotsFilterPastHours(t *testing.T) {
	slots := weatherForecastSlots(weatherCardData{
		Temperature: "35°C",
		Condition:   "Partly cloudy",
		UpdatedAt:   "2026-07-03 17:04",
		Hourly: []weatherForecastHour{
			{Time: "1700", Temp: "35°C", Condition: "Partly cloudy"},
			{Time: "1800", Temp: "32°C", Condition: "Cloudy"},
			{Time: "1900", Temp: "30°C", Condition: "Sunny"},
		},
	}, "partly")
	labels := []string{}
	for _, slot := range slots {
		labels = append(labels, slot.Label)
	}
	joined := strings.Join(labels, ",")
	if strings.Contains(joined, "17时") {
		t.Fatalf("past hourly label should be filtered using updated_at: %v", labels)
	}
	for _, want := range []string{"现在", "18时", "19时"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing hourly label %q in %v", want, labels)
		}
	}
}

func TestWeatherForecastSlotsSupportCrossMidnightTimestampsAndCapAtFive(t *testing.T) {
	slots := weatherForecastSlots(weatherCardData{
		Temperature:     "30°C",
		Condition:       "Cloudy",
		UpdatedAt:       "2026-07-17T23:30:00+08:00",
		displayLocation: time.FixedZone("Asia/Shanghai", 8*60*60),
		Hourly: []weatherForecastHour{
			{Time: "2026-07-17 23:00", Temp: "30°C", Condition: "Cloudy"},
			{Time: "2026-07-18 00:00", Temp: "29°C", Condition: "Cloudy"},
			{Time: "2026-07-18 01:00", Temp: "28°C", Condition: "Cloudy"},
			{Time: "2026-07-18 02:00", Temp: "27°C", Condition: "Cloudy"},
			{Time: "2026-07-18 03:00", Temp: "26°C", Condition: "Cloudy"},
			{Time: "2026-07-18 04:00", Temp: "25°C", Condition: "Cloudy"},
			{Time: "2026-07-18 05:00", Temp: "24°C", Condition: "Cloudy"},
		},
	}, "partly")
	if len(slots) != 6 {
		t.Fatalf("expected current plus five future hours, got %#v", slots)
	}
	labels := make([]string, 0, len(slots))
	for _, slot := range slots {
		labels = append(labels, slot.Label)
	}
	if got := strings.Join(labels, ","); got != "现在,0时,1时,2时,3时,4时" {
		t.Fatalf("unexpected cross-midnight forecast slots: %s", got)
	}
}

func TestWeatherTempRangeHidesConflictingRange(t *testing.T) {
	low, high := weatherTempRange(weatherCardData{
		Temperature:     "35°C",
		UpdatedAt:       "2026-07-17T10:00:00+08:00",
		displayLocation: time.FixedZone("Asia/Shanghai", 8*60*60),
		Forecast: []weatherForecastDay{
			{Date: "2026-07-17", MinTemp: "24°C", MaxTemp: "31°C"},
		},
	})
	if low != "" || high != "" {
		t.Fatalf("conflicting range should be hidden, got %q/%q", low, high)
	}

	low, high = weatherTempRange(weatherCardData{
		Temperature:     "28°C",
		UpdatedAt:       "2026-07-17T10:00:00+08:00",
		displayLocation: time.FixedZone("Asia/Shanghai", 8*60*60),
		Forecast: []weatherForecastDay{
			{Date: "2026-07-18", MinTemp: "25°C", MaxTemp: "36°C"},
			{Date: "2026-07-17", MinTemp: "24°C", MaxTemp: "35°C"},
		},
	})
	if low != "24°" || high != "35°" {
		t.Fatalf("valid range should render, got %q/%q", low, high)
	}

	low, high = weatherTempRange(weatherCardData{
		Temperature: "28°C", FeelsLike: "31°C", UpdatedAt: "2026-07-17T10:00:00+08:00",
		displayLocation: time.FixedZone("Asia/Shanghai", 8*60*60),
	})
	if low != "" || high != "" {
		t.Fatalf("missing daily range must not fall back to current/feels-like values, got %q/%q", low, high)
	}
}

func TestWeatherTimeDisplaysUseClientTimezone(t *testing.T) {
	location, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	minute, ok := weatherReferenceMinute("2026-07-03T09:04:00Z", location)
	if !ok {
		t.Fatal("expected RFC3339 updated_at to parse")
	}
	if minute != 5*60+4 {
		t.Fatalf("weatherReferenceMinute RFC3339 = %d; want New York 05:04", minute)
	}

	if got := displayUpdateTime("2026-07-03T09:04:00Z", location); got != "05:04" {
		t.Fatalf("displayUpdateTime RFC3339 = %q; want New York 05:04", got)
	}
	if got := displayHourLabel("2026-07-03T09:04:00Z", location); got != "5时" {
		t.Fatalf("displayHourLabel RFC3339 = %q; want New York 5时", got)
	}
}
