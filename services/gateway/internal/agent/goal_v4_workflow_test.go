package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/goal"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/textlang"
)

// A check asks the owner about a user watch item (awaiting); the answer
// completes that same record. At the next scheduled check point an
// unanswered ask expires (design 4.13).
func TestGoalAskAnswerAndExpiry(t *testing.T) {
	runtime, backend, session, doc := newGoalRuntime(t)
	doc = putWatchItem(t, backend.MemoryStore, doc, "体重", "今天的体重", goal.SourceUser)
	check := GoalAction{GoalID: doc.Goal.ID, Operation: goal.OperationUpdate, Trigger: goal.TriggerSchedule}
	if _, err := runtime.HandleGoalAction(t.Context(), session.ID, "", "", "check", check, nil, nil); err != nil {
		t.Fatal(err)
	}
	after := goalDoc(t, backend, doc.Goal.ID)
	asks := after.OpenQuestions(goal.QuestionAsk)
	if len(asks) != 1 || asks[0].RecordID != after.Records[0].ID {
		t.Fatalf("asks = %#v records = %#v", asks, after.Records)
	}
	// The external item got its value with provenance from the search.
	for _, w := range after.LiveWatchItems() {
		if w.Source == goal.SourceExternal && (w.Value != "3,200" || w.ValueAt == nil) {
			t.Fatalf("external item = %#v", w)
		}
	}
	answer := GoalAction{GoalID: doc.Goal.ID, Operation: goal.OperationAnswer, Trigger: goal.TriggerAnswer, QuestionID: asks[0].ID, Answer: "68.5 公斤"}
	result, err := runtime.HandleGoalAction(t.Context(), session.ID, "", "", "68.5 公斤", answer, nil, nil)
	if err != nil || result.Run.State != "completed" {
		t.Fatalf("answer run = %#v %v", result.Run, err)
	}
	after = goalDoc(t, backend, doc.Goal.ID)
	if after.RecordCount != 1 || after.Records[0].CompletedAt == nil || !strings.Contains(after.Records[0].Headline, "68.5") {
		t.Fatalf("the answer did not complete the check's record: %#v", after.Records)
	}
	for _, w := range after.LiveWatchItems() {
		if w.Source == goal.SourceUser && w.Value != "68.5 公斤" {
			t.Fatalf("user item = %#v", w)
		}
	}
	if len(after.OpenQuestions(goal.QuestionAsk)) != 0 {
		t.Fatal("answered ask still open")
	}
	// Answering again is refused.
	if result, _ := runtime.HandleGoalAction(t.Context(), session.ID, "", "", "70", answer, nil, nil); result.Run.State != "blocked" {
		t.Fatalf("second answer = %q", result.Run.State)
	}

	// Next check: a new ask (the item is stale again, freshness follows
	// the cadence); then the following check point expires it.
	if _, err := runtime.HandleGoalAction(t.Context(), session.ID, "", "", "check", check, nil, nil); err != nil {
		t.Fatal(err)
	}
	pending := goalDoc(t, backend, doc.Goal.ID).OpenQuestions(goal.QuestionAsk)
	if len(pending) != 1 {
		t.Fatalf("second check asks = %#v", pending)
	}
	if _, err := runtime.HandleGoalAction(t.Context(), session.ID, "", "", "check", check, nil, nil); err != nil {
		t.Fatal(err)
	}
	after = goalDoc(t, backend, doc.Goal.ID)
	old, _ := after.Question(pending[0].ID)
	missed, _ := after.Record(pending[0].RecordID)
	// The record also carries the fetched market data, so it keeps its
	// outcome; an awaiting-only record would become missed (goal tests).
	if old.State != goal.QuestionExpired || missed.Outcome != goal.OutcomeChanged {
		t.Fatalf("expired ask = %#v record = %#v", old, missed)
	}
}

