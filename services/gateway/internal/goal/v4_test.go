package goal

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/textlang"
)

var t0 = time.Date(2026, 12, 1, 13, 0, 0, 0, time.UTC) // 21:00 in Shanghai, a Tuesday

func activeDoc(t *testing.T, category string, items ...WatchItem) Doc {
	t.Helper()
	doc := testDoc(t, "", category)
	doc.Goal.State = StateActive
	for i := range items {
		items[i].GoalID, items[i].Position = doc.Goal.ID, i+1
		if items[i].ID == "" {
			items[i].ID = NewID("gwi")
		}
	}
	doc.WatchItems = items
	return doc
}

// apply folds a change into a document as a store would (records newest
// first, seqs assigned).
func apply(doc Doc, c Change) Doc {
	next := doc.Clone()
	next.Goal = CloneGoal(c.Goal)
	next.Goal.Revision++
	var seq int64
	for _, r := range next.Records {
		if r.Seq > seq {
			seq = r.Seq
		}
	}
	records := []Record{}
	for i := len(c.AppendRecords) - 1; i >= 0; i-- {
		r := c.AppendRecords[i]
		r.Seq = seq + int64(i) + 1
		records = append(records, r)
	}
	for _, r := range next.Records {
		for _, p := range c.PatchRecords {
			if p.ID == r.ID {
				if p.Outcome != "" {
					r.Outcome = p.Outcome
				}
				if p.Body != "" {
					r.Body = p.Body
				}
				if p.Headline != "" {
					r.Headline = p.Headline
				}
				r.CompletedAt = p.CompletedAt
			}
		}
		records = append(records, r)
	}
	next.Records, next.RecordCount = records, len(records)
	for _, w := range c.PutWatchItems {
		found := false
		for i := range next.WatchItems {
			if next.WatchItems[i].ID == w.ID {
				next.WatchItems[i], found = w, true
			}
		}
		if !found {
			next.WatchItems = append(next.WatchItems, w)
		}
	}
	for _, q := range c.PutQuestions {
		found := false
		for i := range next.Questions {
			if next.Questions[i].ID == q.ID {
				next.Questions[i], found = q, true
			}
		}
		if !found {
			next.Questions = append(next.Questions, q)
		}
	}
	for _, n := range c.PutNotes {
		found := false
		for i := range next.Notes {
			if next.Notes[i].ID == n.ID {
				next.Notes[i], found = n, true
			}
		}
		if !found {
			next.Notes = append(next.Notes, n)
		}
	}
	next.Digests = append(append([]Digest{}, c.AppendDigests...), next.Digests...)
	next.Unreviewed = 0
	for _, r := range next.Records {
		if r.Seq > next.Goal.LastReviewSeq && r.Outcome != OutcomeDigest {
			next.Unreviewed++
		}
	}
	return next
}

