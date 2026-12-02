package goal

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func testDoc(t *testing.T, kind, category string) Doc {
	t.Helper()
	g, err := NewGoal(NewGoalInput{OwnerID: "o", Kind: kind, Category: category, Request: "每天收盘后告诉我大盘"}, time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	g.Revision = 1
	return Doc{Goal: g}
}

func TestValidateUpdatePerOperation(t *testing.T) {
	title := "新名"
	status := &Status{Headline: "h"}
	record := &RecordDraft{Outcome: OutcomeChanged, Headline: "r"}
	adjusted := &RecordDraft{Outcome: OutcomeAdjusted, Headline: "改了"}
	settings := &Settings{Title: &title}
	cases := []struct {
		op    string
		u     Update
		valid bool
	}{
		{OperationView, Update{}, true},
		{OperationView, Update{NotesAdd: []string{"x"}}, false},
		{OperationDiscuss, Update{NotesAdd: []string{"x"}}, true},
		{OperationDiscuss, Update{Status: status}, false},
		{OperationDiscuss, Update{Settings: settings, Record: adjusted}, true},
		{OperationDiscuss, Update{Settings: settings}, false},
		{OperationEdit, Update{Settings: settings, Record: adjusted}, true},
		{OperationEdit, Update{Settings: settings, Record: adjusted, Status: status}, false},
		{OperationUpdate, Update{Status: status, Record: record}, true},
		{OperationUpdate, Update{Status: status}, false},
		{OperationUpdate, Update{Record: adjusted}, false},
		{OperationUpdate, Update{Record: record, Settings: settings}, false},
		{OperationNote, Update{NotesAdd: []string{"x"}}, true},
		{OperationNote, Update{Record: record}, false},
		{OperationCreate, Update{Settings: settings}, true},
		{OperationCreate, Update{Status: status}, false},
	}
	for i, c := range cases {
		err := ValidateUpdate(c.op, c.u)
		if (err == nil) != c.valid {
			t.Errorf("case %d %s: err = %v, want valid=%v", i, c.op, err, c.valid)
		}
		if err != nil && !errors.Is(err, ErrInvalid) {
			t.Errorf("case %d: error %v is not ErrInvalid", i, err)
		}
	}
}

func TestApplyUpdateAppendsDisclaimerOnceAndMarksUnread(t *testing.T) {
	doc := testDoc(t, KindTrack, CategoryFinance)
	doc.Goal.Flags.QuotaExhausted = true
	uc := UpdateContext{Operation: OperationUpdate, Trigger: TriggerSchedule, SessionID: "s", RunID: "r"}
	change, rec, err := ApplyUpdate(doc, uc, Update{Status: &Status{Headline: "h"}, Record: &RecordDraft{Outcome: OutcomeChanged, Headline: "h", Body: "正文"}}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	d := Disclaimer(CategoryFinance, "zh")
	if strings.Count(rec.Body, d) != 1 || WithDisclaimer(rec.Body, CategoryFinance, "zh") != rec.Body {
		t.Fatalf("body = %q", rec.Body)
	}
	if change.Goal.UnreadRecordID != rec.ID || change.Goal.Status.RecordID != rec.ID || change.Goal.Flags.QuotaExhausted {
		t.Fatalf("goal = %#v", change.Goal)
	}
	// A discussion never marks a report unread.
	_, rec, _ = ApplyUpdate(doc, UpdateContext{Operation: OperationDiscuss, Trigger: TriggerDiscuss}, Update{NotesAdd: []string{"n"}}, time.Now())
	if rec != nil {
		t.Fatal("discussion wrote a record")
	}
}

func TestQuotaAndTimeoutRecords(t *testing.T) {
	doc := testDoc(t, KindTrack, CategoryNews)
	doc.Goal.Status = Status{Headline: "昨天的结论"}
	uc := UpdateContext{Operation: OperationUpdate, Trigger: TriggerSchedule}
	quota := QuotaRecord(doc, uc, time.Now())
	if quota.Goal.Status.Headline != "昨天的结论" || !quota.Goal.Flags.QuotaExhausted || quota.AppendRecords[0].Outcome != OutcomeQuota {
		t.Fatalf("quota = %#v", quota)
	}
	for i := 1; i <= TimeoutStreakSuggestion; i++ {
		c := FailedRecord(doc, uc, true, "timeout", time.Now())
		doc.Goal = c.Goal
		if c.AppendRecords[0].Outcome != OutcomeFailed {
			t.Fatalf("outcome %q", c.AppendRecords[0].Outcome)
		}
	}
	if doc.Goal.Flags.ConsecutiveTimeouts != TimeoutStreakSuggestion || len(doc.Goal.Status.NextSteps) == 0 {
		t.Fatalf("after timeouts %#v", doc.Goal)
	}
}

func TestTransitionsAndScheduleMarker(t *testing.T) {
	track := testDoc(t, KindTrack, CategoryNews)
	track.Goal.State = StateActive
	if _, err := Transition(track, StateDone, time.Now()); !errors.Is(err, ErrStateConflict) {
		t.Fatalf("track goal done err = %v", err)
	}
	if c, err := Transition(track, StatePaused, time.Now()); err != nil || c.Goal.State != StatePaused {
		t.Fatalf("pause = %v %v", c.Goal.State, err)
	}
	plan := testDoc(t, KindPlan, CategorySport)
	plan.Goal.State = StateActive
	if c, err := Transition(plan, StateDone, time.Now()); err != nil || c.Goal.CompletedAt == nil {
		t.Fatalf("plan done = %#v %v", c.Goal, err)
	}
	if id, ok := ScheduleGoalID(ScheduleText("goal_1")); !ok || id != "goal_1" {
		t.Fatal("schedule marker round trip")
	}
	if _, ok := ScheduleGoalID("每天提醒我喝水"); ok {
		t.Fatal("ordinary reminder read as a goal check")
	}
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC) // 18:00 in Shanghai
	if due := NextDailyDue("17:40", "Asia/Shanghai", now); due != time.Date(2026, 12, 2, 9, 40, 0, 0, time.UTC) {
		t.Fatalf("due = %v", due)
	}
	if due := NextDailyDue("21:00", "Asia/Shanghai", now); due != time.Date(2026, 12, 1, 13, 0, 0, 0, time.UTC) {
		t.Fatalf("due = %v", due)
	}
}