// Writing records past the thresholds queues one automatic review; the
// review writes a digest from the records since the last one, which the
// model then reads instead of those records (design 4.11, 5.6).
func TestGoalReviewTriggeringAndDigest(t *testing.T) {
	runtime, backend, session, doc := newGoalRuntime(t)
	previous := goal.ReviewMinRecords
	goal.ReviewMinRecords = 2
	t.Cleanup(func() { goal.ReviewMinRecords = previous })
	check := GoalAction{GoalID: doc.Goal.ID, Operation: goal.OperationUpdate, Trigger: goal.TriggerManual}
	if _, err := runtime.HandleGoalAction(t.Context(), session.ID, "", "", "check", check, nil, nil); err != nil {
		t.Fatal(err)
	}
	if len(backend.reviews) != 0 {
		t.Fatalf("review queued after one record: %v", backend.reviews)
	}
	if _, err := runtime.HandleGoalAction(t.Context(), session.ID, "", "", "check", check, nil, nil); err != nil {
		t.Fatal(err)
	}
	if len(backend.reviews) != 1 || backend.reviews[0] != goal.ReviewAuto {
		t.Fatalf("reviews = %v", backend.reviews)
	}
	// A third record does not queue a second review while one is pending.
	if _, err := runtime.HandleGoalAction(t.Context(), session.ID, "", "", "check", check, nil, nil); err != nil {
		t.Fatal(err)
	}
	if len(backend.reviews) != 1 {
		t.Fatalf("reviews = %v", backend.reviews)
	}
	review := GoalAction{GoalID: doc.Goal.ID, Operation: goal.OperationReview, Trigger: goal.TriggerReview, Review: goal.ReviewAuto}
	result, err := runtime.HandleGoalAction(t.Context(), session.ID, "", "", "复盘", review, nil, nil)
	if err != nil || result.Run.State != "completed" || !strings.Contains(result.Message.Content, "3 条记录") {
		t.Fatalf("review = %#v %q %v", result.Run.State, result.Message.Content, err)
	}
	after := goalDoc(t, backend, doc.Goal.ID)
	dg, ok := after.LatestDigest()
	if !ok || after.Goal.UnreadDigestID != dg.ID || after.Goal.Flags.ReviewQueued || after.Goal.LastReviewSeq != dg.ToSeq || after.Records[0].Outcome != goal.OutcomeDigest {
		t.Fatalf("digest = %#v goal = %#v", dg, after.Goal)
	}
	if len(after.ModelRecords()) != 0 {
		t.Fatalf("the model still reads summarised records: %#v", after.ModelRecords())
	}
	exec := goalExecution{r: runtime, doc: after, op: goal.OperationDiscuss, trigger: goal.TriggerDiscuss,
		in: goalRunInput{run: app.AgentRun{ID: "r", SessionID: session.ID}, ownerID: app.DefaultOwnerID}}
	if raw := string(exec.request(t.Context(), nil, false)); !strings.Contains(raw, `"latest_digest"`) {
		t.Fatalf("request lacks the digest: %s", raw)
	}
}

