package weather

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

func weatherForecastDate(value string, location *time.Location) (string, bool) {
	location = normalizedWeatherCardLocation(location)
	value = strings.TrimSpace(value)
	if parsed, ok := weatherTimestamp(value, location); ok {
		return parsed.In(location).Format("2006-01-02"), true
	}
	if parsed, err := time.ParseInLocation("2006-01-02", value, location); err == nil {
		return parsed.Format("2006-01-02"), true
	}
	return "", false
}

type weatherForecastSlot struct {
	Label string
	Temp  string
	Kind  string
	Rain  string
}

func weatherForecastSlots(data weatherCardData, kind string) []weatherForecastSlot {
	location := weatherCardDataLocation(data)
	slots := []weatherForecastSlot{{
		Label: "现在",
		Temp:  data.Temperature,
		Kind:  kind,
		Rain:  data.Precip,
	}}
	for _, hour := range upcomingHourlyForecast(data.Hourly, data.UpdatedAt, 5, location) {
		if len(slots) >= 6 {
			break
		}
		label := displayHourLabel(hour.Time, location)
		if label == "" {
			continue
		}
		temp := hour.Temp
		if temp == "" {
			temp = data.Temperature
		}
		slots = append(slots, weatherForecastSlot{
			Label: label,
			Temp:  temp,
			Kind:  classifyConditionText(hour.Condition),
			Rain:  hour.Rain,
		})
	}
	return slots
}

func upcomingHourlyForecast(hours []weatherForecastHour, updatedAt string, limit int, location *time.Location) []weatherForecastHour {
	if limit <= 0 || len(hours) == 0 {
		return nil
	}
	referenceTime, hasReferenceTime := weatherTimestamp(updatedAt, location)
	ref, hasRef := weatherReferenceMinute(updatedAt, location)
	out := []weatherForecastHour{}
	for _, hour := range hours {
		if forecastTime, ok := weatherTimestamp(hour.Time, location); ok && hasReferenceTime {
			if !forecastTime.After(referenceTime) {
				continue
			}
		} else if hasRef {
			minute, ok := weatherHourMinute(hour.Time)
			if ok && minute <= ref {
				continue
			}
		}
		out = append(out, hour)
		if len(out) >= limit {
			return out
		}
	}
	return out
}

func displayHourLabel(value string, location *time.Location) string {
	location = normalizedWeatherCardLocation(location)
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	if parsed, ok := weatherTimestamp(value, location); ok {
		return fmt.Sprintf("%d时", parsed.In(location).Hour())
	}
	if strings.Contains(value, ":") {
		fields := strings.Fields(value)
		if len(fields) > 0 {
			if minute, ok := weatherHourMinute(fields[len(fields)-1]); ok {
				return fmt.Sprintf("%d时", minute/60)
			}
			return fields[len(fields)-1]
		}
		if minute, ok := weatherHourMinute(value); ok {
			return fmt.Sprintf("%d时", minute/60)
		}
		return value
	}
	if n, err := strconv.Atoi(value); err == nil {
		hour := n / 100
		return fmt.Sprintf("%d时", hour)
	}
	return value
}

func weatherReferenceMinute(value string, location *time.Location) (int, bool) {
	location = normalizedWeatherCardLocation(location)
	value = strings.TrimSpace(value)
	if value == "" {
		now := weatherCardNow(location)
		return now.Hour()*60 + now.Minute(), true
	}
	if parsed, ok := weatherTimestamp(value, location); ok {
		local := parsed.In(location)
		return local.Hour()*60 + local.Minute(), true
	}
	for _, layout := range []string{
		"15:04",
		"3:04 PM",
	} {
		if parsed, err := time.ParseInLocation(layout, value, location); err == nil {
			return parsed.Hour()*60 + parsed.Minute(), true
		}
	}
	fields := strings.Fields(value)
	for i := len(fields) - 1; i >= 0; i-- {
		if minute, ok := weatherHourMinute(fields[i]); ok {
			return minute, true
		}
	}
	return 0, false
}

func weatherTimestamp(value string, location *time.Location) (time.Time, bool) {
	location = normalizedWeatherCardLocation(location)
	value = strings.TrimSpace(value)
	if value == "" {
		return time.Time{}, false
	}
	if parsed, err := time.Parse(time.RFC3339, value); err == nil {
		return parsed.In(location), true
	}
	for _, layout := range []string{
		"2006-01-02 15:04:05",
		"2006-01-02 15:04",
		"2006-01-02 3:04 PM",
		"2006-01-02T15:04:05",
		"2006-01-02T15:04",
	} {
		if parsed, err := time.ParseInLocation(layout, value, location); err == nil {
			return parsed, true
		}
	}
	return time.Time{}, false
}

func weatherHourMinute(value string) (int, bool) {
	value = strings.TrimSpace(strings.Trim(value, ","))
	if value == "" {
		return 0, false
	}
	for _, layout := range []string{"15:04", "3:04 PM"} {
		if parsed, err := time.Parse(layout, value); err == nil {
			return parsed.Hour()*60 + parsed.Minute(), true
		}
	}
	if n, err := strconv.Atoi(value); err == nil {
		hour := n / 100
		minute := n % 100
		if hour >= 0 && hour <= 23 && minute >= 0 && minute <= 59 {
			return hour*60 + minute, true
		}
	}
	return 0, false
}

func displayUpdateTime(value string, location *time.Location) string {
	location = normalizedWeatherCardLocation(location)
	value = strings.TrimSpace(value)
	for _, layout := range []string{
		"2006-01-02 15:04",
		"2006-01-02 3:04 PM",
		"15:04",
		"3:04 PM",
	} {
		if parsed, err := time.ParseInLocation(layout, value, location); err == nil {
			return parsed.Format("15:04")
		}
	}
	if parsed, err := time.Parse(time.RFC3339, value); err == nil {
		return parsed.In(location).Format("15:04")
	}
	if value == "" {
		return weatherCardNow(location).Format("15:04")
	}
	fields := strings.Fields(value)
	if len(fields) > 0 {
		last := strings.Trim(fields[len(fields)-1], ",")
		if len(last) >= 4 && strings.Contains(last, ":") {
			return last
		}
	}
	return value
}

func weatherCardNow(location *time.Location) time.Time {
	return time.Now().In(normalizedWeatherCardLocation(location))
}

func weatherCardDataLocation(data weatherCardData) *time.Location {
	return normalizedWeatherCardLocation(data.displayLocation)
}

func normalizedWeatherCardLocation(location *time.Location) *time.Location {
	if location == nil {
		return time.Local
	}
	return location
}