func TestValidateUpdatePerOperationTable(t *testing.T) {
	title := "新名"
	status := &Status{Headline: "h"}
	record := &RecordDraft{Outcome: OutcomeChanged, Headline: "r"}
	awaiting := &RecordDraft{Outcome: OutcomeAwaiting, Headline: "等你汇报"}
	adjusted := &RecordDraft{Outcome: OutcomeAdjusted, Headline: "改了"}
	digestRec := &RecordDraft{Outcome: OutcomeDigest}
	req := &RequirementsPatch{Title: &title}
	value := "5 公里"
	valueOp := []WatchItemOp{{ID: "gwi_1", Op: WatchUpsert, Value: &value}}
	newItem := []WatchItemOp{{Op: WatchUpsert, Name: "跑步", Need: "今天跑了没有", Source: SourceUser}}
	removeItem := []WatchItemOp{{ID: "gwi_1", Op: WatchRemove}}
	plan := &Plan{CurrentActions: []PlanAction{{Text: "周六长跑", Who: WhoUser}}}
	asks := []AskDraft{{ItemID: "gwi_1", Text: "今天跑了吗？", Options: []string{"跑了", "没跑"}}}
	decision := []DecisionDraft{{Text: "周六补跑还是顺延？", Options: []string{"补跑", "顺延"}}}
	proposal := []DecisionDraft{{Text: "要不要改成每周看一次？", Proposal: &Proposal{Requirements: &RequirementsPatch{Cadence: &Cadence{Kind: CadenceWeekdays, Weekdays: []int{1}, Time: "08:00"}}}}}
	emptyProposal := []DecisionDraft{{Text: "空提议", Proposal: &Proposal{}}}
	answered := []Answered{{QuestionID: "gq_1", Value: "跑了"}}
	digest := &DigestDraft{Summary: "本周跑了 3 次", Body: "正文"}
	notes := NotesPatch{Add: []NoteDraft{{Text: "膝盖有旧伤", Kind: NoteFact}}}
	verify := NotesPatch{Verify: []NoteVerify{{ID: "gnote_1", Kind: NoteFact}}}
	cases := []struct {
		scope string
		u     Update
		valid bool
	}{
		{OperationView, Update{}, true},
		{OperationView, Update{Notes: notes}, false},
		{OperationView, Update{Record: record}, false},

		{OperationDiscuss, Update{Notes: notes}, true},
		{OperationDiscuss, Update{Answered: answered}, true},
		{OperationDiscuss, Update{Status: status}, false},
		{OperationDiscuss, Update{Requirements: req, Record: adjusted}, true},
		{OperationDiscuss, Update{WatchItems: newItem, Record: adjusted}, true},
		{OperationDiscuss, Update{Requirements: req}, false},
		{OperationDiscuss, Update{Record: record}, false},
		{OperationDiscuss, Update{Asks: asks}, false},
		{OperationDiscuss, Update{DecisionsAdd: decision}, false},

		{OperationEdit, Update{Requirements: req, Record: adjusted}, true},
		{OperationEdit, Update{Plan: plan, Record: adjusted}, true},
		{OperationEdit, Update{WatchItems: removeItem, Record: adjusted}, true},
		{OperationEdit, Update{Requirements: req}, false},
		{OperationEdit, Update{Record: adjusted}, false},
		{OperationEdit, Update{Requirements: req, Record: adjusted, Status: status}, false},

		{OperationUpdate, Update{Status: status, Record: record}, true},
		{OperationUpdate, Update{WatchItems: valueOp, Status: status, Record: record}, true},
		{OperationUpdate, Update{Asks: asks, Record: awaiting}, true},
		{OperationUpdate, Update{DecisionsAdd: proposal, Record: record}, true},
		{OperationUpdate, Update{DecisionsAdd: emptyProposal, Record: record}, false},
		{OperationUpdate, Update{Status: status}, false},
		{OperationUpdate, Update{Record: adjusted}, false},
		{OperationUpdate, Update{Record: record, Requirements: req}, false},
		{OperationUpdate, Update{Record: record, Plan: plan}, false},
		{OperationUpdate, Update{Record: record, WatchItems: newItem}, false},
		{OperationUpdate, Update{Record: record, WatchItems: removeItem}, false},
		{OperationUpdate, Update{Record: record, Digest: digest}, false},

		{ScopeAnswerAsk, Update{WatchItems: valueOp, Status: status, Record: record}, true},
		{ScopeAnswerAsk, Update{}, true},
		{ScopeAnswerAsk, Update{Record: awaiting}, false},
		{ScopeAnswerAsk, Update{WatchItems: newItem}, false},
		{ScopeAnswerAsk, Update{Asks: asks}, false},
		{ScopeAnswerAsk, Update{Requirements: req, Record: adjusted}, false},

		{ScopeAnswerDecide, Update{Plan: plan, Record: adjusted}, true},
		{ScopeAnswerDecide, Update{}, true},
		{ScopeAnswerDecide, Update{Plan: plan}, false},
		{ScopeAnswerDecide, Update{Status: status}, false},

		{OperationReview, Update{Digest: digest}, true},
		{OperationReview, Update{Digest: digest, Record: digestRec, Notes: verify, DecisionsAdd: proposal}, true},
		{OperationReview, Update{Notes: notes}, false},
		{OperationReview, Update{Digest: digest, Requirements: req}, false},
		{OperationReview, Update{Digest: digest, WatchItems: valueOp}, false},
		{OperationReview, Update{Digest: digest, Plan: plan}, false},
		{OperationReview, Update{Digest: digest, Record: record}, false},
		{OperationReview, Update{Digest: &DigestDraft{Summary: "s", Body: strings.Repeat("字", DigestMaxChars+1)}}, false},

		{OperationCreate, Update{Requirements: req, WatchItems: newItem, Plan: plan}, true},
		{OperationCreate, Update{Status: status}, false},
		{OperationCreate, Update{Record: record}, false},

		{OperationNote, Update{Notes: notes}, true},
		{OperationNote, Update{Record: record}, false},
		{OperationNote, Update{Notes: verify}, false},
	}
	for i, c := range cases {
		err := ValidateUpdate(c.scope, c.u)
		if (err == nil) != c.valid {
			t.Errorf("case %d %s: err = %v, want valid=%v", i, c.scope, err, c.valid)
		}
		if err != nil && !errors.Is(err, ErrInvalid) {
			t.Errorf("case %d: error %v is not ErrInvalid", i, err)
		}
	}
}

