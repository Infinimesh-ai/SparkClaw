// Weather location grounding: a conservative rule pass over the owner's
// sentence, then one model read when the rules find no single place.
package weather

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
)

// The location_source fact of a grounded weather target.
const (
	LocationSourceRule  = "current_turn"
	LocationSourceModel = "model"
)

const (
	maxWeatherLocationRunes  = 80 // Info's weather location name limit.
	maxWeatherModelLocations = 5
)

var (
	englishWeatherInPattern        = regexp.MustCompile(`(?i)\b(?:weather|forecast)(?:\s+(?:like|today|tomorrow|tonight|now))*\s+(?:in|for|at)\s+([a-z][a-z .'-]{0,80})`)
	englishLocationWeatherPattern  = regexp.MustCompile(`(?i)^\s*([a-z][a-z .'-]{0,80}?)\s+(?:weather|forecast)\b`)
	explicitChineseLocationPattern = regexp.MustCompile(`(?:地点|位置|城市|地区|所在地)\s*(?:是|为|在|：|:)\s*([^，。！？；,!?;\s]{1,40})`)
	// A remark such as "（下周三）" between the date and the place.
	parentheticalPattern       = regexp.MustCompile(`[（(][^（()）]*[）)]`)
	leadingChineseDatePattern  = regexp.MustCompile(`^\s*(?:(?:\d{4}-\d{1,2}-\d{1,2})|(?:(?:\d{4}年)?\d{1,2}月\d{1,2}[日号])|(?:(?:这|本|上|下|下下)?个?(?:周|星期|礼拜)(?:[一二三四五六日天]|末)))\s*`)
	trailingChineseTimePattern = regexp.MustCompile(`(?:(?:这|本|上|下|下下)?个?(?:周|星期|礼拜)(?:[一二三四五六日天]|末)|(?:\d{4}年)?\d{1,2}月\d{1,2}[日号]|今天|今日|明天|明日|后天|现在|当前|实时|未来\s*[一二两三四五六七八九十\d]+\s*(?:小时|天)|今后\s*[一二两三四五六七八九十\d]+\s*(?:小时|天))(?:的)?$`)
	englishLocationConjunction = regexp.MustCompile(`(?i)\b(?:and|or|vs|versus)\b|[&,/]`)

	// Markers that end the place in "上海明天会下雨吗"; the place is read from
	// the text before the earliest one in the same clause.
	chineseWeatherMarkers = []string{"天气", "气温", "温度", "预报", "下雨", "降雨", "下雪", "降雪", "刮风", "风力", "带伞", "多少度", "几度"}
	// Request words and date words before the place; the longest match is
	// stripped, repeatedly, so "请" + "帮我" + "看一下" + "今天" all come off
	// "请帮我看一下今天杭州". Spoken requests repeat and stack them freely.
	chineseLocationPrefixes = []string{"请帮我查看一下", "帮我查看一下", "请查看一下", "查看一下", "请帮我查看", "帮我查看", "请查看", "查看", "请帮我查一下", "帮我查一下", "请查询一下", "查询一下", "查一下", "请帮我看看", "帮我看看", "请看看", "看看", "请告诉我", "告诉我", "请查", "查询", "请问", "请", "今天", "今日", "明天", "明日", "后天", "现在", "当前", "实时",
		"麻烦你", "麻烦", "帮我", "帮忙", "给我", "我想知道", "想知道", "我想问问", "想问问", "我想问一下", "想问一下", "我想问下", "想问下", "我想看看", "想看看", "我想查一下", "想查一下",
		"看一下", "看下", "查查", "查下", "查看下", "查询下", "问一下", "问下", "问问", "说一下", "说下", "说说", "搜一下", "搜下", "搜索一下", "搜索", "播报一下", "播报", "报一下", "一下"}
	chineseLocationSuffixes = []string{"可能会", "是否会", "会不会", "会", "是否", "可能", "要不要", "需要"}
	// A rule result holding any of these is a phrase, not a place ("出门",
	// "我这边"); the model reads the sentence instead.
	chineseNonPlaceTerms = []string{"我", "你", "他", "她", "们", "要", "吗", "呢", "吧", "啊", "什么", "怎么", "怎样", "如何", "哪", "多少",
		"查询", "如果", "根据", "前后", "出门", "外面", "外边", "附近", "本地", "当地", "这里", "这边", "这儿", "那里", "那边", "那儿", "是否", "需要", "应该", "适合",
		"今天", "明天", "后天", "现在", "天气",
		// What is left of a request phrase the prefixes did not cover ("瞧一下杭州").
		"一下", "帮", "想", "知道", "告诉", "麻烦", "看看", "看下", "查查", "查下", "问问", "问下"}
	// Several places, or one place that contains one of these ("天津和平区"):
	// the rules cannot tell which, so the model decides.
	chineseLocationConjunctions = []string{"和", "与", "跟", "及", "、", "还有", "或", "/"}
	englishNonPlaceWords        = map[string]bool{"what": true, "what's": true, "whats": true, "how": true, "how's": true, "is": true, "will": true, "does": true, "do": true,
		"the": true, "today": true, "tomorrow": true, "tonight": true, "now": true, "show": true, "tell": true, "check": true, "get": true, "give": true,
		"me": true, "my": true, "current": true, "local": true, "here": true, "outside": true, "there": true, "it": true}
)