// A proposal is answered without the model: agreeing writes it with an
// adjusted record; an end proposal closes the goal through the closing
// review (design 4.13, 4.8).
func TestGoalProposalAnswer(t *testing.T) {
	runtime, backend, session, doc := newGoalRuntime(t)
	style := "一句话结论"
	put := func(p goal.Proposal, text string) goal.Question {
		d := goalDoc(t, backend, doc.Goal.ID)
		c := goal.Base(d, time.Now())
		q := goal.Question{ID: goal.NewID("gq"), GoalID: d.Goal.ID, Kind: goal.QuestionDecide, Text: text, Options: goal.ProposalOptions(true), Origin: goal.OriginReview, Proposal: &p, State: goal.QuestionOpen, CreatedAt: time.Now()}
		c.PutQuestions = []goal.Question{q}
		if _, err := backend.MemoryStore.ApplyGoalChange(t.Context(), app.DefaultOwnerID, c); err != nil {
			t.Fatal(err)
		}
		return q
	}
	q := put(goal.Proposal{Requirements: &goal.RequirementsPatch{ReportStyle: &style}}, "汇报改成一句话？")
	calls := len(backend.queries)
	result, err := runtime.HandleGoalAction(t.Context(), session.ID, "", "", "同意", GoalAction{GoalID: doc.Goal.ID, Operation: goal.OperationAnswer, Trigger: goal.TriggerAnswer, QuestionID: q.ID, Answer: "同意"}, nil, nil)
	if err != nil || result.Run.State != "completed" {
		t.Fatalf("answer = %#v %v", result.Run, err)
	}
	after := goalDoc(t, backend, doc.Goal.ID)
	if after.Goal.ReportStyle != style || after.Records[0].Outcome != goal.OutcomeAdjusted || !strings.HasPrefix(after.Records[0].Headline, "按静思的建议") || len(backend.queries) != calls {
		t.Fatalf("proposal not applied: %#v %#v", after.Goal, after.Records)
	}
	end := put(goal.Proposal{End: true}, "目标达成了，结束吧？")
	if _, err := runtime.HandleGoalAction(t.Context(), session.ID, "", "", "同意", GoalAction{GoalID: doc.Goal.ID, Operation: goal.OperationAnswer, Trigger: goal.TriggerAnswer, QuestionID: end.ID, Answer: "同意"}, nil, nil); err != nil {
		t.Fatal(err)
	}
	after = goalDoc(t, backend, doc.Goal.ID)
	if after.Goal.State != goal.StateDone || !after.Goal.Flags.Closing || backend.reviews[len(backend.reviews)-1] != goal.ReviewClose {
		t.Fatalf("end proposal = %#v reviews %v", after.Goal, backend.reviews)
	}
	// The closing review writes the digest, then 已结束.
	if _, err := runtime.HandleGoalAction(t.Context(), session.ID, "", "", "复盘", GoalAction{GoalID: doc.Goal.ID, Operation: goal.OperationReview, Trigger: goal.TriggerReview, Review: goal.ReviewClose}, nil, nil); err != nil {
		t.Fatal(err)
	}
	after = goalDoc(t, backend, doc.Goal.ID)
	if after.Records[0].Outcome != goal.OutcomeDone || after.Records[1].Outcome != goal.OutcomeDigest || after.Goal.Flags.Closing || after.Goal.Flags.DigestMissing {
		t.Fatalf("closing records = %#v flags = %#v", after.Records[:2], after.Goal.Flags)
	}
}

// A version 3 goal is split into watch items at its first run; when the
// model fails the rule part still gives it one (design 5.8).
func TestGoalLazyMigration(t *testing.T) {
	runtime, backend, session, doc := newGoalRuntime(t)
	c := goal.Base(goalDoc(t, backend, doc.Goal.ID), time.Now())
	c.Goal.Kind, c.Goal.Flags.V4Migrated = goal.KindPlan, false
	for _, w := range doc.LiveWatchItems() {
		now := time.Now()
		w.RemovedAt = &now
		c.PutWatchItems = append(c.PutWatchItems, w)
	}
	if _, err := backend.MemoryStore.ApplyGoalChange(t.Context(), app.DefaultOwnerID, c); err != nil {
		t.Fatal(err)
	}
	if _, err := runtime.HandleGoalAction(t.Context(), session.ID, "", "", "怎么样了", GoalAction{GoalID: doc.Goal.ID, Operation: goal.OperationDiscuss, Trigger: goal.TriggerDiscuss}, nil, nil); err != nil {
		t.Fatal(err)
	}
	after := goalDoc(t, backend, doc.Goal.ID)
	items := after.LiveWatchItems()
	if !after.Goal.Flags.V4Migrated || len(items) != 1 || items[0].Source != goal.SourceUser || len(after.Goal.Boundaries) == 0 {
		t.Fatalf("migrated goal = %#v items = %#v", after.Goal, items)
	}
	if after.Records[0].Outcome != goal.OutcomeAdjusted || len(after.OpenQuestions(goal.QuestionDecide)) != 1 {
		t.Fatalf("migration record / done question = %#v %#v", after.Records, after.OpenQuestions(goal.QuestionDecide))
	}
}