func TestCadenceTextParseAndRecurrence(t *testing.T) {
	cases := []struct {
		text       string
		want       Cadence
		recurrence string
	}{
		{"每周一三五 21:00", Cadence{Kind: CadenceWeekdays, Weekdays: []int{1, 3, 5}, Time: "21:00"}, "weekdays:1,3,5"},
		{"每个工作日 17:40", Cadence{Kind: CadenceWeekdays, Weekdays: []int{1, 2, 3, 4, 5}, Time: "17:40"}, "weekdays:1,2,3,4,5"},
		{"每 3 天 08:00", Cadence{Kind: CadenceEveryNDays, N: 3, Time: "08:00"}, "every 3 days"},
		{"每天 21:00", Cadence{Kind: CadenceDaily, Time: "21:00"}, "daily"},
		{"每天晚上9点", Cadence{Kind: CadenceDaily, Time: "21:00"}, "daily"},
		{"周六、周日 10:30", Cadence{Kind: CadenceWeekdays, Weekdays: []int{6}, Time: "10:30"}, "weekdays:6"},
		{"Every Mon, Wed at 07:15", Cadence{Kind: CadenceWeekdays, Weekdays: []int{1, 3}, Time: "07:15"}, "weekdays:1,3"},
	}
	for _, c := range cases {
		got, ok := ParseCadence(c.text)
		if !ok || !got.Same(c.want) {
			t.Errorf("ParseCadence(%q) = %#v %v, want %#v", c.text, got, ok, c.want)
			continue
		}
		if r := got.Normalize().Recurrence(); r != c.recurrence {
			t.Errorf("%q recurrence = %q", c.text, r)
		}
	}
	if _, ok := ParseCadence("随便"); ok {
		t.Fatal("parsed a cadence without a time")
	}
	c := Cadence{Kind: CadenceWeekdays, Weekdays: []int{5, 1, 3}, Time: "21:00"}.Normalize()
	if c.Text(true) != "每周一三五 21:00" || !c.Valid() {
		t.Fatalf("text %q", c.Text(true))
	}
	back, ok := ParseCadence(c.Text(true))
	if !ok || !back.Same(c) {
		t.Fatal("cadence text does not round trip")
	}
	// t0 is Tuesday 21:00 in Shanghai: the next Mon/Wed/Fri 21:00 is Wednesday.
	if due := c.NextDue("Asia/Shanghai", t0); !due.Equal(t0.Add(24 * time.Hour)) {
		t.Fatalf("next due %v", due)
	}
	for _, bad := range []Cadence{{Kind: CadenceWeekdays, Time: "21:00"}, {Kind: CadenceEveryNDays, N: 1, Time: "08:00"}, {Kind: CadenceDaily, Time: "25:00"}, {Kind: "weekly", Time: "08:00"}} {
		if bad.Valid() {
			t.Errorf("%#v valid", bad)
		}
	}
}