// LocationFromRequest returns the one place the rules can read with
// confidence, or "" when the sentence names none, names several, or is
// phrased in a way the rules cannot place.
func LocationFromRequest(content string) string {
	content = strings.TrimSpace(parentheticalPattern.ReplaceAllString(content, ""))
	if match := englishWeatherInPattern.FindStringSubmatch(content); len(match) == 2 {
		return englishWeatherLocation(match[1])
	}
	if match := englishLocationWeatherPattern.FindStringSubmatch(content); len(match) == 2 {
		return englishWeatherLocation(match[1])
	}
	return chineseWeatherLocation(content)
}

func englishWeatherLocation(value string) string {
	value = strings.TrimSpace(value)
	lower := strings.ToLower(value)
	for _, suffix := range []string{" today", " tomorrow", " tonight", " now", " currently", " this week", " this weekend"} {
		if strings.HasSuffix(lower, suffix) {
			value = strings.TrimSpace(value[:len(value)-len(suffix)])
			lower = strings.ToLower(value)
		}
	}
	value = strings.Trim(value, " \t\r\n,.;:!?'")
	if value == "" || englishLocationConjunction.MatchString(value) {
		return ""
	}
	if first, _, _ := strings.Cut(strings.ToLower(value), " "); englishNonPlaceWords[first] {
		return ""
	}
	return value
}

func chineseWeatherLocation(content string) string {
	if match := explicitChineseLocationPattern.FindStringSubmatch(content); len(match) == 2 {
		place := match[1]
		if index := earliestChineseWeatherMarker(place); index >= 0 {
			place = place[:index]
		}
		return acceptChineseLocation(cleanChineseLocation(place))
	}
	for _, clause := range splitChineseClauses(content) {
		index := earliestChineseWeatherMarker(clause)
		if index < 0 {
			continue
		}
		// Only the clause carrying the weather word is read: "我在成都，出门要带伞吗"
		// leaves "出门要", which is rejected and handed to the model.
		return acceptChineseLocation(cleanChineseLocation(clause[:index]))
	}
	return ""
}

func splitChineseClauses(content string) []string {
	return strings.FieldsFunc(content, func(r rune) bool {
		return strings.ContainsRune("，。！？；,!?;\n", r)
	})
}

func earliestChineseWeatherMarker(text string) int {
	index := -1
	for _, marker := range chineseWeatherMarkers {
		if candidate := strings.Index(text, marker); candidate >= 0 && (index < 0 || candidate < index) {
			index = candidate
		}
	}
	return index
}

