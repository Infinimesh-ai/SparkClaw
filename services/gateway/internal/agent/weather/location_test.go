package weather

import (
	"slices"
	"testing"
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
		"查询2026年12月30日（下周三）杭州的天气情况":        "杭州",
		"武汉这周末天气好吗":                        "武汉",
		"上海周六天气":                           "上海",
		// No place, several places, or a phrase the rules cannot place: the
		// model reads these.
		"今天天气怎么样":                     "",
		"出门要不要带伞":                     "",
		"我在成都，出门要带伞吗":                 "",
		"天气怎么样，上海":                    "",
		"北京和上海明天的天气":                  "",
		"天津和平区今天天气":                   "",
		"我这边明天会下雨吗":                   "",
		"则先查询杭州12月29日前后的天气":           "",
		"What's the weather":          "",
		"weather in London and Paris": "",
	}
	for content, want := range cases {
		if got := LocationFromRequest(content); got != want {
			t.Errorf("LocationFromRequest(%q) = %q, want %q", content, got, want)
		}
	}
}

// Spoken requests stack and repeat request words before the place ("帮我，帮我
// 看一下…"); the rule pass strips them instead of returning them as the place.
func TestWeatherLocationRulesStripSpokenRequestWords(t *testing.T) {
	cases := map[string]string{
		"帮我，帮我看一下今天杭州的天气。": "杭州",
		"帮我看一下今天杭州的天气":     "杭州",
		"看一下杭州的天气":         "杭州",
		"今天杭州天气":           "杭州",
		"查一下今天杭州的天气":       "杭州",
		"帮我看下杭州天气":         "杭州",
		"看下杭州天气":           "杭州",
		"帮我帮我看一下明天上海会下雨吗":  "上海",
		"麻烦帮我看一下北京的天气":     "北京",
		"我想知道深圳市南山区今天多少度":  "深圳市南山区",
		"想问一下成都明天的天气预报":    "成都",
		"给我播报一下广州的天气":      "广州",
		"查查苏州天气":           "苏州",
		// A request word the rules do not know is never returned as part of
		// the place: the model reads the sentence instead.
		"瞧一下杭州的天气":   "",
		"帮忙瞅瞅杭州天气":   "",
		"替我留意一下杭州天气": "",
	}
	for content, want := range cases {
		if got := LocationFromRequest(content); got != want {
			t.Errorf("LocationFromRequest(%q) = %q, want %q", content, got, want)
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
		if got := GroundedModelLocations(tc.content, tc.proposed); !slices.Equal(got, tc.want) {
			t.Errorf("GroundedModelLocations(%q, %q) = %q, want %q", tc.content, tc.proposed, got, tc.want)
		}
	}
}
