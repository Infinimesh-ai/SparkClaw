package agent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/goal"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/infinimeshinfo"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/storetest"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/websearch"
)

type fakeGoalBackend struct {
	*store.MemoryStore
	search  func(context.Context, string) (websearch.Result, error)
	queries []string
	created []string
	reviews []string
}

func (f *fakeGoalBackend) QueueGoalReview(ctx context.Context, ownerID, goalID, trigger string) error {
	f.reviews = append(f.reviews, trigger)
	_, err := UpdateGoalDoc(ctx, f.MemoryStore, ownerID, goalID, func(d goal.Doc) (goal.Change, error) {
		c := goal.Base(d, time.Now())
		c.Goal.Flags.ReviewQueued = true
		return c, nil
	})
	return err
}

func (f *fakeGoalBackend) SearchInfo(ctx context.Context, query string) (websearch.Result, error) {
	f.queries = append(f.queries, query)
	if f.search != nil {
		return f.search(ctx, query)
	}
	return websearch.Result{}, nil
}

func (f *fakeGoalBackend) CreateGoalFromChat(ctx context.Context, ownerID, _, category, request string) (goal.Doc, error) {
	f.created = append(f.created, request)
	g, err := goal.NewGoal(goal.NewGoalInput{OwnerID: ownerID, Category: category, Request: request}, time.Now())
	if err != nil {
		return goal.Doc{}, err
	}
	return f.MemoryStore.ApplyGoalChange(ctx, ownerID, goal.Change{Create: true, Goal: g})
}

