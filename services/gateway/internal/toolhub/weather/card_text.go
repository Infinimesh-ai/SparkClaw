package weather

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/infinimeshinfo"
)

func weatherSummaryLine(data weatherCardData, condition string) string {
	low, high := weatherTempRange(data)
	parts := []string{condition}
	if low != "" || high != "" {
		parts = append(parts, strings.TrimSpace(low+" / "+high))
	}
	if data.UV != "" {
		parts = append(parts, "紫外线 "+strings.TrimSpace(data.UV))
	}
	return strings.Join(parts, "  ")
}

func weatherTempRange(data weatherCardData) (string, string) {
	location := weatherCardDataLocation(data)
	date := weatherCardNow(location).Format("2006-01-02")
	if reference, ok := weatherTimestamp(data.UpdatedAt, location); ok {
		date = reference.In(location).Format("2006-01-02")
	}
	for _, day := range data.Forecast {
		dayDate, ok := weatherForecastDate(day.Date, location)
		if !ok || dayDate != date {
			continue
		}
		current, hasCurrent := weatherNumber(data.Temperature)
		low, hasLow := weatherNumber(day.MinTemp)
		high, hasHigh := weatherNumber(day.MaxTemp)
		if hasCurrent && hasLow && current < low {
			return "", ""
		}
		if hasCurrent && hasHigh && current > high {
			return "", ""
		}
		return displayTemperature(day.MinTemp), displayTemperature(day.MaxTemp)
	}
	return "", ""
}

func classifyConditionText(condition string) string {
	return weatherConditionDisplayFor(condition).kind
}

func splitTemperatureDisplay(value string) (string, string) {
	value = strings.TrimSpace(value)
	if value == "" || strings.HasPrefix(value, "--") {
		return "--", "°"
	}
	if n, ok := weatherNumber(value); ok {
		return fmt.Sprintf("%.0f", n), "°"
	}
	value = strings.NewReplacer(
		"℃", "",
		"°C", "",
		"°c", "",
		"° C", "",
		"° c", "",
		"摄氏度", "",
		"摄氏", "",
		"celsius", "",
		"Celsius", "",
		"°", "",
	).Replace(value)
	value = strings.TrimSpace(value)
	value = strings.TrimRight(value, "Cc")
	value = strings.TrimSpace(value)
	if value == "" {
		return "--", "°"
	}
	return value, "°"
}

func wrapRunes(text string, limit int) []string {
	if limit <= 0 || utf8.RuneCountInString(text) <= limit {
		return []string{text}
	}
	runes := []rune(text)
	lines := []string{}
	for len(runes) > 0 {
		n := limit
		if len(runes) < n {
			n = len(runes)
		}
		lines = append(lines, string(runes[:n]))
		runes = runes[n:]
	}
	return lines
}

func splitCardLines(text string, limit int) []string {
	out := []string{}
	for _, part := range strings.Split(text, "\n") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		out = append(out, wrapRunes(part, limit)...)
	}
	if len(out) == 0 {
		return []string{"暂无明确提示"}
	}
	return out
}

func displayTemperature(value string) string {
	n, ok := weatherNumber(value)
	if ok {
		return fmt.Sprintf("%.0f°", n)
	}
	value = strings.TrimSpace(value)
	if value == "" {
		return "--°"
	}
	value = strings.ReplaceAll(value, "°c", "°C")
	if !strings.Contains(value, "°") {
		value += "°"
	}
	return value
}

// weatherConditionDisplays maps every value of the closed contract condition
// set to its Chinese card label and the icon/advice kind consumed by the
// drawing and tip helpers. TestWeatherConditionDisplayCoversContract keeps it
// exhaustive over infinimeshinfo.AllWeatherConditions.
type weatherConditionDisplay struct {
	label string
	kind  string
}

var weatherConditionDisplays = map[infinimeshinfo.WeatherCondition]weatherConditionDisplay{
	infinimeshinfo.WeatherConditionClear:        {label: "晴", kind: "clear"},
	infinimeshinfo.WeatherConditionPartlyCloudy: {label: "多云", kind: "partly"},
	infinimeshinfo.WeatherConditionCloudy:       {label: "阴", kind: "partly"},
	infinimeshinfo.WeatherConditionHaze:         {label: "霾", kind: "partly"},
	infinimeshinfo.WeatherConditionFog:          {label: "雾", kind: "partly"},
	infinimeshinfo.WeatherConditionDust:         {label: "浮尘", kind: "partly"},
	infinimeshinfo.WeatherConditionSand:         {label: "沙尘", kind: "partly"},
	infinimeshinfo.WeatherConditionWind:         {label: "大风", kind: "partly"},
	infinimeshinfo.WeatherConditionLightRain:    {label: "小雨", kind: "rain"},
	infinimeshinfo.WeatherConditionModerateRain: {label: "中雨", kind: "rain"},
	infinimeshinfo.WeatherConditionHeavyRain:    {label: "大雨", kind: "rain"},
	infinimeshinfo.WeatherConditionStormRain:    {label: "暴雨", kind: "rain"},
	infinimeshinfo.WeatherConditionLightSnow:    {label: "小雪", kind: "snow"},
	infinimeshinfo.WeatherConditionModerateSnow: {label: "中雪", kind: "snow"},
	infinimeshinfo.WeatherConditionHeavySnow:    {label: "大雪", kind: "snow"},
	infinimeshinfo.WeatherConditionStormSnow:    {label: "暴雪", kind: "snow"},
	infinimeshinfo.WeatherConditionUnknown:      {label: "暂无数据", kind: "unknown"},
}

func weatherConditionDisplayFor(condition string) weatherConditionDisplay {
	if display, ok := weatherConditionDisplays[infinimeshinfo.WeatherCondition(strings.TrimSpace(condition))]; ok {
		return display
	}
	return weatherConditionDisplays[infinimeshinfo.WeatherConditionUnknown]
}

