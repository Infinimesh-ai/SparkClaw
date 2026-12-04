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
	// Version 3 goals kept their kind; new ones have none.
	g.Kind, g.Revision = kind, 1
	return Doc{Goal: g}
}

func TestApplyUpdateKeepsDisclaimerOutOfBodyAndMarksUnread(t *testing.T) {
	doc := testDoc(t, KindTrack, CategoryFinance)
	doc.Goal.Flags.QuotaExhausted = true
	uc := UpdateContext{Operation: OperationUpdate, Trigger: TriggerSchedule, SessionID: "s", RunID: "r"}
	change, rec, err := ApplyUpdate(doc, uc, Update{Status: &Status{Headline: "h"}, Record: &RecordDraft{Outcome: OutcomeChanged, Headline: "h", Body: "正文"}}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if rec.Body != "正文" {
		t.Fatalf("body = %q", rec.Body)
	}
	if change.Goal.UnreadRecordID != rec.ID || change.Goal.Status.RecordID != rec.ID || change.Goal.Flags.QuotaExhausted {
		t.Fatalf("goal = %#v", change.Goal)
	}
	// A discussion never marks a report unread.
	_, rec, _ = ApplyUpdate(doc, UpdateContext{Operation: OperationDiscuss, Trigger: TriggerDiscuss}, Update{Notes: NotesPatch{Add: []NoteDraft{{Text: "n"}}}}, time.Now())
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
	if doc.Goal.Flags.ConsecutiveTimeouts != TimeoutStreakSuggestion {
		t.Fatalf("after timeouts %#v", doc.Goal)
	}
	c := FailedRecord(doc, uc, true, "timeout", time.Now())
	if len(c.PutQuestions) != 1 || c.PutQuestions[0].Kind != QuestionDecide {
		t.Fatalf("timeout streak did not suggest narrowing as a decision: %#v", c.PutQuestions)
	}
}

func TestTransitionsAndScheduleMarker(t *testing.T) {
	track := testDoc(t, KindTrack, CategoryNews)
	if _, err := Transition(track, StateDone, time.Now()); !errors.Is(err, ErrStateConflict) {
		t.Fatalf("a goal in setup ended: %v", err)
	}
	track.Goal.State = StateActive
	// Every goal can end in version 4.
	if c, err := Transition(track, StateDone, time.Now()); err != nil || c.Goal.State != StateDone || len(c.AppendRecords) != 1 || c.AppendRecords[0].Outcome != OutcomeDone {
		t.Fatalf("ongoing goal done = %#v %v", c, err)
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

func TestRecordFilesAreValidatedAndBecomeObjects(t *testing.T) {
	record := func(files ...FileDraft) Update {
		return Update{Status: &Status{Headline: "h"}, Record: &RecordDraft{Outcome: OutcomeChanged, Headline: "r", Files: files}}
	}
	csv := FileDraft{Title: "今日数据", MediaType: "text/csv", Content: "a,b\n1,2\n"}
	if err := ValidateUpdate(OperationUpdate, record(csv)); err != nil {
		t.Fatalf("valid file rejected: %v", err)
	}
	for name, u := range map[string]Update{
		"media type": record(FileDraft{Title: "x", MediaType: "application/pdf", Content: "x"}),
		"no title":   record(FileDraft{MediaType: "text/plain", Content: "x"}),
		"too big":    record(FileDraft{Title: "x", MediaType: "text/plain", Content: strings.Repeat("a", MaxFileBytes+1)}),
		"bad utf-8":  record(FileDraft{Title: "x", MediaType: "text/plain", Content: "\xff\xfe"}),
		"too many":   record(csv, csv, csv, csv),
		"discuss":    {Requirements: &Settings{Title: ptr("t")}, Record: &RecordDraft{Outcome: OutcomeAdjusted, Headline: "a", Files: []FileDraft{csv}}},
	} {
		op := OperationUpdate
		if name == "discuss" {
			op = OperationDiscuss
		}
		if err := ValidateUpdate(op, u); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	doc := testDoc(t, KindTrack, CategoryFinance)
	md := FileDraft{Title: "周报", MediaType: "text/markdown", Content: "# 周报"}
	change, rec, err := ApplyUpdate(doc, UpdateContext{Operation: OperationUpdate, Trigger: TriggerSchedule}, record(csv, md), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(rec.ObjectIDs) != 2 || len(change.PutObjects) != 2 || len(change.Files) != 2 {
		t.Fatalf("record %#v change objects %#v files %d", rec, change.PutObjects, len(change.Files))
	}
	want := []string{ObjectDir(doc.Goal.ID) + "/" + rec.ID + "-1.csv", ObjectDir(doc.Goal.ID) + "/" + rec.ID + "-2.md"}
	for i, o := range change.PutObjects {
		if o.ID != rec.ObjectIDs[i] || o.Path != want[i] || change.Files[i].Path != want[i] || o.GoalID != doc.Goal.ID {
			t.Fatalf("object %d = %#v file %q", i, o, change.Files[i].Path)
		}
	}
	if string(change.Files[1].Content) != "# 周报" || change.PutObjects[1].Kind != "text/markdown" {
		t.Fatalf("markdown file %#v", change.PutObjects[1])
	}
}

func TestDeleteRemembersSessionChoice(t *testing.T) {
	doc := testDoc(t, KindPlan, CategorySport)
	change, err := Delete(doc, true, time.Now())
	if err != nil || !change.Goal.Flags.DeleteSessions || change.Goal.DeletedAt == nil || change.Goal.State != StateDeleted {
		t.Fatalf("delete %#v %v", change.Goal, err)
	}
}

func ptr(s string) *string { return &s }

func TestDisclaimerOnlyFinanceAndHealth(t *testing.T) {
	for _, c := range []string{CategoryFinance, CategoryHealth} {
		if Disclaimer(c, "zh") == "" || Disclaimer(c, "en") == "" {
			t.Fatalf("%s has no disclaimer", c)
		}
	}
	for _, c := range []string{CategorySport, CategoryNews, CategoryStudy, CategoryLife, "other", ""} {
		if d := Disclaimer(c, "zh"); d != "" {
			t.Fatalf("%s disclaimer = %q", c, d)
		}
		if got := WithDisclaimer("正文", c, "zh"); got != "正文" {
			t.Fatalf("%s reply = %q", c, got)
		}
	}
	for _, d := range legacyDisclaimers {
		if got := StripDisclaimer("正文\n\n---\n" + d); got != "正文" {
			t.Fatalf("strip = %q", got)
		}
	}
	// One the model copied in itself, as the 湖人 goal's 已调整 record has it.
	copied := "目标设定确认\n- 完成标准：持续关注\n\n---\n*注：以上内容仅供参考，不能替代医生、营养师或专业教练的诊断与建议。如有身体不适，请及时就医。*"
	if got := StripDisclaimer(copied); got != "目标设定确认\n- 完成标准：持续关注" {
		t.Fatalf("strip copied = %q", got)
	}
	// A disclaimer quoted mid-text, with more after it, stays.
	quoted := "以上内容由 AI 整理生成，可能有误，请注意核实。\n然后继续写"
	if got := StripDisclaimer(quoted); got != quoted {
		t.Fatalf("strip quoted = %q", got)
	}
	if got := StripDisclaimer("正文"); got != "正文" {
		t.Fatalf("strip plain = %q", got)
	}
}
