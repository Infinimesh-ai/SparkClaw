package mcd

import (
	"encoding/json"
	"errors"
	"sort"
	"time"
)

func McdStores(out map[string]any) ([]map[string]any, error) {
	value, present := out["stores"]
	if !present {
		value = out["list"]
	}
	rows := McdRows(value)
	if rows == nil {
		return nil, errors.New("mcd_store_schema_changed")
	}
	normalized := []map[string]any{}
	seen := map[string]bool{}
	for _, row := range rows {
		code, validCode := McdCandidateID(mcdStoreAlias(row, "store_code", "code", "storeCode"))
		name := McdText(mcdStoreAlias(row, "name", "storeName"))
		if !validCode || name == "" || seen[code] {
			return nil, errors.New("mcd_store_schema_changed")
		}
		seen[code] = true
		address := McdText(row["address"])
		if address == "" {
			address = McdText(row["storeAddress"])
		}
		opening := McdText(row["opening_time"])
		if opening == "" {
			opening = McdText(row["startTime"])
		}
		closing := McdText(row["closing_time"])
		if closing == "" {
			closing = McdText(row["endTime"])
		}
		normalized = append(normalized, map[string]any{"store_code": code, "name": name, "address": address, "opening_time": opening, "closing_time": closing})
	}
	return normalized, nil
}

func mcdStoreAlias(row map[string]any, keys ...string) any {
	for _, key := range keys {
		if value, exists := row[key]; exists {
			return value
		}
	}
	return nil
}

func McdNamedCandidates(value any, key string) ([]map[string]any, error) {
	rows := McdRows(value)
	if rows == nil {
		return nil, errors.New("mcd_candidates_schema_changed")
	}
	seen := map[string]bool{}
	for _, row := range rows {
		id, valid := McdCandidateID(row[key])
		if !valid || McdText(row["name"]) == "" || seen[id] {
			return nil, errors.New("mcd_candidates_schema_changed")
		}
		seen[id] = true
	}
	return rows, nil
}
func McdStrings(v any) []string {
	switch values := v.(type) {
	case []string:
		return values
	case []any:
		out := []string{}
		for _, v := range values {
			if s := McdText(v); s != "" {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}
func McdPickupSlots(out map[string]any) []string {
	times := []string{}
	instants := map[string]time.Time{}
	now := time.Now()
	dates := McdRows(out["dates"])
	if dates == nil {
		return nil
	}
	for _, date := range dates {
		periods := McdRows(date["periods"])
		if periods == nil {
			return nil
		}
		for _, period := range periods {
			raw, err := json.Marshal(period["pickup_times"])
			var slots []*string
			if err != nil || json.Unmarshal(raw, &slots) != nil || slots == nil {
				return nil
			}
			for _, value := range slots {
				if value == nil {
					return nil
				}
				slot := *value
				t, err := time.Parse(time.RFC3339, slot)
				if _, seen := instants[slot]; err == nil && !seen && t.After(now) {
					instants[slot] = t
					times = append(times, slot)
				}
			}
		}
	}
	sort.SliceStable(times, func(i, j int) bool { return instants[times[i]].Before(instants[times[j]]) })
	if len(times) > 1000 {
		times = times[:1000]
	}
	return times
}
func McdMatchTime(text string, slots []string) string {
	matches := []string{}
	for _, slot := range slots {
		t, e := time.Parse(time.RFC3339, slot)
		if e != nil {
			continue
		}
		if text == slot || text == t.Format("15:04") || text == t.Format("2006-01-02 15:04") || t.Minute() == 0 && text == t.Format("15")+"点" {
			matches = append(matches, slot)
		}
	}
	if len(matches) == 1 {
		return matches[0]
	}
	return ""
}
func McdUniqueText(text string, rows []map[string]any, key string) string {
	if text == "" {
		return ""
	}
	found := ""
	for _, row := range rows {
		if text == McdText(row["name"]) || text == McdText(row[key]) {
			if found != "" {
				return ""
			}
			found = McdText(row[key])
		}
	}
	return found
}
func McdAmountNumberValue(v any) (int64, bool) {
	raw, ok := v.(float64)
	if !ok {
		if n, yes := v.(int); yes {
			raw = float64(n)
		} else {
			return 0, false
		}
	}
	if raw <= 0 || raw > 1000000 {
		return 0, false
	}
	c := int64(raw*100 + 0.0000001)
	return c, raw-float64(c)/100 < 0.00000001
}

// McdEarliestSlot returns the first chronologically ordered slot after after.
func McdEarliestSlot(slots []string, after time.Time) string {
	for _, slot := range slots {
		if t, err := time.Parse(time.RFC3339, slot); err == nil && t.After(after) {
			return slot
		}
	}
	return ""
}
