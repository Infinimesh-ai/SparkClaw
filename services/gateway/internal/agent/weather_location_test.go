package agent

import (
	"slices"
	"strings"
	"testing"

	weatherworkflow "github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/weather"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

func TestWeatherRouteFallsBackToModelForLocation(t *testing.T) {
	runtime, _, session, closeRuntime := newWorkflowE2ERuntime(t, nil)
	defer closeRuntime()

	ruled := mustRouteIntentOutput(t, runtime, session.ID, "今天杭州天气", nil, app.MessageSourceWeb).Route
	if ruled.Status != app.RouteMatched || ruled.Slots.Location != "杭州" || ruled.Facts["location_source"] != weatherworkflow.LocationSourceRule {
		t.Fatalf("rule-read place should route without the model: %#v", ruled)
	}

	// The watch's spoken request (repeated "帮我，" and "看一下") is read by rule.
	spoken := mustRouteIntentOutput(t, runtime, session.ID, "帮我，帮我看一下今天杭州的天气。", nil, app.MessageSourceWeb).Route
	if spoken.Status != app.RouteMatched || spoken.Slots.Location != "杭州" || spoken.Facts["location_source"] != weatherworkflow.LocationSourceRule {
		t.Fatalf("spoken request words should not reach the place: %#v", spoken)
	}

	modelRead := mustRouteIntentOutput(t, runtime, session.ID, "天气怎么样，上海", nil, app.MessageSourceWeb).Route
	if modelRead.Status != app.RouteMatched || len(modelRead.CapabilityPath) < 2 || modelRead.CapabilityPath[1] != app.CapabilityBrowserWeather ||
		modelRead.Slots.Location != "上海" || modelRead.Slots.TargetRef != "上海" || modelRead.Facts["location_source"] != weatherworkflow.LocationSourceModel {
		t.Fatalf("model fallback should supply the place the rules missed: %#v", modelRead)
	}

	nested := mustRouteIntentOutput(t, runtime, session.ID, "天津和平区今天天气", nil, app.MessageSourceWeb).Route
	if nested.Status != app.RouteMatched || nested.Slots.Location != "天津和平区" {
		t.Fatalf("one district holding a conjunction should route as one place: %#v", nested)
	}

	several := mustRouteIntentOutput(t, runtime, session.ID, "北京和上海明天的天气", nil, app.MessageSourceWeb).Route
	if several.Status != app.RouteMatched || !slices.Equal(several.Slots.TargetRefs, []string{"北京", "上海"}) || several.Slots.TargetRef != "北京" {
		t.Fatalf("several named places should route as one iteration over each place: %#v", several)
	}

	none := mustRouteIntentOutput(t, runtime, session.ID, "今天天气怎么样", nil, app.MessageSourceWeb).Route
	if none.Status != app.RouteClarify || !strings.HasPrefix(none.Reason, "required_grounded_target_missing") {
		t.Fatalf("no place should ask for one: %#v", none)
	}
	if message := routingFailure(none); message.zh != "请告诉我要查询哪个城市或地区。" {
		t.Fatalf("no place asked %q", message.zh)
	}
}