func TestPatchDailyTimeKeepsRhythmAndRecordsOldValue(t *testing.T) {
	doc := activeDoc(t, CategorySport)
	doc.Goal.Cadence = Cadence{Kind: CadenceWeekdays, Weekdays: []int{1, 3, 5}, Time: "21:00"}
	tm := "20:30"
	c, err := Patch(doc, PatchInput{DailyTime: &tm}, "", t0)
	if err != nil {
		t.Fatal(err)
	}
	if !c.Goal.Cadence.Same(Cadence{Kind: CadenceWeekdays, Weekdays: []int{1, 3, 5}, Time: "20:30"}) || c.Goal.DailyTime != "20:30" {
		t.Fatalf("cadence %#v daily %q", c.Goal.Cadence, c.Goal.DailyTime)
	}
	if len(c.AppendRecords) != 1 || c.AppendRecords[0].Outcome != OutcomeAdjusted || !strings.Contains(c.AppendRecords[0].Body, "原来是「每周一三五 21:00」") {
		t.Fatalf("record %#v", c.AppendRecords)
	}
	done, bounds := "跑完半马", []string{"不安排连续两天跑步"}
	c, err = Patch(doc, PatchInput{DoneCriteria: &done, Boundaries: &bounds}, "", t0)
	if err != nil || c.Goal.DoneCriteria != done || len(c.Goal.Boundaries) != 1 || !strings.Contains(c.AppendRecords[0].Body, "持续关注") {
		t.Fatalf("patch %#v %v", c, err)
	}
	if _, err := Patch(doc, PatchInput{Cadence: &Cadence{Kind: CadenceWeekdays, Time: "21:00"}}, "", t0); !errors.Is(err, ErrInvalid) {
		t.Fatalf("invalid cadence accepted: %v", err)
	}
}

func runItem() WatchItem {
	return WatchItem{ID: "gwi_run", Name: "跑步", Need: "今天跑了没有、跑了多少", Source: SourceUser, Target: &Target{Value: 3, Unit: "次", Period: "每周"}}
}

