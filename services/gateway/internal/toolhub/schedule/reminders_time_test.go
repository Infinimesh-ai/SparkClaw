package schedule

import (
	"testing"
	"time"
)

func TestParseReminderTimeAcceptsLocalWallClockWithSeconds(t *testing.T) {
	location, err := time.LoadLocation("America/Los_Angeles")
	if err != nil {
		t.Skip("zoneinfo unavailable")
	}
	want := time.Date(2026, 11, 28, 9, 0, 0, 0, location)
	for _, value := range []string{"2026-11-28T09:00:00", "2026-11-28 09:00:00", "2026-11-28T09:00", "2026-11-28 09:00", "2026-11-28T09:00:00-08:00"} {
		got, err := parseReminderTimeInTimezone(value, "America/Los_Angeles")
		if err != nil || !got.Equal(want) {
			t.Fatalf("%q parsed as %v, %v; want %v", value, got, err, want)
		}
	}
	if _, err := parseReminderTimeInTimezone("明天 9 点", "America/Los_Angeles"); err == nil {
		t.Fatal("an unparseable due_time was accepted")
	}
}
