package gateway

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/goal"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/goals"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/infinimeshinfo"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/storetest"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/websearch"
	"github.com/Chiiz0/SparkClaw/services/link/contract"
	"github.com/Chiiz0/SparkClaw/services/link/linkclient"
)

type goalTestRig struct {
	b       *linkTestBackend
	phone   *linkclient.Client
	desk    *linkclient.Client
	ctx     context.Context
	repo    *store.MemoryStore
	backend *goals.AgentBackend
	quota   bool
}

func newGoalTestRig(t *testing.T) *goalTestRig {
	t.Helper()
	b := newLinkTestBackend(t)
	rig := &goalTestRig{b: b, repo: b.server.store.(*store.MemoryStore)}
	rig.backend = goals.NewAgentBackend(rig.repo, func(ctx context.Context, query string) (websearch.Result, error) {
		if rig.quota {
			return websearch.Result{}, &infinimeshinfo.APIError{StatusCode: 402, Code: "QUOTA_EXCEEDED"}
		}
		return websearch.Result{Query: query}, nil
	})
	b.server.runtime = b.server.runtime.WithGoals(rig.backend)
	rig.backend.Bind(b.server.goalService())
	phone, _, phoneRec, _ := newLinkTestDevice(t, b, contract.ClassPhone, contract.Conditions{Screen: contract.ScreenSmall, Attachments: true})
	desk, _, deskRec, _ := newLinkTestDevice(t, b, contract.ClassDesktop, contract.Conditions{Screen: contract.ScreenLarge, Attachments: true})
	writeLinkDirectory(t, b.stateDir, phoneRec, deskRec)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	t.Cleanup(cancel)
	for _, c := range []*linkclient.Client{phone, desk} {
		c.Start(ctx)
		t.Cleanup(c.Close)
		if c.WaitReady(ctx) != nil {
			t.Fatal("not ready")
		}
	}
	rig.phone, rig.desk, rig.ctx = phone, desk, ctx
	return rig
}

// call is a goals method; the domain answer's body is decoded into out.
func (r *goalTestRig) call(t *testing.T, method string, args any, out any) int {
	t.Helper()
	key := ""
	switch method {
	case "goals.list", "goals.updates", "goals.get", "goals.records", "goals.digests", "goals.export", "goals.templates", "goals.metrics":
	default:
		key = newLinkUUID()
	}
	var result struct {
		Status int             `json:"status"`
		Body   json.RawMessage `json:"body"`
	}
	if err := linkDomainCall(r.ctx, r.phone, method, args, key, &result); err != nil {
		t.Fatalf("%s: %v", method, err)
	}
	if out != nil && len(result.Body) > 0 {
		if err := json.Unmarshal(result.Body, out); err != nil {
			t.Fatalf("%s body: %v", method, err)
		}
	}
	return result.Status
}

