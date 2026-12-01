package agent

import (
	"slices"
	"strings"
	"testing"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

func TestWeatherLocationRulesReadOneConfidentPlace(t *testing.T) {
	cases := map[string]string{
		"上海今天的天气怎么样":                       "上海",
		"帮我查一下明天杭州会下雨吗":                    "杭州",
		"北京未来三天的天气预报":                      "北京",
		"查询深圳市南山区的天气":                      "深圳市南山区",
		"成都现在多少度":                          "成都",
		"广州今天几度":                           "广州",
		"出门要不要带伞，地点是深圳":                    "深圳",
		"城市：杭州，明天会下雨吗":                     "杭州",
		"Show me the weather in London":    "London",
		"What's the weather like in Paris": "Paris",
		"Tokyo weather tomorrow":           "Tokyo",
		// No place, several places, or a phrase the rules cannot place: the
		// model reads these.
		"今天天气怎么样":                     "",
		"出门要不要带伞":                     "",
		"我在成都，出门要带伞吗":                 "",
		"天气怎么样，上海":                    "",
		"北京和上海明天的天气":                  "",
		"天津和平区今天天气":                   "",
		"我这边明天会下雨吗":                   "",
		"What's the weather":          "",
		"weather in London and Paris": "",
	}
	for content, want := range cases {
		if got := weatherLocationFromRequest(content); got != want {
			t.Errorf("weatherLocationFromRequest(%q) = %q, want %q", content, got, want)
		}
	}
}

func TestModelWeatherLocationsKeepOnlyWrittenPlaces(t *testing.T) {
	cases := []struct {
		content  string
		proposed []string
		want     []string
	}{
		{"天气怎么样，上海", []string{"上海"}, []string{"上海"}},
		{"北京和上海明天的天气", []string{"北京", "上海"}, []string{"北京", "上海"}},
		// A city the owner did not write is dropped, never queried.
		{"今天天气怎么样", []string{"北京"}, []string{}},
		{"我在魔都，要带伞吗", []string{"上海"}, []string{}},
		// A place written inside another counts once, as the longer text.
		{"天津和平区今天天气", []string{"天津", "天津和平区"}, []string{"天津和平区"}},
		{"深圳深圳天气", []string{"深圳", "深圳"}, []string{"深圳"}},
		{"weather in london", []string{"London"}, []string{"London"}},
		{"上海天气", []string{"", "天气", "上海。"}, []string{"上海"}},
	}
	for _, tc := range cases {
		if got := groundedModelWeatherLocations(tc.content, tc.proposed); !slices.Equal(got, tc.want) {
			t.Errorf("groundedModelWeatherLocations(%q, %q) = %q, want %q", tc.content, tc.proposed, got, tc.want)
		}
	}
}

func TestWeatherRouteFallsBackToModelForLocation(t *testing.T) {
	runtime, _, session, closeRuntime := newWorkflowE2ERuntime(t, nil)
	defer closeRuntime()

	ruled := mustRouteIntentOutput(t, runtime, session.ID, "今天杭州天气", nil, app.MessageSourceWeb).Route
	if ruled.Status != app.RouteMatched || ruled.Slots.Location != "杭州" || ruled.Facts["location_source"] != weatherLocationSourceRule {
		t.Fatalf("rule-read place should route without the model: %#v", ruled)
	}

	modelRead := mustRouteIntentOutput(t, runtime, session.ID, "天气怎么样，上海", nil, app.MessageSourceWeb).Route
	if modelRead.Status != app.RouteMatched || len(modelRead.CapabilityPath) < 2 || modelRead.CapabilityPath[1] != app.CapabilityBrowserWeather ||
		modelRead.Slots.Location != "上海" || modelRead.Slots.TargetRef != "上海" || modelRead.Facts["location_source"] != weatherLocationSourceModel {
		t.Fatalf("model fallback should supply the place the rules missed: %#v", modelRead)
	}

	nested := mustRouteIntentOutput(t, runtime, session.ID, "天津和平区今天天气", nil, app.MessageSourceWeb).Route
	if nested.Status != app.RouteMatched || nested.Slots.Location != "天津和平区" {
		t.Fatalf("one district holding a conjunction should route as one place: %#v", nested)
	}

	several := mustRouteIntentOutput(t, runtime, session.ID, "北京和上海明天的天气", nil, app.MessageSourceWeb).Route
	if several.Status != app.RouteClarify || !strings.HasPrefix(several.Reason, "required_grounded_target_ambiguous") {
		t.Fatalf("several places should ask which one: %#v", several)
	}
	if message := routingFailure(several); message.zh != "有多个地点都可能是你要查询的，请指明是哪一个。" {
		t.Fatalf("several places asked %q", message.zh)
	}

	none := mustRouteIntentOutput(t, runtime, session.ID, "今天天气怎么样", nil, app.MessageSourceWeb).Route
	if none.Status != app.RouteClarify || !strings.HasPrefix(none.Reason, "required_grounded_target_missing") {
		t.Fatalf("no place should ask for one: %#v", none)
	}
	if message := routingFailure(none); message.zh != "请告诉我要查询哪个城市或地区。" {
		t.Fatalf("no place asked %q", message.zh)
	}
}
