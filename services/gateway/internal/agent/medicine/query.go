package medicine

import (
	"encoding/json"
	"sort"
	"time"

	medicinesvc "github.com/Chiiz0/SparkClaw/services/gateway/internal/medicine"
)

func MedicineQueryProjection(items []medicinesvc.Item, today string) string {
	items = append([]medicinesvc.Item{}, items...)
	// Keep equal-name records together; order each group by its earliest expiry.
	earliest := map[string]string{}
	for _, item := range items {
		name := medicinesvc.NormalizeName(item.Name)
		date := item.ExpiresOn
		if date == "" {
			date = "9999-12-31"
		}
		if old, ok := earliest[name]; !ok || date < old {
			earliest[name] = date
		}
	}
	sort.SliceStable(items, func(i, j int) bool {
		a, b := medicinesvc.NormalizeName(items[i].Name), medicinesvc.NormalizeName(items[j].Name)
		if earliest[a] != earliest[b] {
			return earliest[a] < earliest[b]
		}
		if a != b {
			return a < b
		}
		x, y := items[i].ExpiresOn, items[j].ExpiresOn
		if x == "" {
			x = "9999-12-31"
		}
		if y == "" {
			y = "9999-12-31"
		}
		return x < y
	})
	day, _ := time.Parse("2006-01-02", today)
	rows := []map[string]any{}
	for _, item := range items {
		status := "unknown"
		var days any
		if item.NoExpiry {
			status = "no_expiry"
		} else if expiry, err := time.Parse("2006-01-02", item.ExpiresOn); err == nil {
			n := int(expiry.Sub(day).Hours() / 24)
			days = n
			status = "ok"
			if n < 0 {
				status = "expired"
			} else if n <= 30 {
				status = "expiring"
			}
		}
		notes := []rune(item.Notes)
		if len(notes) > 120 {
			notes = notes[:120]
		}
		rows = append(rows, map[string]any{"name": item.Name, "category": medicineLabel(item.Category), "quantity": item.Quantity, "unit": medicineLabel(item.Unit), "expires_on": item.ExpiresOn, "no_expiry": item.NoExpiry, "status": status, "days_left": days, "location": item.Location, "usage": item.Usage, "notes": string(notes)})
	}
	encode := func() []byte {
		raw, _ := json.Marshal(map[string]any{"today": today, "total": len(items), "truncated": len(rows) < len(items), "items": rows})
		return raw
	}
	raw := encode()
	for _, key := range []string{"notes", "usage"} {
		if len(raw) <= 48<<10 {
			break
		}
		for _, row := range rows {
			delete(row, key)
		}
		raw = encode()
	}
	if len(raw) > 48<<10 {
		all := rows
		lo, hi := 0, len(all)
		for lo < hi {
			mid := (lo + hi + 1) / 2
			rows = all[:mid]
			if len(encode()) <= 48<<10 {
				lo = mid
			} else {
				hi = mid - 1
			}
		}
		rows = all[:lo]
		raw = encode()
	}
	return string(raw)
}