// idle waits until no run is in progress in the conversation.
func (r *goalTestRig) idle(t *testing.T, sessionID string) {
	t.Helper()
	for i := 0; i < 400; i++ {
		if !r.b.server.link.runs.running(sessionID) {
			var st contract.RunStatus
			if err := r.phone.Request(r.ctx, contract.OpRunStatus, contract.RunRef{SessionID: sessionID}, &st); err == nil && st.State != contract.RunRunning {
				return
			}
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("conversation %s is still running", sessionID)
}

type goalBody struct {
	Goal      map[string]any `json:"goal"`
	SessionID string         `json:"session_id"`
	RunID     string         `json:"run_id"`
}

func TestLinkGoalsLifecycle(t *testing.T) {
	r := newGoalTestRig(t)
	var created goalBody
	if status := r.call(t, "goals.create", map[string]any{"kind": "track", "category": "finance", "request": "每天收盘后告诉我大盘"}, &created); status != http.StatusOK || created.SessionID == "" {
		t.Fatalf("create %d %+v", status, created)
	}
	id := created.Goal["id"].(string)
	if created.Goal["state"] != "setting_up" || created.Goal["current_session_id"] != created.SessionID {
		t.Fatalf("created goal %+v", created.Goal)
	}
	r.idle(t, created.SessionID)

	// The setup turn carries a questionnaire card at the message's top level.
	var page contract.SessionMessagesResult
	if err := r.phone.Request(r.ctx, contract.OpSessionMessages, contract.SessionMessagesParams{SessionID: created.SessionID}, &page); err != nil {
		t.Fatal(err)
	}
	if page.Session.GoalID != id || len(page.Messages) < 2 || page.Messages[0].Content != "每天收盘后告诉我大盘" {
		t.Fatalf("goal conversation %+v", page)
	}
	if card := string(page.Messages[len(page.Messages)-1].GoalCard); !strings.Contains(card, `"kind":"survey"`) {
		t.Fatalf("setup card = %s", card)
	}

	// The phone's sync marks the conversation; the desktop never sees it.
	var phoneSync, deskSync contract.SyncChangesResult
	_ = r.phone.Request(r.ctx, contract.OpSyncChanges, contract.SyncChangesParams{}, &phoneSync)
	_ = r.desk.Request(r.ctx, contract.OpSyncChanges, contract.SyncChangesParams{}, &deskSync)
	if len(phoneSync.Sessions) != 1 || phoneSync.Sessions[0].GoalID != id {
		t.Fatalf("phone sync %+v", phoneSync.Sessions)
	}
	for _, h := range deskSync.Sessions {
		if h.ID == created.SessionID {
			t.Fatal("desktop listed a goal conversation")
		}
	}
	rec := httptest.NewRecorder()
	r.b.server.listSessions(rec, httptest.NewRequest(http.MethodGet, "/api/sessions", nil))
	if strings.Contains(rec.Body.String(), created.SessionID) {
		t.Fatal("host WebChat listed a goal conversation")
	}

	// Confirming starts following: one daily reminder and the first check.
	var confirmed goalBody
	if status := r.call(t, "goals.confirm", map[string]string{"id": id}, &confirmed); status != http.StatusOK || confirmed.Goal["state"] != "active" {
		t.Fatalf("confirm %d %+v", status, confirmed.Goal)
	}
	r.idle(t, created.SessionID)
	doc, _, _ := r.repo.GetGoal(r.ctx, app.DefaultOwnerID, id, 10)
	reminderID := doc.Goal.ReminderID
	reminder, ok, _ := r.repo.GetReminder(r.ctx, reminderID)
	// A finance goal's recommended cadence is 17:40 on working days; the
	// reminder's recurrence is derived from it.
	if !ok || reminder.Status != "pending" || reminder.Recurrence != "weekdays:1,2,3,4,5" || !strings.Contains(reminder.Text, id) {
		t.Fatalf("reminder %+v %v", reminder, ok)
	}
	if doc.RecordCount != 1 || doc.Records[0].Trigger != goal.TriggerSetup || strings.Contains(doc.Records[0].Body, goal.Disclaimer(goal.CategoryFinance, "zh")) {
		t.Fatalf("first check %+v", doc.Records)
	}
	// Confirmed before setup settled it: the first check fills the watch
	// items and asks when the goal is done (no silent "ongoing").
	decisions := doc.OpenQuestions(goal.QuestionDecide)
	if len(doc.LiveWatchItems()) == 0 || doc.Goal.DoneCriteria != "" || len(decisions) != 1 || !strings.Contains(decisions[0].Text, "完成") {
		t.Fatalf("setup completion: items %+v done %q decisions %+v", doc.LiveWatchItems(), doc.Goal.DoneCriteria, decisions)
	}
	r.call(t, "goals.dismiss", map[string]any{"id": id, "question_id": decisions[0].ID}, nil)

	// 今日 updates show the unread report until it is read.
	var updates struct {
		Goals []map[string]any `json:"goals"`
	}
	r.call(t, "goals.updates", map[string]any{}, &updates)
	if len(updates.Goals) != 1 || updates.Goals[0]["unread"] != true {
		t.Fatalf("updates %+v", updates)
	}
	r.call(t, "goals.read", map[string]string{"id": id, "record_id": doc.Records[0].ID}, nil)
	r.call(t, "goals.updates", map[string]any{}, &updates)
	if len(updates.Goals) != 0 {
		t.Fatalf("updates after read %+v", updates)
	}

	// Quota: kept status, flagged, shown in updates.
	r.quota = true
	var ran map[string]string
	if status := r.call(t, "goals.run_now", map[string]string{"id": id}, &ran); status != http.StatusOK || ran["run_id"] == "" {
		t.Fatalf("run_now %d %+v", status, ran)
	}
	r.idle(t, created.SessionID)
	var got goalBody
	r.call(t, "goals.get", map[string]string{"id": id}, &got)
	if got.Goal["quota_exhausted"] != true || got.Goal["last_record"].(map[string]any)["outcome"] != "quota" {
		t.Fatalf("quota goal %+v", got.Goal)
	}
	r.call(t, "goals.updates", map[string]any{}, &updates)
	if len(updates.Goals) != 1 {
		t.Fatalf("quota not in updates %+v", updates)
	}
	r.quota = false

	// Editing the time moves the reminder.
	r.call(t, "goals.patch", map[string]any{"id": id, "daily_time": "21:15", "focus_rules": []map[string]string{{"text": "跌超 3%"}}}, &got)
	if got.Goal["daily_time"] != "21:15" || got.Goal["last_record"].(map[string]any)["outcome"] != "adjusted" {
		t.Fatalf("patched %+v", got.Goal)
	}
	doc, _, _ = r.repo.GetGoal(r.ctx, app.DefaultOwnerID, id, 10)
	if doc.Goal.ReminderID == reminderID {
		t.Fatal("reminder was not replaced")
	}
	if old, _, _ := r.repo.GetReminder(r.ctx, reminderID); old.Status != "canceled" {
		t.Fatalf("old reminder %q", old.Status)
	}
	moved, _, _ := r.repo.GetReminder(r.ctx, doc.Goal.ReminderID)
	if loc, _ := time.LoadLocation("Asia/Shanghai"); moved.DueTime.In(loc).Format("15:04") != "21:15" {
		t.Fatalf("moved reminder due %v", moved.DueTime)
	}

	// Pausing cancels the reminder; resuming brings one back.
	r.call(t, "goals.pause", map[string]string{"id": id}, &got)
	doc, _, _ = r.repo.GetGoal(r.ctx, app.DefaultOwnerID, id, 10)
	if got.Goal["state"] != "paused" || doc.Goal.ReminderID != "" {
		t.Fatalf("paused %+v reminder %q", got.Goal["state"], doc.Goal.ReminderID)
	}
	if status := r.call(t, "goals.run_now", map[string]string{"id": id}, nil); status != http.StatusConflict {
		t.Fatalf("run_now on paused = %d", status)
	}
	r.call(t, "goals.resume", map[string]string{"id": id}, &got)
	if doc, _, _ = r.repo.GetGoal(r.ctx, app.DefaultOwnerID, id, 10); doc.Goal.ReminderID == "" {
		t.Fatal("resume did not restore the reminder")
	}

	// Notes, records, export, metrics, templates.
	var noted struct {
		Note map[string]any `json:"note"`
	}
	r.call(t, "goals.notes.put", map[string]string{"id": id, "text": "只看沪深 300"}, &noted)
	noteID, _ := noted.Note["id"].(string)
	r.call(t, "goals.notes.delete", map[string]string{"id": id, "note_id": noteID}, &got)
	if len(got.Goal["notes"].([]any)) != 0 {
		t.Fatalf("notes after delete %+v", got.Goal["notes"])
	}
	var records struct {
		Records []map[string]any `json:"records"`
	}
	r.call(t, "goals.records", map[string]any{"id": id, "limit": 50}, &records)
	if len(records.Records) < 3 {
		t.Fatalf("records %+v", records)
	}
	r.call(t, "goals.records.delete", map[string]string{"id": id, "record_id": records.Records[0]["id"].(string)}, &got)
	if int(got.Goal["record_count"].(float64)) != len(records.Records)-1 {
		t.Fatalf("record_count after delete %v", got.Goal["record_count"])
	}
	var exported map[string]string
	r.call(t, "goals.export", map[string]string{"id": id}, &exported)
	if !strings.Contains(exported["markdown"], "# ") {
		t.Fatalf("export %q", exported["markdown"])
	}
	var series struct {
		Series []map[string]any `json:"series"`
	}
	r.call(t, "goals.metrics", map[string]any{"id": id, "limit": 30}, &series)
	var templates struct {
		Templates []map[string]string `json:"templates"`
	}
	r.call(t, "goals.templates", map[string]any{}, &templates)
	if len(templates.Templates) == 0 || templates.Templates[0]["text"] == "" {
		t.Fatalf("templates %+v", templates)
	}

	// Discussion runs in the goal conversation.
	var discussed map[string]string
	if status := r.call(t, "goals.discuss", map[string]string{"id": id, "client_message_id": "discuss-1", "content": "记住：只看指数"}, &discussed); status != http.StatusOK || discussed["session_id"] != created.SessionID {
		t.Fatalf("discuss %d %+v", status, discussed)
	}
	r.idle(t, created.SessionID)
	r.call(t, "goals.get", map[string]string{"id": id}, &got)
	if len(got.Goal["notes"].([]any)) != 1 {
		t.Fatalf("discussion did not keep the note: %+v", got.Goal["notes"])
	}

	// Errors the phone maps.
	if status := r.call(t, "goals.get", map[string]string{"id": "goal_missing"}, nil); status != http.StatusNotFound {
		t.Fatalf("missing goal %d", status)
	}
	var failure map[string]any
	r.call(t, "goals.get", map[string]string{"id": "goal_missing"}, &failure)
	if failure["code"] != "goal_not_found" {
		t.Fatalf("failure body %+v", failure)
	}

	// Deleting the goal with its conversations.
	r.call(t, "goals.delete", map[string]any{"id": id, "delete_sessions": true}, nil)
	var list struct {
		Goals    []map[string]any `json:"goals"`
		Revision int64            `json:"revision"`
	}
	r.call(t, "goals.list", map[string]any{}, &list)
	if len(list.Goals) != 0 {
		t.Fatalf("list after delete %+v", list)
	}
	if _, found, _ := r.repo.GetSession(r.ctx, created.SessionID); found {
		t.Fatal("goal conversation survived delete_sessions")
	}
	// The reminder is canceled (or gone with its conversation).
	if old, found, _ := r.repo.GetReminder(r.ctx, doc.Goal.ReminderID); found && old.Status != "canceled" {
		t.Fatalf("reminder after delete %q", old.Status)
	}
}

func TestLinkGoalConversationDeleteTakesNotesFirst(t *testing.T) {
	r := newGoalTestRig(t)
	var created goalBody
	r.call(t, "goals.create", map[string]any{"kind": "plan", "category": "sport", "request": "帮我每周跑 3 次"}, &created)
	id := created.Goal["id"].(string)
	r.idle(t, created.SessionID)
	// The owner said something worth keeping in the goal conversation.
	if _, err := r.repo.AddMessage(r.ctx, app.Message{SessionID: created.SessionID, Role: "user", Content: "记住：膝盖不好，别安排连续两天", CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	var answer map[string]any
	if err := r.phone.Request(r.ctx, contract.OpSessionDelete, contract.SessionRef{SessionID: created.SessionID}, &answer); err != nil || answer["state"] != "noting" {
		t.Fatalf("delete answer %+v %v", answer, err)
	}
	waitFor(t, func() bool {
		_, found, _ := r.repo.GetSession(r.ctx, created.SessionID)
		return !found
	})
	doc, _, _ := r.repo.GetGoal(r.ctx, app.DefaultOwnerID, id, 10)
	link, _ := doc.Session(created.SessionID)
	if len(doc.LiveNotes()) != 1 || link.State != goal.SessionDeleted || doc.Goal.CurrentSessionID != "" {
		t.Fatalf("notes %+v link %+v", doc.Notes, link)
	}
}

func TestLinkGoalConversationDeleteBecomesArchiveWhenNotingFails(t *testing.T) {
	r := newGoalTestRig(t)
	var created goalBody
	// The mock model fails every call for this goal's brief.
	r.call(t, "goals.create", map[string]any{"kind": "track", "category": "news", "request": "AI 新闻 MOCK_GOAL_MODEL_ERROR"}, &created)
	id := created.Goal["id"].(string)
	r.idle(t, created.SessionID)
	var page contract.SessionMessagesResult
	_ = r.phone.Request(r.ctx, contract.OpSessionMessages, contract.SessionMessagesParams{SessionID: created.SessionID}, &page)
	if last := page.Messages[len(page.Messages)-1]; last.Content != "模型暂时不可用" {
		t.Fatalf("model failure reply %q", last.Content)
	}
	var answer map[string]any
	if err := r.phone.Request(r.ctx, contract.OpSessionDelete, contract.SessionRef{SessionID: created.SessionID}, &answer); err != nil || answer["state"] != "noting" {
		t.Fatalf("delete answer %+v %v", answer, err)
	}
	waitFor(t, func() bool {
		doc, _, _ := r.repo.GetGoal(r.ctx, app.DefaultOwnerID, id, 1)
		link, _ := doc.Session(created.SessionID)
		return link.State == goal.SessionArchived
	})
	sess, found, _ := r.repo.GetSession(r.ctx, created.SessionID)
	if !found || !sess.Archived {
		t.Fatalf("conversation was not kept archived: %+v %v", sess, found)
	}
}

func TestScheduledGoalCheckAndActivityNames(t *testing.T) {
	r := newGoalTestRig(t)
	var created goalBody
	r.call(t, "goals.create", map[string]any{"kind": "track", "category": "finance", "request": "每天收盘后告诉我大盘"}, &created)
	id := created.Goal["id"].(string)
	r.idle(t, created.SessionID)
	r.call(t, "goals.confirm", map[string]string{"id": id}, nil)
	r.idle(t, created.SessionID)
	if err := r.b.server.RunScheduledGoalCheck(r.ctx, app.DefaultOwnerID, id); err != nil {
		t.Fatal(err)
	}
	r.idle(t, created.SessionID)
	doc, _, _ := r.repo.GetGoal(r.ctx, app.DefaultOwnerID, id, 10)
	if doc.Records[0].Trigger != goal.TriggerSchedule || doc.Records[0].RunID == "" {
		t.Fatalf("scheduled record %+v", doc.Records[0])
	}
	// Another owner's check is ignored.
	if err := r.b.server.RunScheduledGoalCheck(r.ctx, "someone-else", id); err != nil {
		t.Fatal(err)
	}
	body := r.b.server.annotateGoalActivity(r.ctx, app.DefaultOwnerID, map[string]any{"activities": []any{
		map[string]any{"id": "a1", "session_id": created.SessionID, "run_id": doc.Records[0].RunID},
		map[string]any{"id": "a2", "session_id": "other"},
	}})
	items := body.(map[string]any)["activities"].([]any)
	first, second := items[0].(map[string]any), items[1].(map[string]any)
	if first["goal_id"] != id || first["goal_trigger"] != goal.TriggerSchedule || first["goal_category"] != "finance" || first["goal_title"] == "" {
		t.Fatalf("annotated %+v", first)
	}
	if _, ok := second["goal_id"]; ok {
		t.Fatalf("ordinary activity annotated %+v", second)
	}
	// Deleting the current conversation keeps the goal followed: the
	// reminder comes back on a new conversation.
	var answer map[string]any
	if err := r.phone.Request(r.ctx, contract.OpSessionDelete, contract.SessionRef{SessionID: created.SessionID}, &answer); err != nil || answer["state"] != "noting" {
		t.Fatalf("delete %+v %v", answer, err)
	}
	waitFor(t, func() bool {
		d, _, _ := r.repo.GetGoal(r.ctx, app.DefaultOwnerID, id, 1)
		rem, found, _ := r.repo.GetReminder(r.ctx, d.Goal.ReminderID)
		return d.Goal.CurrentSessionID != "" && d.Goal.CurrentSessionID != created.SessionID && found && rem.Status == "pending" && rem.SessionID == d.Goal.CurrentSessionID
	})
}

// A goal reuses one conversation for every check, so its history grows past
// the context window. The window only selects recent messages; the check
// must not fail on how many there are (work2 12/13–12/15).
func TestScheduledGoalCheckRunsAfterHistoryOutgrowsTheWindow(t *testing.T) {
	r := newGoalTestRig(t)
	var created goalBody
	r.call(t, "goals.create", map[string]any{"kind": "track", "category": "finance", "request": "每天告诉我黄金价格"}, &created)
	id := created.Goal["id"].(string)
	r.idle(t, created.SessionID)
	r.call(t, "goals.confirm", map[string]string{"id": id}, nil)
	r.idle(t, created.SessionID)
	for i := range 3*app.WorkbenchSelectedMessages + 1 {
		role := []string{"user", "assistant"}[i%2]
		if _, err := r.repo.AddMessage(r.ctx, app.Message{SessionID: created.SessionID, Role: role, Content: "历史消息", CreatedAt: time.Now().UTC()}); err != nil {
			t.Fatal(err)
		}
	}
	for check := range 2 {
		if err := r.b.server.RunScheduledGoalCheck(r.ctx, app.DefaultOwnerID, id); err != nil {
			t.Fatalf("check %d: %v", check, err)
		}
		r.idle(t, created.SessionID)
		doc, _, _ := r.repo.GetGoal(r.ctx, app.DefaultOwnerID, id, 10)
		if len(doc.Records) < check+1 || doc.Records[0].Trigger != goal.TriggerSchedule || doc.Records[0].RunID == "" {
			t.Fatalf("check %d records %+v", check, doc.Records)
		}
		run, found, err := r.repo.GetRun(r.ctx, doc.Records[0].RunID)
		if err != nil || !found || run.State != "completed" {
			t.Fatalf("check %d run %+v found=%v err=%v", check, run, found, err)
		}
	}
}

func TestLinkGoalSurvivesPhoneRebind(t *testing.T) {
	r := newGoalTestRig(t)
	var created goalBody
	r.call(t, "goals.create", map[string]any{"kind": "plan", "category": "sport", "request": "帮我每周跑 3 次"}, &created)
	id := created.Goal["id"].(string)
	r.idle(t, created.SessionID)
	// The phone is bound again: a new device identity for the same owner.
	phone2, _, rec2, _ := newLinkTestDevice(t, r.b, contract.ClassPhone, contract.Conditions{Screen: contract.ScreenSmall})
	writeLinkDirectory(t, r.b.stateDir, rec2)
	phone2.Start(r.ctx)
	t.Cleanup(phone2.Close)
	if phone2.WaitReady(r.ctx) != nil {
		t.Fatal("not ready")
	}
	r.phone = phone2
	var got goalBody
	if status := r.call(t, "goals.get", map[string]string{"id": id}, &got); status != http.StatusOK || int(got.Goal["record_count"].(float64)) != 0 {
		t.Fatalf("goal after rebind %d %+v", status, got.Goal)
	}
	var discussed map[string]string
	if status := r.call(t, "goals.discuss", map[string]string{"id": id, "client_message_id": "after-rebind", "content": "今天跑了 5 公里"}, &discussed); status != http.StatusOK || discussed["session_id"] == created.SessionID {
		t.Fatalf("discuss after rebind %d %+v", status, discussed)
	}
	r.idle(t, discussed["session_id"])
	var page contract.SessionMessagesResult
	if err := phone2.Request(r.ctx, contract.OpSessionMessages, contract.SessionMessagesParams{SessionID: discussed["session_id"]}, &page); err != nil || page.Session.GoalID != id {
		t.Fatalf("new device conversation %+v %v", page.Session, err)
	}
	doc, _, _ := r.repo.GetGoal(r.ctx, app.DefaultOwnerID, id, 1)
	if doc.Goal.DeviceID != rec2.DeviceID {
		t.Fatalf("goal device = %q", doc.Goal.DeviceID)
	}
}

func waitFor(t *testing.T, done func() bool) {
	t.Helper()
	for i := 0; i < 400; i++ {
		if done() {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatal("condition not reached")
}

// confirmedGoal creates and confirms a goal whose workspace is a temp dir,
// then runs one scheduled check (the mock writes a CSV file).
func (r *goalTestRig) confirmedGoal(t *testing.T) (string, string) {
	t.Helper()
	if r.b.server.cfg.Workspaces.DefaultRoot == "" {
		r.b.server.cfg.Workspaces.DefaultRoot = t.TempDir()
	}
	var created goalBody
	r.call(t, "goals.create", map[string]any{"kind": "track", "category": "finance", "request": "每天收盘后告诉我大盘"}, &created)
	id := created.Goal["id"].(string)
	r.idle(t, created.SessionID)
	r.call(t, "goals.confirm", map[string]string{"id": id}, nil)
	r.idle(t, created.SessionID)
	if err := r.b.server.RunScheduledGoalCheck(r.ctx, app.DefaultOwnerID, id); err != nil {
		t.Fatal(err)
	}
	r.idle(t, created.SessionID)
	return id, created.SessionID
}

func TestLinkGoalRecordFilesAreReadableByPhone(t *testing.T) {
	r := newGoalTestRig(t)
	id, _ := r.confirmedGoal(t)
	var records struct {
		Records []struct {
			Objects []map[string]any `json:"objects"`
		} `json:"records"`
	}
	if status := r.call(t, "goals.records", map[string]string{"id": id}, &records); status != http.StatusOK || len(records.Records) == 0 {
		t.Fatalf("records %d %+v", status, records)
	}
	var file map[string]any
	for _, rec := range records.Records {
		if len(rec.Objects) > 0 {
			file = rec.Objects[0]
		}
	}
	if file == nil || file["media_type"] != "text/csv" || file["title"] == "" || file["updated_at"] == "" {
		t.Fatalf("record objects %+v", records.Records)
	}
	var got goalBody
	r.call(t, "goals.get", map[string]string{"id": id}, &got)
	objects, _ := got.Goal["objects"].([]any)
	if len(objects) == 0 || objects[0].(map[string]any)["object_id"] != file["object_id"] {
		t.Fatalf("goal objects %+v, record file %+v", got.Goal["objects"], file)
	}
	var read contract.ObjectReadResult
	if err := r.phone.Request(r.ctx, contract.OpObjectRead, contract.ObjectReadParams{ObjectID: file["object_id"].(string)}, &read); err != nil {
		t.Fatalf("object.read: %v", err)
	}
	if !strings.HasPrefix(string(read.Data), "label,value") || !read.EOF {
		t.Fatalf("object.read %q eof=%v", read.Data, read.EOF)
	}
}

func TestGoalRemindersAreHiddenFromScheduleList(t *testing.T) {
	r := newGoalTestRig(t)
	id, _ := r.confirmedGoal(t)
	doc, _, _ := r.repo.GetGoal(r.ctx, app.DefaultOwnerID, id, 1)
	if doc.Goal.ReminderID == "" {
		t.Fatal("confirmed goal has no reminder")
	}
	rec := httptest.NewRecorder()
	r.b.server.listCurrentSchedules(rec, httptest.NewRequest(http.MethodGet, "/api/schedules", nil))
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), doc.Goal.ReminderID) || strings.Contains(rec.Body.String(), "goal-check") {
		t.Fatalf("schedule list %d shows the goal reminder: %s", rec.Code, rec.Body.String())
	}
}

func TestGoalRetentionPurgesAfterThirtyDays(t *testing.T) {
	r := newGoalTestRig(t)
	s := r.b.server
	kept, keptSession := r.confirmedGoal(t)
	dir := goals.ObjectsDir(s.cfg.Workspaces.DefaultRoot, kept)
	if entries, err := os.ReadDir(dir); err != nil || len(entries) == 0 {
		t.Fatalf("goal files %v %v", entries, err)
	}
	if status := r.call(t, "goals.delete", map[string]any{"id": kept, "delete_sessions": false}, nil); status != http.StatusOK {
		t.Fatalf("delete %d", status)
	}
	// A deleted goal whose conversation still exists and whose owner chose
	// to delete conversations: the purge removes the conversation too.
	other := storetest.MustCreateSessionWithScope(t, r.repo, "goal chat", app.DefaultOwnerID, "", "", false)
	g, err := goal.NewGoal(goal.NewGoalInput{OwnerID: app.DefaultOwnerID, Kind: goal.KindPlan, Category: goal.CategorySport, Request: "每周跑 3 次"}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	doc, err := r.repo.ApplyGoalChange(r.ctx, app.DefaultOwnerID, goal.Change{Create: true, Goal: g})
	if err == nil {
		doc, err = r.repo.ApplyGoalChange(r.ctx, app.DefaultOwnerID, goal.LinkSession(doc, other.ID, time.Now()))
	}
	if err != nil {
		t.Fatal(err)
	}
	gone, _ := goal.Delete(doc, true, time.Now())
	if _, err := r.repo.ApplyGoalChange(r.ctx, app.DefaultOwnerID, gone); err != nil {
		t.Fatal(err)
	}

	// Not yet 30 days: nothing is purged.
	s.applyGoalRetention(r.ctx, time.Now().Add(goal.DeletedRetention-time.Hour))
	if expired, _ := r.repo.ListExpiredGoals(r.ctx, time.Now().Add(time.Hour), 10); len(expired) != 2 {
		t.Fatalf("expired before purge = %d", len(expired))
	}
	s.applyGoalRetention(r.ctx, time.Now().Add(goal.DeletedRetention+time.Hour))
	if expired, _ := r.repo.ListExpiredGoals(r.ctx, time.Now().Add(goal.DeletedRetention+time.Hour), 10); len(expired) != 0 {
		t.Fatalf("expired after purge = %d", len(expired))
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("goal files kept: %v", err)
	}
	if links, _ := r.repo.ListGoalSessions(r.ctx, app.DefaultOwnerID); len(links) != 0 {
		t.Fatalf("goal conversation links kept: %+v", links)
	}
	if _, found, _ := r.repo.GetSession(r.ctx, keptSession); !found {
		t.Fatal("conversation removed although delete_sessions was false")
	}
	if _, found, _ := r.repo.GetSession(r.ctx, other.ID); found {
		t.Fatal("conversation kept although delete_sessions was true")
	}
}