// A Chinese goal's migration never keeps English boundaries or report
// style, even when the model copies English wording (work2, 2026-12-03:
// 黄金价格监控 got the prompt's English example as its boundary).
func TestGoalMigrationKeepsGoalLanguage(t *testing.T) {
	for _, system := range []string{goalMigrateSystem, goalWorkflowSystem} {
		if strings.Contains(system, "never trade, buy, send or book for the owner") {
			t.Fatal("a prompt still carries a literal English boundary the model can copy")
		}
	}
	runtime, backend, session, doc := newGoalRuntime(t)
	english := `{"reply":"ok","requirements":{"title":"","brief":"","done_criteria":"","change_boundaries":true,"boundaries":["never trade, buy, send or book for the owner"],"report_style":"Short report","change_focus_rules":false,"focus_rules":[],"change_cadence":false,"cadence":{"kind":"","n":0,"weekdays":[],"time":""}},"watch_items":[{"id":"","op":"upsert","name":"金价","need":"今日国际金价","source":"external","freshness":"","value":"","target_value":0,"target_unit":"","target_period":"","focus_rule":""}],"plan":{"change":false,"stages":[],"current_actions":[]}}`
	c := goal.Base(goalDoc(t, backend, doc.Goal.ID), time.Now())
	c.Goal.Kind, c.Goal.Language, c.Goal.Flags.V4Migrated = goal.KindTrack, "zh", false
	c.Goal.Brief = "每天收盘后告诉我金价\nMOCK_GOAL_MIGRATE_RESPONSE:" + english
	for _, w := range doc.LiveWatchItems() {
		now := time.Now()
		w.RemovedAt = &now
		c.PutWatchItems = append(c.PutWatchItems, w)
	}
	if _, err := backend.MemoryStore.ApplyGoalChange(t.Context(), app.DefaultOwnerID, c); err != nil {
		t.Fatal(err)
	}
	if _, err := runtime.HandleGoalAction(t.Context(), session.ID, "", "", "怎么样了", GoalAction{GoalID: doc.Goal.ID, Operation: goal.OperationDiscuss, Trigger: goal.TriggerDiscuss}, nil, nil); err != nil {
		t.Fatal(err)
	}
	after := goalDoc(t, backend, doc.Goal.ID)
	if !after.Goal.Flags.V4Migrated || len(after.Goal.Boundaries) == 0 || !textlang.IsChinese(after.Goal.ReportStyle) {
		t.Fatalf("migrated goal = %#v", after.Goal)
	}
	for _, b := range after.Goal.Boundaries {
		if !textlang.IsChinese(b) {
			t.Fatalf("English boundary kept for a zh goal: %q", after.Goal.Boundaries)
		}
	}
	if items := after.LiveWatchItems(); len(items) != 1 || items[0].Name != "金价" {
		t.Fatalf("watch items = %#v", items)
	}
}