func cleanChineseLocation(location string) string {
	location = strings.Trim(strings.TrimSpace(location), " \t\r\n，。！？；：,.!?;:")
	for changed := true; changed; {
		changed = false
		location = leadingChineseDatePattern.ReplaceAllString(location, "")
		longest := ""
		for _, prefix := range chineseLocationPrefixes {
			if len(prefix) > len(longest) && strings.HasPrefix(location, prefix) {
				longest = prefix
			}
		}
		if longest != "" {
			location = strings.TrimSpace(strings.TrimPrefix(location, longest))
			changed = true
		}
	}
	location = trailingChineseTimePattern.ReplaceAllString(location, "")
	location = strings.TrimSpace(strings.TrimSuffix(location, "的"))
	for _, suffix := range chineseLocationSuffixes {
		if strings.HasSuffix(location, suffix) {
			location = strings.TrimSpace(strings.TrimSuffix(location, suffix))
			break
		}
	}
	location = trailingChineseTimePattern.ReplaceAllString(location, "")
	location = strings.TrimSpace(strings.TrimSuffix(location, "的"))
	return strings.Trim(location, " \t\r\n，。！？；：,.!?;:")
}

func acceptChineseLocation(location string) string {
	if location == "" || utf8.RuneCountInString(location) > 20 || Intent(strings.ToLower(location)) {
		return ""
	}
	if workflowprofile.ContainsAny(location, chineseNonPlaceTerms...) || workflowprofile.ContainsAny(location, chineseLocationConjunctions...) {
		return ""
	}
	if !strings.ContainsFunc(location, func(r rune) bool { return unicode.Is(unicode.Han, r) || unicode.IsLetter(r) }) {
		return ""
	}
	// A doubled first character is a reduplicated verb ("瞅瞅杭州"), not a place.
	if runes := []rune(location); len(runes) > 2 && runes[0] == runes[1] && unicode.Is(unicode.Han, runes[0]) {
		return ""
	}
	return location
}

// LocationModelInstructions are the system instructions of the one model
// read of the places in the owner's text.
const LocationModelInstructions = `Read owner_text, a weather request, and list the places whose weather the owner asks about.
Copy each place exactly as it appears in owner_text: do not translate, correct, expand, or add a province or country.
List each distinct place once, in the order written. A place that contains another written place counts once, as the longer text.
Words for the owner's surroundings ("出门", "外面", "这里", "我这边", "here", "outside") are not places.
When owner_text names no place, return an empty list. Never guess a default city or the owner's current location.
Return JSON only.`

// LocationModelSchema is the strict reply schema of that model read.
var LocationModelSchema = map[string]any{
	"type": "object", "additionalProperties": false, "required": []string{"locations"},
	"properties": map[string]any{
		"locations": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
	},
}

// GroundedModelLocations keeps only the proposed places written in content,
// each once, at most five.
func GroundedModelLocations(content string, proposed []string) []string {
	lowerContent := strings.ToLower(content)
	kept := make([]string, 0, len(proposed))
	for _, location := range proposed {
		location = strings.Trim(strings.TrimSpace(location), " \t\r\n，。！？；：,.!?;:'\"")
		if location == "" || utf8.RuneCountInString(location) > maxWeatherLocationRunes ||
			strings.ContainsFunc(location, unicode.IsControl) || Intent(strings.ToLower(location)) ||
			!strings.Contains(lowerContent, strings.ToLower(location)) {
			continue
		}
		kept = append(kept, location)
	}
	// One place written inside another ("深圳" and "深圳市南山区") is one place.
	out := make([]string, 0, len(kept))
	for i, location := range kept {
		redundant := false
		for j, other := range kept {
			if i == j {
				continue
			}
			if strings.EqualFold(location, other) && j < i ||
				!strings.EqualFold(location, other) && strings.Contains(strings.ToLower(other), strings.ToLower(location)) {
				redundant = true
				break
			}
		}
		if !redundant {
			out = append(out, location)
		}
	}
	if len(out) > maxWeatherModelLocations {
		out = out[:maxWeatherModelLocations]
	}
	return out
}