func TestAsksDoNotPileUpExpireAndAnswerCompletesTheSameRecord(t *testing.T) {
	doc := activeDoc(t, CategorySport, runItem(), WatchItem{ID: "gwi_news", Name: "研究", Need: "减脂研究", Source: SourceExternal})
	check := func(doc Doc) (Doc, *Record) {
		uc := UpdateContext{Operation: OperationUpdate, Trigger: TriggerSchedule}
		u := Update{Asks: []AskDraft{{ItemID: "gwi_run", Text: "今天跑了吗？", Options: []string{"跑了", "没跑"}}, {ItemID: "gwi_news", Text: "不能问外部项"}},
			Record: &RecordDraft{Outcome: OutcomeAwaiting, Headline: "等你汇报"}}
		c, rec, err := ApplyUpdate(doc, uc, u, t0)
		if err != nil {
			t.Fatal(err)
		}
		return apply(doc, c), rec
	}
	doc, first := check(doc)
	if !doc.Awaiting() || doc.NeedsInput() || len(doc.OpenQuestions(QuestionAsk)) != 1 || first.Outcome != OutcomeAwaiting {
		t.Fatalf("after first check: awaiting=%v needs=%v asks=%#v", doc.Awaiting(), doc.NeedsInput(), doc.OpenQuestions(QuestionAsk))
	}
	// A manual check with the ask still open does not ask again.
	doc, second := check(doc)
	if len(doc.OpenQuestions(QuestionAsk)) != 1 || second.Outcome != OutcomeUnchanged {
		t.Fatalf("asks piled up: %#v, outcome %q", doc.OpenQuestions(QuestionAsk), second.Outcome)
	}
	// The next check point expires it; its record becomes missed.
	c, ok := ExpireAsks(doc, t0.Add(24*time.Hour))
	if !ok {
		t.Fatal("nothing expired")
	}
	doc = apply(doc, c)
	if doc.Awaiting() {
		t.Fatal("ask still open")
	}
	if r, _ := doc.Record(first.ID); r.Outcome != OutcomeMissed {
		t.Fatalf("first record %q", r.Outcome)
	}
	// Ask again, then answer: the value is written and the same record completed.
	doc, third := check(doc)
	q := doc.OpenQuestions(QuestionAsk)[0]
	count := len(doc.Records)
	five := "5 公里"
	uc := UpdateContext{Operation: OperationAnswer, Trigger: TriggerAnswer, Question: &q, Answer: "跑了"}
	c, rec, err := ApplyUpdate(doc, uc, Update{WatchItems: []WatchItemOp{{ID: "gwi_run", Op: WatchUpsert, Value: &five}, {ID: "gwi_news", Op: WatchUpsert, Value: &five}},
		Status: &Status{Headline: "本周 2/3 次", Progress: &Progress{Current: 2, Target: 3}}, Record: &RecordDraft{Outcome: OutcomeChanged, Headline: "跑了 5 公里", Body: "今天跑了 5 公里"}}, t0.Add(25*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if rec != nil || len(c.AppendRecords) != 0 {
		t.Fatalf("an answer appended a record: %#v", c.AppendRecords)
	}
	doc = apply(doc, c)
	if len(doc.Records) != count {
		t.Fatal("record count changed")
	}
	if r, _ := doc.Record(third.ID); r.Outcome != OutcomeChanged || r.CompletedAt == nil || !strings.Contains(r.Body, "5 公里") {
		t.Fatalf("record not completed: %#v", r)
	}
	if w, _ := doc.WatchItem("gwi_run"); w.Value != "5 公里" {
		t.Fatalf("item value %q", w.Value)
	}
	if w, _ := doc.WatchItem("gwi_news"); w.Value != "" {
		t.Fatal("an answer wrote another item")
	}
	if doc.Awaiting() || doc.Goal.Status.Progress == nil {
		t.Fatal("answer did not close the ask or update the status")
	}
}

func TestProposalAgreeWritesWithoutModelDeclineStaysQuiet(t *testing.T) {
	doc := activeDoc(t, CategoryNews, WatchItem{ID: "gwi_ai", Name: "AI 新闻", Need: "AI 行业要闻", Source: SourceExternal})
	doc.Goal.Cadence = DailyCadence("08:00")
	weekly := Cadence{Kind: CadenceWeekdays, Weekdays: []int{1}, Time: "08:00"}
	review := func(doc Doc) Doc {
		c, _, err := ApplyUpdate(doc, UpdateContext{Operation: OperationReview, Trigger: TriggerReview}, Update{
			Digest:       &DigestDraft{Summary: "一周没有新内容", Body: "正文"},
			DecisionsAdd: []DecisionDraft{{Text: "要不要改成每周看一次？", Proposal: &Proposal{Requirements: &RequirementsPatch{Cadence: &weekly}}}},
		}, t0)
		if err != nil {
			t.Fatal(err)
		}
		return apply(doc, c)
	}
	doc = review(doc)
	decisions := doc.OpenQuestions(QuestionDecide)
	if len(decisions) != 1 || decisions[0].Proposal == nil || decisions[0].Options[0] != "同意" || !doc.NeedsInput() {
		t.Fatalf("decisions %#v", decisions)
	}
	// Not answering changes nothing.
	if !doc.Goal.Cadence.Same(DailyCadence("08:00")) {
		t.Fatal("cadence changed without an answer")
	}
	c, stale, end, err := AnswerProposal(doc, decisions[0].ID, "同意", "", t0)
	if err != nil || stale || end {
		t.Fatalf("agree: %v stale=%v end=%v", err, stale, end)
	}
	agreed := apply(doc, c)
	if !agreed.Goal.Cadence.Same(weekly) || agreed.NeedsInput() || len(c.AppendRecords) != 1 || !strings.Contains(c.AppendRecords[0].Headline, "按静思的建议") {
		t.Fatalf("agree did not write: %#v", c)
	}
	// Declining keeps the cadence, writes a decision note and keeps quiet.
	c, _, _, err = AnswerProposal(doc, decisions[0].ID, "不用了", "", t0)
	if err != nil {
		t.Fatal(err)
	}
	declined := apply(doc, c)
	if !declined.Goal.Cadence.Same(DailyCadence("08:00")) || len(c.PutNotes) != 1 || c.PutNotes[0].Kind != NoteDecision {
		t.Fatalf("decline %#v", c)
	}
	again := review(declined)
	if again.NeedsInput() {
		t.Fatal("the declined proposal came back within 30 days")
	}
	// A proposal whose base changed is stale and not written.
	stalePatch := declined
	stalePatch.Questions = doc.Questions
	stalePatch.Goal.Cadence = DailyCadence("09:00")
	c, stale, _, err = AnswerProposal(stalePatch, decisions[0].ID, "同意", "", t0)
	if err != nil || !stale || len(c.AppendRecords) != 0 || c.Goal.Cadence.Time != "09:00" {
		t.Fatalf("stale proposal: %v stale=%v %#v", err, stale, c.Goal.Cadence)
	}
	// Dismissing is 不用了.
	c, err = Dismiss(doc, decisions[0].ID, t0)
	if err != nil || len(c.PutQuestions) != 1 || c.PutQuestions[0].State != QuestionDismissed {
		t.Fatalf("dismiss %#v %v", c, err)
	}
	if _, err := Dismiss(apply(doc, c), decisions[0].ID, t0); !errors.Is(err, ErrStateConflict) {
		t.Fatalf("dismissed twice: %v", err)
	}
}

func TestOrdinaryDecisionAnswerIsAnEdit(t *testing.T) {
	doc := activeDoc(t, CategorySport, runItem())
	c, _, _ := ApplyUpdate(doc, UpdateContext{Operation: OperationUpdate, Trigger: TriggerSchedule}, Update{
		DecisionsAdd: []DecisionDraft{{Text: "周六补跑还是顺延？", Options: []string{"周六补跑", "顺延"}}},
		Record:       &RecordDraft{Outcome: OutcomeUnchanged, Headline: "周三没跑"}}, t0)
	if c.AppendRecords[0].Outcome != OutcomeNeedsInput {
		t.Fatalf("outcome %q", c.AppendRecords[0].Outcome)
	}
	doc = apply(doc, c)
	q := doc.OpenQuestions(QuestionDecide)[0]
	uc := UpdateContext{Operation: OperationAnswer, Trigger: TriggerAnswer, Question: &q, Answer: "周六补跑"}
	c, rec, err := ApplyUpdate(doc, uc, Update{Plan: &Plan{CurrentActions: []PlanAction{{Text: "周六 10 公里", Who: WhoUser}}}, Record: &RecordDraft{Outcome: OutcomeAdjusted, Headline: "周六补跑"}}, t0)
	if err != nil || rec == nil || rec.Outcome != OutcomeAdjusted || rec.Trigger != TriggerAnswer {
		t.Fatalf("answer %#v %v", rec, err)
	}
	if apply(doc, c).NeedsInput() {
		t.Fatal("decision still open")
	}
	if _, _, _, err := AnswerProposal(doc, q.ID, "同意", "", t0); !errors.Is(err, ErrNotFound) {
		t.Fatalf("ordinary decision answered as a proposal: %v", err)
	}
}

func TestReviewThresholdsAndModelRecords(t *testing.T) {
	defer func(a, b, c int) { ReviewMinRecords, ReviewMinDays, ReviewMaxUnsummarized = a, b, c }(ReviewMinRecords, ReviewMinDays, ReviewMaxUnsummarized)
	ReviewMinRecords, ReviewMinDays, ReviewMaxUnsummarized = 7, 7, 10
	doc := activeDoc(t, CategoryNews)
	doc.Goal.CreatedAt = t0.Add(-2 * 24 * time.Hour)
	add := func(doc Doc, outcome string) Doc {
		c, _, err := ApplyUpdate(doc, UpdateContext{Operation: OperationUpdate, Trigger: TriggerSchedule}, Update{Record: &RecordDraft{Outcome: outcome, Headline: "h"}}, t0)
		if err != nil {
			t.Fatal(err)
		}
		return apply(doc, c)
	}
	for i := 0; i < 6; i++ {
		doc = add(doc, OutcomeUnchanged)
	}
	if ReviewDue(doc, t0) {
		t.Fatal("review due after 6 records")
	}
	doc = add(doc, OutcomeChanged)
	if !ReviewDue(doc, t0) {
		t.Fatal("review not due after 7 records")
	}
	queued := doc
	queued.Goal.Flags.ReviewQueued = true
	if ReviewDue(queued, t0) {
		t.Fatal("a second review queued")
	}
	// Seven days since the last review with a new record.
	few := add(activeDoc(t, CategoryNews), OutcomeChanged)
	few.Goal.CreatedAt = t0.Add(-8 * 24 * time.Hour)
	if !ReviewDue(few, t0) {
		t.Fatal("7-day review not due")
	}
	// The digest covers the records; the model reads only later ones.
	c, rec, err := ApplyUpdate(doc, UpdateContext{Operation: OperationReview, Trigger: TriggerReview}, Update{Digest: &DigestDraft{PeriodFrom: "11/25", PeriodTo: "12/1", Summary: "大模型价格战", Body: "正文"}}, t0)
	if err != nil || rec == nil || rec.Outcome != OutcomeDigest || len(c.AppendDigests) != 1 {
		t.Fatalf("review %#v %v", c, err)
	}
	doc = apply(doc, c)
	dg, _ := doc.LatestDigest()
	if dg.FromSeq != 1 || dg.ToSeq != 7 || doc.Goal.LastReviewSeq != 7 || doc.Goal.UnreadDigestID != dg.ID || doc.Unreviewed != 0 {
		t.Fatalf("digest %#v goal %d unreviewed %d", dg, doc.Goal.LastReviewSeq, doc.Unreviewed)
	}
	if len(doc.ModelRecords()) != 0 {
		t.Fatalf("model reads %d records after the digest", len(doc.ModelRecords()))
	}
	doc = add(doc, OutcomeChanged)
	if got := doc.ModelRecords(); len(got) != 1 || got[0].Seq != 9 {
		t.Fatalf("model records %#v", got)
	}
	// More records than the model reads trigger at once, even when reviews
	// keep failing and the other thresholds are far away.
	ReviewMinRecords, ReviewMinDays = 100, 100
	for i := 0; i < 9; i++ {
		doc = add(doc, OutcomeUnchanged)
	}
	if ReviewDue(doc, t0) {
		t.Fatal("due at 10 unsummarized records")
	}
	doc = add(doc, OutcomeUnchanged)
	if !ReviewDue(doc, t0) || len(doc.ModelRecords()) != 10 {
		t.Fatalf("not due at 11 unsummarized records (%d)", doc.Unreviewed)
	}
}

func TestBeginAndFinishClose(t *testing.T) {
	doc := activeDoc(t, CategoryNews)
	c, err := BeginClose(doc, t0)
	if err != nil || c.Goal.State != StateDone || !c.Goal.Flags.Closing || len(c.AppendRecords) != 0 {
		t.Fatalf("begin %#v %v", c, err)
	}
	doc = apply(doc, c)
	f := FinishClose(doc, false, t0)
	if f.Goal.Flags.Closing || !f.Goal.Flags.DigestMissing || f.AppendRecords[0].Outcome != OutcomeDone || !strings.Contains(f.AppendRecords[0].Headline, "结项总结没生成") {
		t.Fatalf("finish %#v", f)
	}
	reopened, err := Transition(apply(doc, f), StateActive, t0)
	if err != nil || reopened.Goal.CompletedAt != nil || reopened.Goal.State != StateActive {
		t.Fatalf("reopen %#v %v", reopened.Goal, err)
	}
}

func TestMigrationFallbackKeepsPlanGoalsAsking(t *testing.T) {
	doc := testDoc(t, KindPlan, CategoryLife)
	doc.Goal.State, doc.Goal.Brief, doc.Goal.Cadence = StateActive, "帮我养成 23 点前睡觉的习惯，每晚问我", Cadence{}
	doc.Goal.Flags.V4Migrated = false
	c, err := Migrate(doc, MigrationFallback(doc), t0)
	if err != nil {
		t.Fatal(err)
	}
	doc = apply(doc, c)
	items := doc.LiveWatchItems()
	if len(items) != 1 || items[0].Source != SourceUser || !doc.Goal.Flags.V4Migrated || !doc.Goal.Cadence.Same(DailyCadence(doc.Goal.DailyTime)) {
		t.Fatalf("migrated %#v items %#v", doc.Goal, items)
	}
	if len(doc.StaleItems(SourceUser, false, t0)) != 1 {
		t.Fatal("the migrated plan goal would not ask")
	}
	if !doc.NeedsInput() || doc.Records[0].Outcome != OutcomeAdjusted {
		t.Fatalf("migration did not ask for done criteria or record: %#v", doc.Questions)
	}
	track := testDoc(t, KindTrack, CategoryFinance)
	track.Goal.State = StateActive
	if MigrationFallback(track).WatchItems[0].Source != SourceExternal {
		t.Fatal("track fallback is not external")
	}
	if doc.DerivedKind() != KindPlan {
		t.Fatalf("derived kind %q", doc.DerivedKind())
	}
}

func TestDerivedFieldsForOldPhones(t *testing.T) {
	doc := activeDoc(t, CategorySport, runItem())
	doc.Goal.Plan = Plan{CurrentActions: []PlanAction{{Text: "周六 10 公里", Who: WhoUser}, {Text: "已完成", Who: WhoUser, State: StateDoneTo}}}
	doc.Questions = []Question{{ID: "gq_1", Kind: QuestionDecide, Text: "周六补跑还是顺延？", Options: []string{"补跑", "顺延"}, State: QuestionOpen, CreatedAt: t0}}
	if steps := doc.DerivedNextSteps(); len(steps) != 2 || steps[0] != "周六补跑还是顺延？" || steps[1] != "周六 10 公里" {
		t.Fatalf("next steps %#v", steps)
	}
	if acts := doc.DerivedActions(); len(acts) != 2 || acts[0].Send != "周六补跑还是顺延？：补跑" {
		t.Fatalf("actions %#v", acts)
	}
	req := doc.Requirements()
	if len(req.Ask) != 1 || req.Done != "持续关注，没有终点" || len(req.Watch) != 0 {
		t.Fatalf("requirements %#v", req)
	}
}

func TestMigrationFallbackWritesGoalLanguage(t *testing.T) {
	for _, lang := range []string{"zh", "en"} {
		doc := testDoc(t, KindTrack, CategoryFinance)
		doc.Goal.Language = lang
		u := MigrationFallback(doc)
		if u.Requirements == nil || u.Requirements.Boundaries == nil || len(*u.Requirements.Boundaries) != 1 {
			t.Fatalf("%s fallback = %#v", lang, u.Requirements)
		}
		texts := append([]string{*u.Requirements.ReportStyle}, *u.Requirements.Boundaries...)
		for _, s := range texts {
			if textlang.IsChinese(s) != (lang == "zh") {
				t.Fatalf("%s fallback text in the wrong language: %q", lang, s)
			}
		}
	}
}

// A target's period reads as plain words, not the model's code ("1y").
func TestItemLineTargetPeriod(t *testing.T) {
	w := WatchItem{Name: "阅读进度", Target: &Target{Value: 12, Unit: "本", Period: "1y"}}
	if got := itemLine(w, true); got != "阅读进度（目标：一年内 12本）" {
		t.Fatalf("zh line = %q", got)
	}
	for period, want := range map[string]string{"3m": "3 个月内", "2W": "2 周内", "1d": "一天内", "三个月": "三个月", "": ""} {
		if got := TargetPeriodText(period, true); got != want {
			t.Fatalf("TargetPeriodText(%q) = %q, want %q", period, got, want)
		}
	}
	w.Target.Period = "3m"
	if got := itemLine(w, false); got != "阅读进度 (target: within 3 months 12本)" {
		t.Fatalf("en line = %q", got)
	}
}