// A setup turn whose model output has neither ready nor survey questions
// (plain text asking to confirm) still ends with a card; a retried setup
// turn runs and is labelled as create (work2, 2026-12-03).
func TestGoalSetupTurnAlwaysHasACard(t *testing.T) {
	runtime, backend, session, doc := newGoalRuntime(t)
	setState := func(mutate func(*goal.Change)) {
		c := goal.Base(goalDoc(t, backend, doc.Goal.ID), time.Now())
		mutate(&c)
		if _, err := backend.MemoryStore.ApplyGoalChange(t.Context(), app.DefaultOwnerID, c); err != nil {
			t.Fatal(err)
		}
	}
	setState(func(c *goal.Change) { c.Goal.State = goal.StateSettingUp })
	plain := `MOCK_GOAL_RESPONSE:{"goal_name":"","reply":"请确认是否开始跟进？ 1. 开始跟进 2. 修改设定","requirements":{"title":"","brief":"","done_criteria":"","change_boundaries":false,"boundaries":[],"report_style":"","change_focus_rules":false,"focus_rules":[],"change_cadence":false,"cadence":{"kind":"","n":0,"weekdays":[],"time":""}},"watch_items":[],"plan":{"change":false,"stages":[],"current_actions":[]},"notes":{"add":[],"supersede":[],"verify":[]},"survey":{"title":"","questions":[]},"ready":false,"ongoing":false}`
	cardOf := func(content string) string {
		t.Helper()
		result, err := runtime.HandleMessage(t.Context(), session.ID, content)
		if err != nil {
			t.Fatal(err)
		}
		if result.RouteDecision == nil || result.RouteDecision.Reason != "goal_action:create" {
			t.Fatalf("setup turn labelled %#v", result.RouteDecision)
		}
		link, _ := goalDoc(t, backend, doc.Goal.ID).Session(session.ID)
		card, _ := link.CardFor(result.Message.ID)
		return string(card)
	}
	// Topics are missing: the server asks them.
	if card := cardOf(plain); !strings.Contains(card, `"kind":"survey"`) || !strings.Contains(card, `"id":"boundaries"`) || !strings.Contains(card, `"id":"report"`) {
		t.Fatalf("plain-text setup turn card = %s", card)
	}
	// Everything known: the confirm card.
	setState(func(c *goal.Change) {
		c.Goal.DoneCriteria, c.Goal.ReportStyle, c.Goal.Boundaries = "减重 5 公斤", "简短汇报", goal.DefaultBoundaries(true)
	})
	if card := cardOf(plain); !strings.Contains(card, `"kind":"confirm"`) {
		t.Fatalf("complete setup turn card = %s", card)
	}
}

// The default boundary is the server's own wording; a model's version of
// it (owner → 房主) is replaced.
func TestGoalDefaultBoundaryWording(t *testing.T) {
	for _, b := range append(goal.DefaultBoundaries(true), *goal.MigrationFallback(goal.Doc{Goal: goal.Goal{Language: "zh"}}).Requirements.Boundaries...) {
		if strings.Contains(b, "房主") || b != "只整理信息，从不替你交易、购买、发送或预订" {
			t.Fatalf("default boundary = %q", b)
		}
	}
	e := goalExecution{doc: goal.Doc{Goal: goal.Goal{Language: "zh"}}, op: goal.OperationCreate}
	var out goalModelOutput
	out.Requirements.ChangeBoundaries = true
	out.Requirements.Boundaries = []string{"静思仅整理信息，从不交易、购买、发送或为房主预订任何内容", "周末不要提醒", "never trade for the owner"}
	u := e.sanitize(out)
	got := strings.Join(*u.Requirements.Boundaries, "|")
	if got != "只整理信息，从不替你交易、购买、发送或预订|周末不要提醒" {
		t.Fatalf("boundaries = %q", got)
	}
}