func displayCondition(condition string) string {
	return weatherConditionDisplayFor(condition).label
}

func classifyWeatherKind(data weatherCardData) string {
	return weatherConditionDisplayFor(data.Condition).kind
}

func weatherAlert(data weatherCardData, kind string) (string, string) {
	if data.MissingData {
		return "数据暂缺", "Info 未返回完整实时数据，\n卡片仅展示已有结果"
	}
	temp, hasTemp := weatherNumber(data.Temperature)
	feels, hasFeels := weatherNumber(data.FeelsLike)
	hot := (hasTemp && temp >= 32) || (hasFeels && feels >= 34)
	cold := (hasTemp && temp <= 3) || (hasFeels && feels <= 0)
	uv, hasUV := weatherNumber(data.UV)
	wind := strings.TrimSpace(data.Wind)
	switch {
	case hot || (hasUV && uv >= 6):
		return "注意避暑", "午后紫外线较强，\n减少长时间户外活动"
	case cold:
		return "注意保暖", "体感温度偏低，\n外出注意添衣防风"
	case strings.Contains(wind, "km/h") && windNumberKmh(wind) >= 28:
		return "注意大风", "户外风感明显，\n留意高空坠物和扬尘"
	case kind == "rain":
		return "注意降雨", "局地可能有降雨，\n出行留意路面积水"
	case kind == "snow":
		return "注意降雪", "道路可能湿滑，\n出行预留更多时间"
	default:
		return "天气提醒", "关注临近预报，\n按体感增减衣物"
	}
}

func weatherReminder(data weatherCardData, kind string) (string, string) {
	rainLikely := kind == "rain" || maxForecastRain(data.Forecast) >= 50 || precipMM(data.Precip) >= 1
	temp, hasTemp := weatherNumber(data.Temperature)
	switch {
	case rainLikely:
		return "今日提醒", "傍晚可能有阵雨，\n出门带伞"
	case kind == "snow":
		return "今日提醒", "可能出现降雪，\n注意防滑保暖"
	case hasTemp && temp >= 30:
		return "今日提醒", "午后体感偏热，\n及时补水防晒"
	case hasTemp && temp <= 5:
		return "今日提醒", "早晚温差明显，\n外套随身带好"
	default:
		return "今日提醒", "天气总体平稳，\n出门前再看实时预报"
	}
}

func weatherRainWindow(data weatherCardData, kind string) (string, string) {
	currentRain := precipMM(data.Precip)
	forecastRain := maxForecastRain(data.Forecast)
	switch {
	case kind == "rain" || currentRain >= 1 || forecastRain >= 70:
		return "未来几小时有雨", "降雨概率较高，\n外出建议带伞"
	case currentRain > 0 || forecastRain >= 40:
		return "可能有零星降雨", "短时可能飘雨，\n出门可备折叠伞"
	default:
		return "未来几小时少雨", "暂无明显降雨信号，\n仍建议留意临近预报"
	}
}

func weatherWarmTip(data weatherCardData, kind string) (string, string) {
	if data.MissingData {
		return "数据说明", "部分实时数据暂缺，\n未使用推测值补全"
	}
	temp, hasTemp := weatherNumber(data.Temperature)
	feels, hasFeels := weatherNumber(data.FeelsLike)
	uv, hasUV := weatherNumber(data.UV)
	wind := windNumberKmh(data.Wind)
	switch {
	case (hasTemp && temp >= 32) || (hasFeels && feels >= 34) || (hasUV && uv >= 6):
		return "温馨提示", "午后体感偏热，\n注意补水防晒"
	case hasTemp && temp <= 5:
		return "温馨提示", "早晚温度较低，\n注意添衣保暖"
	case wind >= 28:
		return "温馨提示", "风感比较明显，\n户外注意防风"
	case kind == "snow":
		return "温馨提示", "道路可能湿滑，\n出行注意防滑"
	case kind == "rain":
		return "温馨提示", "路面可能湿滑，\n通勤预留时间"
	default:
		return "温馨提示", "天气总体平稳，\n按体感增减衣物"
	}
}

func maxForecastRain(days []weatherForecastDay) float64 {
	var max float64
	for _, day := range days {
		if n, ok := weatherNumber(day.Rain); ok && n > max {
			max = n
		}
	}
	return max
}

func precipMM(value string) float64 {
	n, _ := weatherNumber(value)
	return n
}

func windNumberKmh(value string) float64 {
	n, _ := weatherNumber(value)
	return n
}

func weatherNumber(value string) (float64, bool) {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0, false
	}
	var b strings.Builder
	for _, r := range value {
		if (r >= '0' && r <= '9') || r == '-' || r == '.' {
			b.WriteRune(r)
			continue
		}
		if b.Len() > 0 {
			break
		}
	}
	if b.Len() == 0 {
		return 0, false
	}
	n, err := strconv.ParseFloat(b.String(), 64)
	return n, err == nil
}

func weatherSuggestion(data weatherCardData) string {
	if data.MissingData {
		return "部分实时天气数据暂缺，卡片仅显示 Info 返回的内容。"
	}
	switch classifyWeatherKind(data) {
	case "rain":
		return "有降雨可能，出门建议带伞并留意路面湿滑。"
	case "snow":
		return "有降雪可能，注意保暖和交通延误。"
	case "clear":
		return "天气较好，注意补水和防晒。"
	default:
		return "出门前再确认一次实时天气，按体感增减衣物。"
	}
}

func fallbackText(value, fallback string) string {
	if strings.TrimSpace(value) == "" {
		return fallback
	}
	return strings.TrimSpace(value)
}