func newGoalRuntime(t *testing.T) (Runtime, *fakeGoalBackend, app.Session, goal.Doc) {
	t.Helper()
	runtime, st, session, cleanup := newWorkflowE2ERuntime(t, nil)
	t.Cleanup(cleanup)
	backend := &fakeGoalBackend{MemoryStore: st}
	runtime = runtime.WithGoals(backend)
	g, err := goal.NewGoal(goal.NewGoalInput{OwnerID: app.DefaultOwnerID, Kind: goal.KindTrack, Category: goal.CategoryFinance, Request: "每天收盘后告诉我大盘"}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	g.State, g.Workspace = goal.StateActive, t.TempDir()
	doc, err := st.ApplyGoalChange(t.Context(), app.DefaultOwnerID, goal.Change{Create: true, Goal: g})
	if err != nil {
		t.Fatal(err)
	}
	doc, err = st.ApplyGoalChange(t.Context(), app.DefaultOwnerID, goal.LinkSession(doc, session.ID, time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	doc = putWatchItem(t, st, doc, "大盘", "今日 A 股大盘收盘", goal.SourceExternal)
	return runtime, backend, session, doc
}

func putWatchItem(t *testing.T, st *store.MemoryStore, doc goal.Doc, name, need, source string) goal.Doc {
	t.Helper()
	c := goal.Base(doc, time.Now())
	c.PutWatchItems = []goal.WatchItem{{ID: goal.NewID("gwi"), GoalID: doc.Goal.ID, Position: len(doc.LiveWatchItems()) + 1, Name: name, Need: need, Source: source}}
	out, err := st.ApplyGoalChange(t.Context(), app.DefaultOwnerID, c)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func goalDoc(t *testing.T, b *fakeGoalBackend, id string) goal.Doc {
	t.Helper()
	doc, found, err := b.GetGoal(t.Context(), app.DefaultOwnerID, id, 10)
	if err != nil || !found {
		t.Fatalf("goal %s: found=%v err=%v", id, found, err)
	}
	return doc
}

func TestGoalDailyUpdateWritesStatusRecordAndDisclaimer(t *testing.T) {
	runtime, backend, session, doc := newGoalRuntime(t)
	result, err := runtime.HandleGoalAction(t.Context(), session.ID, "", "", "每日跟进", GoalAction{GoalID: doc.Goal.ID, Operation: goal.OperationUpdate, Trigger: goal.TriggerSchedule}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if result.Run.State != "completed" || result.RouteDecision == nil || !strings.HasPrefix(result.RouteDecision.Reason, "goal_action:") {
		t.Fatalf("run = %#v route = %#v", result.Run, result.RouteDecision)
	}
	if len(backend.queries) == 0 {
		t.Fatal("a track goal's daily check did not search Info")
	}
	after := goalDoc(t, backend, doc.Goal.ID)
	if after.RecordCount != 1 || after.Records[0].Trigger != goal.TriggerSchedule || after.Records[0].Outcome != goal.OutcomeChanged {
		t.Fatalf("records = %#v", after.Records)
	}
	disclaimer := goal.Disclaimer(goal.CategoryFinance, "zh")
	if !strings.Contains(after.Records[0].Body, disclaimer) || !strings.Contains(result.Message.Content, disclaimer) {
		t.Fatalf("disclaimer missing: body=%q reply=%q", after.Records[0].Body, result.Message.Content)
	}
	if after.Goal.Status.Headline == "" || after.Goal.UnreadRecordID != after.Records[0].ID || after.Goal.Status.RecordID != after.Records[0].ID {
		t.Fatalf("status = %#v unread = %q", after.Goal.Status, after.Goal.UnreadRecordID)
	}
	if result.WorkflowResult == nil || result.WorkflowResult.Workflow.ID != app.WorkflowGoalManage {
		t.Fatalf("workflow result = %#v", result.WorkflowResult)
	}
}

func TestGoalDailyUpdateWritesRecordFile(t *testing.T) {
	runtime, backend, session, doc := newGoalRuntime(t)
	if _, err := runtime.HandleGoalAction(t.Context(), session.ID, "", "", "每日跟进", GoalAction{GoalID: doc.Goal.ID, Operation: goal.OperationUpdate, Trigger: goal.TriggerSchedule}, nil, nil); err != nil {
		t.Fatal(err)
	}
	after := goalDoc(t, backend, doc.Goal.ID)
	if len(after.Records) != 1 || len(after.Records[0].ObjectIDs) != 1 || len(after.Objects) != 1 {
		t.Fatalf("record objects = %#v objects = %#v", after.Records, after.Objects)
	}
	obj := after.Objects[0]
	if obj.ID != after.Records[0].ObjectIDs[0] || obj.Kind != "text/csv" || !strings.HasPrefix(obj.Path, "goals/"+doc.Goal.ID+"/"+after.Records[0].ID+"-1.csv") {
		t.Fatalf("object = %#v", obj)
	}
	data, err := os.ReadFile(filepath.Join(doc.Goal.Workspace, filepath.FromSlash(obj.Path)))
	if err != nil || !strings.HasPrefix(string(data), "label,value") {
		t.Fatalf("file = %q %v", data, err)
	}
}

func TestGoalQuotaKeepsStatusAndFlagsUntilNextSuccess(t *testing.T) {
	runtime, backend, session, doc := newGoalRuntime(t)
	// A successful check first, so there is a status to keep.
	action := GoalAction{GoalID: doc.Goal.ID, Operation: goal.OperationUpdate, Trigger: goal.TriggerSchedule}
	if _, err := runtime.HandleGoalAction(t.Context(), session.ID, "", "", "check", action, nil, nil); err != nil {
		t.Fatal(err)
	}
	before := goalDoc(t, backend, doc.Goal.ID).Goal.Status
	backend.search = func(context.Context, string) (websearch.Result, error) {
		return websearch.Result{}, &infinimeshinfo.APIError{StatusCode: 402, Code: "QUOTA_EXCEEDED", Endpoint: "/search"}
	}
	result, err := runtime.HandleGoalAction(t.Context(), session.ID, "", "", "check", action, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	after := goalDoc(t, backend, doc.Goal.ID)
	if after.Records[0].Outcome != goal.OutcomeQuota || !after.Goal.Flags.QuotaExhausted {
		t.Fatalf("quota record = %#v flags = %#v", after.Records[0], after.Goal.Flags)
	}
	if after.Goal.Status.Headline != before.Headline {
		t.Fatalf("status changed on quota: %q -> %q", before.Headline, after.Goal.Status.Headline)
	}
	if !strings.Contains(result.Message.Content, "额度用完") {
		t.Fatalf("reply = %q", result.Message.Content)
	}
	backend.search = nil
	if _, err := runtime.HandleGoalAction(t.Context(), session.ID, "", "", "check", action, nil, nil); err != nil {
		t.Fatal(err)
	}
	if goalDoc(t, backend, doc.Goal.ID).Goal.Flags.QuotaExhausted {
		t.Fatal("quota flag survived a successful check")
	}
}

func TestGoalTimeoutsRecordFailuresAndSuggestNarrowing(t *testing.T) {
	runtime, backend, session, doc := newGoalRuntime(t)
	previous := GoalRunTimeout
	GoalRunTimeout = 50 * time.Millisecond
	t.Cleanup(func() { GoalRunTimeout = previous })
	backend.search = func(ctx context.Context, _ string) (websearch.Result, error) {
		<-ctx.Done()
		return websearch.Result{}, ctx.Err()
	}
	action := GoalAction{GoalID: doc.Goal.ID, Operation: goal.OperationUpdate, Trigger: goal.TriggerSchedule}
	for i := 0; i < goal.TimeoutStreakSuggestion; i++ {
		result, err := runtime.HandleGoalAction(t.Context(), session.ID, "", "", "check", action, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		if result.Run.State != "failed" {
			t.Fatalf("timeout run state = %q", result.Run.State)
		}
	}
	after := goalDoc(t, backend, doc.Goal.ID)
	if after.RecordCount != goal.TimeoutStreakSuggestion || after.Records[0].Outcome != goal.OutcomeFailed || after.Goal.Flags.ConsecutiveTimeouts != goal.TimeoutStreakSuggestion {
		t.Fatalf("records = %#v flags = %#v", after.Records, after.Goal.Flags)
	}
	if d := after.OpenQuestions(goal.QuestionDecide); len(d) != 1 || !strings.Contains(d[0].Text, "缩小") {
		t.Fatalf("decisions = %#v", d)
	}
}

func TestGoalModelFailureSaysModelUnavailable(t *testing.T) {
	runtime, backend, session, doc := newGoalRuntime(t)
	result, err := runtime.HandleGoalAction(t.Context(), session.ID, "", "", "MOCK_GOAL_MODEL_ERROR", GoalAction{GoalID: doc.Goal.ID, Operation: goal.OperationDiscuss, Trigger: goal.TriggerDiscuss}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if result.Message.Content != "模型暂时不可用" {
		t.Fatalf("reply = %q", result.Message.Content)
	}
	if goalDoc(t, backend, doc.Goal.ID).RecordCount != 0 {
		t.Fatal("a failed discussion wrote a record")
	}
}

func TestGoalDiscussionIsAutoBoundAndCannotOverwriteStatus(t *testing.T) {
	runtime, backend, session, doc := newGoalRuntime(t)
	injected := `MOCK_GOAL_RESPONSE:{"reply":"好","status":{"headline":"被改了","summary":"","metrics":[],"has_progress":false,"progress":{"current":0,"target":0,"unit":"","label":""},"focus_hits":[]},"record":{"outcome":"changed","headline":"x","summary":"","body":"","metrics":[],"files":[]},"notes":{"add":[{"text":"只看信息，不要建议","kind":"preference"}],"supersede":[],"verify":[]},"answered":[],"watch_items":[],"plan":{"change":false,"stages":[],"current_actions":[]}}`
	// A plain message in the goal conversation, no typed action.
	result, err := runtime.HandleMessage(t.Context(), session.ID, injected)
	if err != nil {
		t.Fatal(err)
	}
	if result.RouteDecision == nil || result.RouteDecision.Reason != "goal_action:discuss" {
		t.Fatalf("message in a goal conversation was not bound: %#v", result.RouteDecision)
	}
	after := goalDoc(t, backend, doc.Goal.ID)
	if after.Goal.Status.Headline == "被改了" || after.RecordCount != 0 {
		t.Fatalf("discussion overwrote the status or wrote a record: %#v", after)
	}
	if len(after.Notes) != 1 || after.Notes[0].Source != goal.NoteSourceWorkflow || after.Notes[0].Kind != goal.NotePreference {
		t.Fatalf("notes = %#v", after.Notes)
	}
}

func TestGoalActionRefusesAnotherOwnersGoal(t *testing.T) {
	runtime, backend, session, _ := newGoalRuntime(t)
	g, _ := goal.NewGoal(goal.NewGoalInput{OwnerID: "someone-else", Kind: goal.KindTrack, Category: goal.CategoryNews, Request: "news"}, time.Now())
	if _, err := backend.MemoryStore.ApplyGoalChange(t.Context(), "someone-else", goal.Change{Create: true, Goal: g}); err != nil {
		t.Fatal(err)
	}
	result, err := runtime.HandleGoalAction(t.Context(), session.ID, "", "", "check", GoalAction{GoalID: g.ID, Operation: goal.OperationUpdate, Trigger: goal.TriggerManual}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if result.Run.State != "blocked" || len(backend.queries) != 0 {
		t.Fatalf("foreign goal ran: state=%q queries=%v", result.Run.State, backend.queries)
	}
	other, _, _ := backend.MemoryStore.GetGoal(t.Context(), "someone-else", g.ID, 5)
	if other.RecordCount != 0 {
		t.Fatal("foreign goal was written")
	}
}

func TestGoalSetupAsksSurveyThenConfirms(t *testing.T) {
	runtime, backend, session, doc := newGoalRuntime(t)
	setup, err := backend.MemoryStore.ApplyGoalChange(t.Context(), app.DefaultOwnerID, func() goal.Change {
		d := goalDoc(t, backend, doc.Goal.ID)
		c := goal.Base(d, time.Now())
		c.Goal.State = goal.StateSettingUp
		return c
	}())
	if err != nil {
		t.Fatal(err)
	}
	action := GoalAction{GoalID: setup.Goal.ID, Operation: goal.OperationCreate, Trigger: goal.TriggerSetup}
	first, err := runtime.HandleGoalAction(t.Context(), session.ID, "", "", "每天收盘后告诉我大盘", action, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	link, _ := goalDoc(t, backend, doc.Goal.ID).Session(session.ID)
	card, _ := link.CardFor(first.Message.ID)
	if !strings.Contains(string(card), `"kind":"survey"`) || !strings.Contains(string(card), `"kind":"cadence"`) || !strings.Contains(string(card), `"default":{"kind":"weekdays"`) {
		t.Fatalf("first setup turn card = %s", card)
	}
	// The answer is a discussion in a setting-up goal, which continues setup.
	// The cadence answer comes back as a plain line and wins over the model's.
	second, err := runtime.HandleMessage(t.Context(), session.ID, "关注范围：大盘\n多久跟进一次？：每周一三五 21:00")
	if err != nil {
		t.Fatal(err)
	}
	link, _ = goalDoc(t, backend, doc.Goal.ID).Session(session.ID)
	card, _ = link.CardFor(second.Message.ID)
	if !strings.Contains(string(card), `"kind":"confirm"`) || !strings.Contains(string(card), goal.Disclaimer(goal.CategoryFinance, "zh")) {
		t.Fatalf("second setup turn card = %s", card)
	}
	for _, label := range []string{"我会帮你盯", "我会问你", "我不会做", "什么时候算完成", "节奏与汇报", "每周一三五 21:00", `"items"`} {
		if !strings.Contains(string(card), label) {
			t.Fatalf("confirm card lacks %s: %s", label, card)
		}
	}
	got := goalDoc(t, backend, doc.Goal.ID)
	if got.Goal.State != goal.StateSettingUp || !strings.HasPrefix(got.Goal.Brief, "每天汇总") || got.Goal.Cadence.Recurrence() != "weekdays:1,3,5" || len(got.Goal.Boundaries) != 1 || got.Goal.Boundaries[0] != goal.DefaultBoundaryZH || got.Goal.ReportStyle == "" {
		t.Fatalf("setup did not write the requirements: %#v", got.Goal)
	}
}

func TestGoalNoteTakesNewPointsOnce(t *testing.T) {
	runtime, backend, session, doc := newGoalRuntime(t)
	if _, err := runtime.store.AddMessage(t.Context(), app.Message{SessionID: session.ID, Role: "user", Content: "记住：我只关心沪深 300", CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if err := runtime.RunGoalNote(t.Context(), app.DefaultOwnerID, doc.Goal.ID, session.ID); err != nil {
		t.Fatal(err)
	}
	after := goalDoc(t, backend, doc.Goal.ID)
	link, _ := after.Session(session.ID)
	if len(after.Notes) != 1 || link.NotedSeq == 0 {
		t.Fatalf("notes = %#v link = %#v", after.Notes, link)
	}
	// Nothing new: no second note and no model call needed.
	if err := runtime.RunGoalNote(t.Context(), app.DefaultOwnerID, doc.Goal.ID, session.ID); err != nil {
		t.Fatal(err)
	}
	if got := goalDoc(t, backend, doc.Goal.ID); len(got.Notes) != 1 || got.Goal.Revision != after.Goal.Revision {
		t.Fatalf("second note run changed the goal: %#v", got.Notes)
	}
}

func TestGoalMainChatCreateAndAmbiguity(t *testing.T) {
	runtime, backend, session, doc := newGoalRuntime(t)
	route := app.RouteDecision{Status: app.RouteMatched, Slots: app.RouteSlots{Operation: app.RouteOperationCreate}}
	run := app.AgentRun{ID: app.NewID("run"), SessionID: session.ID, State: "running", StartedAt: time.Now()}
	result, err := runtime.runGoalFromMainChat(t.Context(), run, route, "帮我建个目标每天跟踪 AI 新闻", app.DefaultOwnerID, app.ReturnRoute{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(backend.created) != 1 || !strings.Contains(result.Message.Content, "已新建目标") {
		t.Fatalf("create = %v reply = %q", backend.created, result.Message.Content)
	}
	// Two goals and a sentence naming neither: ask which.
	route.Slots.Operation = app.RouteOperationRead
	run.ID = app.NewID("run")
	result, err = runtime.runGoalFromMainChat(t.Context(), run, route, "最近怎么样", app.DefaultOwnerID, app.ReturnRoute{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if result.Run.State != "clarification_required" || !strings.Contains(result.Message.Content, "哪个目标") {
		t.Fatalf("ambiguous = %q %q", result.Run.State, result.Message.Content)
	}
	_ = doc
}

func TestIsInfoQuotaError(t *testing.T) {
	if !IsInfoQuotaError(&infinimeshinfo.APIError{StatusCode: 402}) || !IsInfoQuotaError(&infinimeshinfo.APIError{StatusCode: 429, Code: "INSUFFICIENT_CREDITS"}) {
		t.Fatal("quota not recognised")
	}
	if IsInfoQuotaError(&infinimeshinfo.APIError{StatusCode: 500, Code: "INTERNAL"}) || IsInfoQuotaError(errors.New("timeout")) || IsInfoQuotaError(nil) {
		t.Fatal("non-quota error recognised as quota")
	}
}

func TestSanitizeGoalUpdatePerOperation(t *testing.T) {
	doc := goal.Doc{Goal: goal.Goal{ID: "g", State: goal.StateActive}, WatchItems: []goal.WatchItem{
		{ID: "ext", Name: "大盘", Need: "收盘", Source: goal.SourceExternal}, {ID: "usr", Name: "体重", Need: "体重", Source: goal.SourceUser}}}
	var out goalModelOutput
	out.Status.Headline = "h"
	out.Record = goal.RecordDraft{Outcome: goal.OutcomeChanged, Headline: "r"}
	out.Requirements.Title = "新名字"
	out.WatchItems = []goalWatchOut{{ID: "ext", Op: goal.WatchUpsert, Name: "改名", Value: "3,200"}, {Op: goal.WatchUpsert, Name: "新项", Need: "新", Source: goal.SourceExternal}}
	out.Asks = []goal.AskDraft{{ItemID: "usr", Text: "体重多少？"}, {ItemID: "ext", Text: "不该问"}}
	out.Notes.Add = []goal.NoteDraft{{Text: "n", Kind: "bogus"}}
	sanitize := func(op string) goal.Update {
		e := goalExecution{doc: doc, op: op}
		return e.sanitize(out)
	}
	for _, op := range []string{goal.OperationView, goal.OperationNote, goal.OperationCreate} {
		u := sanitize(op)
		if u.Status != nil || u.Record != nil {
			t.Fatalf("%s kept status or record: %#v", op, u)
		}
		if err := goal.ValidateUpdate(op, u); err != nil {
			t.Fatalf("%s sanitized update invalid: %v", op, err)
		}
	}
	if u := sanitize(goal.OperationNote); len(u.Notes.Add) != 1 || u.Notes.Add[0].Kind != goal.NoteFact {
		t.Fatalf("note kind = %#v", u.Notes.Add)
	}
	u := sanitize(goal.OperationDiscuss)
	if u.Status != nil || u.Record == nil || u.Record.Outcome != goal.OutcomeAdjusted || goal.ValidateUpdate(goal.OperationDiscuss, u) != nil {
		t.Fatalf("discuss = %#v", u)
	}
	u = sanitize(goal.OperationUpdate)
	if u.Status == nil || u.Requirements != nil || goal.ValidateUpdate(goal.OperationUpdate, u) != nil {
		t.Fatalf("update = %#v", u)
	}
	// A check writes values only, of known items, and asks only user items.
	if len(u.WatchItems) != 1 || u.WatchItems[0].ID != "ext" || u.WatchItems[0].Name != "" || *u.WatchItems[0].Value != "3,200" || len(u.Asks) != 1 || u.Asks[0].ItemID != "usr" {
		t.Fatalf("update parts = %#v %#v", u.WatchItems, u.Asks)
	}
}

func TestGoalWorkflowInputIsIsolatedPerGoal(t *testing.T) {
	runtime, backend, sessionA, docA := newGoalRuntime(t)
	ctx := t.Context()
	// Goal A: a discussion and a note.
	if _, err := runtime.HandleMessage(ctx, sessionA.ID, "记住：A 目标的秘密偏好"); err != nil {
		t.Fatal(err)
	}
	if len(goalDoc(t, backend, docA.Goal.ID).Notes) != 1 {
		t.Fatal("A's note was not kept")
	}
	// Goal B with its own conversation.
	sessionB := storetest.MustCreateSessionWithScope(t, backend.MemoryStore, "goal b", app.DefaultOwnerID, t.TempDir(), "web", false)
	g, _ := goal.NewGoal(goal.NewGoalInput{OwnerID: app.DefaultOwnerID, Kind: goal.KindPlan, Category: goal.CategorySport, Request: "每周跑 3 次"}, time.Now())
	g.State = goal.StateActive
	docB, _ := backend.MemoryStore.ApplyGoalChange(ctx, app.DefaultOwnerID, goal.Change{Create: true, Goal: g})
	docB, _ = backend.MemoryStore.ApplyGoalChange(ctx, app.DefaultOwnerID, goal.LinkSession(docB, sessionB.ID, time.Now()))
	exec := goalExecution{r: runtime, doc: docB, op: goal.OperationUpdate, trigger: goal.TriggerSchedule,
		in: goalRunInput{run: app.AgentRun{ID: "run_b", SessionID: sessionB.ID}, ownerID: app.DefaultOwnerID, action: GoalAction{GoalID: docB.Goal.ID}}}
	raw := string(exec.request(ctx, nil, false))
	_ = backend
	if strings.Contains(raw, "秘密偏好") || strings.Contains(raw, docA.Goal.Title) {
		t.Fatalf("goal B's workflow input carries goal A's content: %s", raw)
	}
}

func TestGoalMainChatViewReadsOneGoalAndWritesNothing(t *testing.T) {
	runtime, backend, session, doc := newGoalRuntime(t)
	ctx := t.Context()
	g, _ := goal.NewGoal(goal.NewGoalInput{OwnerID: app.DefaultOwnerID, Kind: goal.KindPlan, Category: goal.CategorySport, Request: "跑步计划"}, time.Now())
	g.State = goal.StateActive
	running, _ := backend.MemoryStore.ApplyGoalChange(ctx, app.DefaultOwnerID, goal.Change{Create: true, Goal: g})
	route := app.RouteDecision{Status: app.RouteMatched, Slots: app.RouteSlots{Operation: app.RouteOperationRead}}
	run := app.AgentRun{ID: app.NewID("run"), SessionID: session.ID, State: "running", StartedAt: time.Now()}
	result, err := runtime.runGoalFromMainChat(ctx, run, route, "我的跑步计划怎么样了", app.DefaultOwnerID, app.ReturnRoute{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if result.RouteDecision == nil || result.RouteDecision.Slots.TargetRef != running.Goal.ID {
		t.Fatalf("main chat picked %+v", result.RouteDecision)
	}
	for _, id := range []string{running.Goal.ID, doc.Goal.ID} {
		after := goalDoc(t, backend, id)
		if after.RecordCount != 0 || len(after.Notes) != 0 || after.Goal.Revision != map[string]int64{running.Goal.ID: running.Goal.Revision, doc.Goal.ID: doc.Goal.Revision}[id] {
			t.Fatalf("view wrote goal %s: %#v", id, after)
		}
	}
}