// A setup turn whose answers come as quoted "> 问题：答案" lines (a
// discussion in a setting-up goal) applies them even when the model left
// them out: watch topics become items (the owner's own figures asked, the
// rest looked up), the report answer the report style, and a request that
// names a number is done when it is reached, never "ongoing".
func TestGoalSetupAppliesQuotedAnswers(t *testing.T) {
	runtime, backend, session, doc := newGoalRuntime(t)
	c, _, err := goal.ApplyUpdate(goalDoc(t, backend, doc.Goal.ID), goal.UpdateContext{Operation: goal.OperationCreate},
		goal.Update{WatchItems: []goal.WatchItemOp{{ID: doc.LiveWatchItems()[0].ID, Op: goal.WatchRemove}}}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	c.Goal.State, c.Goal.Category, c.Goal.Title, c.Goal.Brief = goal.StateSettingUp, goal.CategoryHealth, "三个月减重", "我想三个月减重5公斤"
	if _, err := backend.MemoryStore.ApplyGoalChange(t.Context(), app.DefaultOwnerID, c); err != nil {
		t.Fatal(err)
	}
	// The model answers in plain text and applies nothing, but says ongoing.
	silent := `MOCK_GOAL_RESPONSE:{"goal_name":"","reply":"好的","requirements":{"title":"","brief":"","done_criteria":"","change_boundaries":false,"boundaries":[],"report_style":"","change_focus_rules":false,"focus_rules":[],"change_cadence":false,"cadence":{"kind":"","n":0,"weekdays":[],"time":""}},"watch_items":[],"plan":{"change":false,"stages":[],"current_actions":[]},"notes":{"add":[],"supersede":[],"verify":[]},"survey":{"title":"","questions":[]},"ready":false,"ongoing":true}`
	content := silent + "\n> 你希望我重点关注哪些方面？：其他：减肥药物研究、体重\n> 汇报要多详细？：简短汇报\n> 多久跟进一次？：每周一三五 21:00"
	if _, err := runtime.HandleMessage(t.Context(), session.ID, content); err != nil {
		t.Fatal(err)
	}
	after := goalDoc(t, backend, doc.Goal.ID)
	sources := map[string]string{}
	for _, w := range after.LiveWatchItems() {
		sources[w.Name] = w.Source
	}
	if len(sources) != 2 || sources["减肥药物研究"] != goal.SourceExternal || sources["体重"] != goal.SourceUser {
		t.Fatalf("watch items = %+v", after.LiveWatchItems())
	}
	if after.Goal.ReportStyle != "简短汇报" || !after.Goal.Cadence.Valid() || after.Goal.DoneCriteria != "达成「我想三个月减重5公斤」" {
		t.Fatalf("requirements: report %q cadence %+v done %q", after.Goal.ReportStyle, after.Goal.Cadence, after.Goal.DoneCriteria)
	}
	req := after.Requirements()
	if len(req.Watch) != 1 || len(req.Ask) != 1 {
		t.Fatalf("我会帮你盯 %v / 我会问你 %v", req.Watch, req.Ask)
	}
}

// A goal started before setup settled its watch items and done criteria
// (the header button confirms at any time) gets them at its first check,
// from the setup answers and the request, and the check asks for the
// owner's own figures instead of only saying it waits for them.
func TestGoalFirstCheckCompletesSetupAndAsks(t *testing.T) {
	runtime, backend, session, doc := newGoalRuntime(t)
	waiting := `MOCK_GOAL_RESPONSE:{"goal_name":"","reply":"目标已建立，等待用户输入初始身体数据","requirements":{"title":"","brief":"","done_criteria":"","change_boundaries":false,"boundaries":[],"report_style":"","change_focus_rules":false,"focus_rules":[],"change_cadence":false,"cadence":{"kind":"","n":0,"weekdays":[],"time":""}},"watch_items":[],"plan":{"change":false,"stages":[],"current_actions":[]},"status":{"headline":"等待初始数据","summary":"","metrics":[],"has_progress":false,"progress":{"current":0,"target":0,"unit":"","label":""},"focus_hits":[]},"asks":[],"decisions_add":[],"answered":[],"record":{"outcome":"unchanged","headline":"目标已建立，等待用户输入初始身体数据","summary":"","body":"目标已建立，等待用户输入初始身体数据","metrics":[],"files":[]},"notes":{"add":[],"supersede":[],"verify":[]},"survey":{"title":"","questions":[]},"ready":true,"ongoing":true}`
	c, _, err := goal.ApplyUpdate(goalDoc(t, backend, doc.Goal.ID), goal.UpdateContext{Operation: goal.OperationCreate},
		goal.Update{WatchItems: []goal.WatchItemOp{{ID: doc.LiveWatchItems()[0].ID, Op: goal.WatchRemove}}}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	c.Goal.Category, c.Goal.Title, c.Goal.Brief = goal.CategoryHealth, "三个月减重", "我想三个月减重5公斤\n"+waiting
	if _, err := backend.MemoryStore.ApplyGoalChange(t.Context(), app.DefaultOwnerID, c); err != nil {
		t.Fatal(err)
	}
	if _, err := backend.MemoryStore.AddMessage(t.Context(), app.Message{ID: "m-answers", SessionID: session.ID, Role: "user",
		Content: "> 你希望我重点关注哪些方面？：其他：减肥药物研究、体重", CreatedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	if _, err := runtime.HandleGoalAction(t.Context(), session.ID, "", "", "开始跟进", GoalAction{GoalID: doc.Goal.ID, Operation: goal.OperationUpdate, Trigger: goal.TriggerSetup}, nil, nil); err != nil {
		t.Fatal(err)
	}
	after := goalDoc(t, backend, doc.Goal.ID)
	var weight goal.WatchItem
	for _, w := range after.LiveWatchItems() {
		if w.Name == "体重" {
			weight = w
		}
	}
	if len(after.LiveWatchItems()) != 2 || weight.Source != goal.SourceUser || !strings.Contains(after.Goal.DoneCriteria, "减重5公斤") {
		t.Fatalf("setup completion: items %+v done %q", after.LiveWatchItems(), after.Goal.DoneCriteria)
	}
	asks := after.OpenQuestions(goal.QuestionAsk)
	if len(asks) != 1 || asks[0].ItemID != weight.ID || !after.Awaiting() || after.Records[0].Outcome != goal.OutcomeAwaiting {
		t.Fatalf("asks %+v awaiting %v record %+v", asks, after.Awaiting(), after.Records[0])
	}
}

func TestGoalSetupTextRules(t *testing.T) {
	answers := goal.ParseSurveyAnswers("你好\n> 你希望我关注哪些方面？：其他：减肥药物研究、体重\n＞汇报要多详细？: 简短汇报\n> 没有答案：")
	if len(answers) != 2 || goal.AnswerTopic(answers[0].Question) != goal.TopicWatch || goal.AnswerTopic(answers[1].Question) != goal.TopicReport ||
		strings.Join(goal.AnswerValues(answers[0].Answer), "|") != "减肥药物研究|体重" || answers[1].Answer != "简短汇报" {
		t.Fatalf("answers = %+v", answers)
	}
	for brief, want := range map[string]string{
		"我想三个月减重5公斤":     "三个月减重5公斤",
		"今年读完 20 本书":     "今年读完 20 本书",
		"每天看A股，跌超过2%提醒我": "",
		"每天 21:00 汇总新闻":  "",
	} {
		if got := goal.TargetClause(brief); !strings.Contains(got, want) || (want == "" && got != "") {
			t.Fatalf("TargetClause(%q) = %q", brief, got)
		}
	}
	if !goal.ChoseOngoing("持续关注，没有终点") || goal.ChoseOngoing("达到目标数值就结束") || !goal.IsOngoingDone(goal.OngoingDone(true)) {
		t.Fatal("ongoing answers")
	}
}

// orderCheckingStore records, when a goal run is saved as finished,
// whether its reply message and card were already stored.
type orderCheckingStore struct {
	Repository
	goals   *fakeGoalBackend
	goalID  string
	checked []string
}

func (s *orderCheckingStore) SaveRun(ctx context.Context, run app.AgentRun) (app.AgentRun, error) {
	if run.State == "completed" {
		messages, _ := s.Repository.ListMessages(ctx, run.SessionID)
		var reply app.Message
		for _, m := range messages {
			if m.RunID == run.ID && m.Role == "assistant" {
				reply = m
			}
		}
		doc, _, _ := s.goals.GetGoal(ctx, app.DefaultOwnerID, s.goalID, 1)
		link, _ := doc.Session(run.SessionID)
		card, _ := link.CardFor(reply.ID)
		s.checked = append(s.checked, fmt.Sprintf("message=%v card=%v", reply.ID != "", len(card) > 0))
	}
	return s.Repository.SaveRun(ctx, run)
}

// A setup run is saved as completed only after its reply and card are
// stored: the phone refetches the conversation on run-finished.
func TestGoalRunCompletesAfterReplyAndCard(t *testing.T) {
	runtime, backend, session, doc := newGoalRuntime(t)
	c := goal.Base(goalDoc(t, backend, doc.Goal.ID), time.Now())
	c.Goal.State = goal.StateSettingUp
	if _, err := backend.MemoryStore.ApplyGoalChange(t.Context(), app.DefaultOwnerID, c); err != nil {
		t.Fatal(err)
	}
	checker := &orderCheckingStore{Repository: runtime.store, goals: backend, goalID: doc.Goal.ID}
	runtime.store = checker
	if _, err := runtime.HandleGoalAction(t.Context(), session.ID, "", "", "每天收盘后告诉我大盘", GoalAction{GoalID: doc.Goal.ID, Operation: goal.OperationCreate, Trigger: goal.TriggerSetup}, nil, nil); err != nil {
		t.Fatal(err)
	}
	if len(checker.checked) != 1 || checker.checked[0] != "message=true card=true" {
		t.Fatalf("at completion: %v", checker.checked)
	}
}

// The model never writes the cadence default (a required object it had to
// fill first stalled it on whitespace): the create schema has none, and
// the card's cadence question gets the server's recommended rhythm.
func TestGoalSurveyCadenceDefaultIsServers(t *testing.T) {
	raw, _ := json.Marshal(goalOutputSchemaFor(goal.OperationCreate))
	var schema struct {
		Properties struct {
			Survey struct {
				Properties struct {
					Questions struct {
						Items struct {
							Properties map[string]any `json:"properties"`
							Required   []string       `json:"required"`
						} `json:"items"`
					} `json:"questions"`
				} `json:"properties"`
			} `json:"survey"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(raw, &schema); err != nil {
		t.Fatal(err)
	}
	items := schema.Properties.Survey.Properties.Questions.Items
	if len(items.Properties) == 0 || items.Properties["default"] != nil || containsString(items.Required, "default") {
		t.Fatalf("survey question schema = %+v", items)
	}

	runtime, backend, session, doc := newGoalRuntime(t)
	c := goal.Base(goalDoc(t, backend, doc.Goal.ID), time.Now())
	c.Goal.State, c.Goal.Cadence = goal.StateSettingUp, goal.Cadence{}
	if _, err := backend.MemoryStore.ApplyGoalChange(t.Context(), app.DefaultOwnerID, c); err != nil {
		t.Fatal(err)
	}
	cardOf := func(content string) string {
		t.Helper()
		result, err := runtime.HandleGoalAction(t.Context(), session.ID, "", "", content, GoalAction{GoalID: doc.Goal.ID, Operation: goal.OperationCreate, Trigger: goal.TriggerSetup}, nil, nil)
		if err != nil || result.Run.State != "completed" {
			t.Fatalf("setup run %+v %v", result.Run, err)
		}
		link, _ := goalDoc(t, backend, doc.Goal.ID).Session(session.ID)
		card, _ := link.CardFor(result.Message.ID)
		return string(card)
	}
	// The goal's own cadence when it has one, else the category's.
	want := goalDoc(t, backend, doc.Goal.ID).Goal.Cadence.Normalize()
	if !want.Valid() {
		want = goal.RecommendedCadence(goal.CategoryFinance)
	}
	recommended, _ := json.Marshal(want)
	if card := cardOf("每天收盘后告诉我大盘"); !strings.Contains(card, `"kind":"cadence"`) || !strings.Contains(card, `"default":`+string(recommended)) {
		t.Fatalf("model cadence question card = %s (want default %s)", card, recommended)
	}
	// Output cut off at the budget: the run completes with the server's
	// card (its questions, or the confirm card when nothing is missing).
	if card := cardOf("MOCK_GOAL_INCOMPLETE 每天收盘后告诉我大盘"); !strings.Contains(card, `"kind":"survey"`) && !strings.Contains(card, `"kind":"confirm"`) {
		t.Fatalf("incomplete setup card = %s", card)
	}
}
