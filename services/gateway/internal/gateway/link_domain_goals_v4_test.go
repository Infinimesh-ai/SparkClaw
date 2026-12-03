package gateway

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/goal"
	"github.com/Chiiz0/SparkClaw/services/link/contract"
)

// setUpGoal creates a goal and answers its questionnaire, so the mock
// setup fills the requirements, then confirms it.
func (r *goalTestRig) setUpGoal(t *testing.T) (string, string) {
	t.Helper()
	if r.b.server.cfg.Workspaces.DefaultRoot == "" {
		r.b.server.cfg.Workspaces.DefaultRoot = t.TempDir()
	}
	var created goalBody
	r.call(t, "goals.create", map[string]any{"category": "finance", "request": "每天收盘后告诉我大盘"}, &created)
	id := created.Goal["id"].(string)
	r.idle(t, created.SessionID)
	r.call(t, "goals.discuss", map[string]string{"id": id, "client_message_id": "survey-1", "content": "关注范围：大盘\n多久跟进一次？：每周一三五 21:00"}, nil)
	r.idle(t, created.SessionID)
	var page contract.SessionMessagesResult
	if err := r.phone.Request(r.ctx, contract.OpSessionMessages, contract.SessionMessagesParams{SessionID: created.SessionID}, &page); err != nil {
		t.Fatal(err)
	}
	card := string(page.Messages[len(page.Messages)-1].GoalCard)
	if !strings.Contains(card, `"kind":"confirm"`) || !strings.Contains(card, `"sections"`) || !strings.Contains(card, "我会帮你盯") {
		t.Fatalf("confirm card = %s", card)
	}
	r.call(t, "goals.confirm", map[string]string{"id": id}, nil)
	r.idle(t, created.SessionID)
	return id, created.SessionID
}

func TestLinkGoalVersion4Contract(t *testing.T) {
	r := newGoalTestRig(t)
	id, sessionID := r.setUpGoal(t)

	// goals.get carries the version 4 fields, and the old ones derived.
	var got goalBody
	r.call(t, "goals.get", map[string]string{"id": id}, &got)
	g := got.Goal
	cadence, _ := g["cadence"].(map[string]any)
	if cadence["kind"] != "weekdays" || cadence["time"] != "21:00" || g["daily_time"] != "21:00" || g["done_criteria"] != "持续关注，没有终点" || g["report_style"] == "" {
		t.Fatalf("goal = %+v", g)
	}
	if b, _ := g["boundaries"].([]any); len(b) != 1 {
		t.Fatalf("boundaries = %+v", g["boundaries"])
	}
	req, _ := g["requirements"].(map[string]any)
	if w, _ := req["watch"].([]any); len(w) != 1 || req["done"] != "持续关注，没有终点" || req["cadence"] != "每周一三五 21:00" {
		t.Fatalf("requirements = %+v", req)
	}
	for _, key := range []string{"plan", "asks", "decisions", "records", "notes", "unread_digest", "awaiting", "kind", "focus_rules"} {
		if _, ok := g[key]; !ok {
			t.Fatalf("goals.get lacks %s: %+v", key, g)
		}
	}
	if g["kind"] != goal.KindTrack {
		t.Fatalf("derived kind = %v", g["kind"])
	}
	doc, _, _ := r.repo.GetGoal(r.ctx, app.DefaultOwnerID, id, 1)
	if reminder, ok, _ := r.repo.GetReminder(r.ctx, doc.Goal.ReminderID); !ok || reminder.Recurrence != "weekdays:1,3,5" {
		t.Fatalf("reminder = %+v", reminder)
	}

	// goals.patch with a cadence moves the reminder and writes an adjusted record.
	r.call(t, "goals.patch", map[string]any{"id": id, "cadence": map[string]any{"kind": "every_n_days", "n": 2, "time": "08:30"}}, &got)
	if got.Goal["daily_time"] != "08:30" || got.Goal["last_record"].(map[string]any)["outcome"] != "adjusted" {
		t.Fatalf("patched = %+v", got.Goal)
	}
	doc, _, _ = r.repo.GetGoal(r.ctx, app.DefaultOwnerID, id, 1)
	if reminder, _, _ := r.repo.GetReminder(r.ctx, doc.Goal.ReminderID); reminder.Recurrence != "every 2 days" {
		t.Fatalf("reminder after cadence patch = %q", reminder.Recurrence)
	}

	// A user watch item: the check asks, goals.answer completes the record.
	doc, _, _ = r.repo.GetGoal(r.ctx, app.DefaultOwnerID, id, 1)
	c := goal.Base(doc, time.Now())
	c.PutWatchItems = []goal.WatchItem{{ID: goal.NewID("gwi"), GoalID: id, Position: 2, Name: "持仓", Need: "今天的持仓市值", Source: goal.SourceUser}}
	if _, err := r.repo.ApplyGoalChange(r.ctx, app.DefaultOwnerID, c); err != nil {
		t.Fatal(err)
	}
	if err := r.b.server.RunScheduledGoalCheck(r.ctx, app.DefaultOwnerID, id); err != nil {
		t.Fatal(err)
	}
	r.idle(t, sessionID)
	r.call(t, "goals.get", map[string]string{"id": id}, &got)
	awaiting, _ := got.Goal["awaiting"].(map[string]any)
	asks, _ := got.Goal["asks"].([]any)
	if awaiting == nil || len(asks) != 1 {
		t.Fatalf("awaiting = %+v asks = %+v", got.Goal["awaiting"], got.Goal["asks"])
	}
	var updates struct {
		Goals []map[string]any `json:"goals"`
	}
	r.call(t, "goals.updates", map[string]any{}, &updates)
	if len(updates.Goals) != 1 {
		t.Fatalf("awaiting goal not in updates: %+v", updates)
	}
	var answered map[string]string
	if status := r.call(t, "goals.answer", map[string]any{"id": id, "question_id": awaiting["id"], "text": "12 万"}, &answered); status != http.StatusOK || answered["run_id"] == "" || answered["session_id"] != sessionID {
		t.Fatalf("answer %d %+v", status, answered)
	}
	r.idle(t, sessionID)
	r.call(t, "goals.get", map[string]string{"id": id}, &got)
	last := got.Goal["last_record"].(map[string]any)
	if got.Goal["awaiting"] != nil || last["completed_at"] == "" || !strings.Contains(last["headline"].(string), "12 万") {
		t.Fatalf("after answer: awaiting %+v last %+v", got.Goal["awaiting"], last)
	}
	if status := r.call(t, "goals.answer", map[string]any{"id": id, "question_id": awaiting["id"], "text": "13 万"}, nil); status != http.StatusConflict {
		t.Fatalf("second answer = %d", status)
	}

	// A proposal is answered without the model; an ordinary decision can
	// be dismissed.
	doc, _, _ = r.repo.GetGoal(r.ctx, app.DefaultOwnerID, id, 1)
	style := "一句话结论"
	proposal := goal.Question{ID: goal.NewID("gq"), GoalID: id, Kind: goal.QuestionDecide, Text: "汇报改成一句话？", Options: goal.ProposalOptions(true), Origin: goal.OriginReview,
		Proposal: &goal.Proposal{Requirements: &goal.RequirementsPatch{ReportStyle: &style}}, State: goal.QuestionOpen, CreatedAt: time.Now()}
	decision := goal.Question{ID: goal.NewID("gq"), GoalID: id, Kind: goal.QuestionDecide, Text: "要不要加上黄金？", Options: []string{"加", "不加"}, Origin: goal.OriginUpdate, State: goal.QuestionOpen, CreatedAt: time.Now()}
	c = goal.Base(doc, time.Now())
	c.PutQuestions = []goal.Question{proposal, decision}
	if _, err := r.repo.ApplyGoalChange(r.ctx, app.DefaultOwnerID, c); err != nil {
		t.Fatal(err)
	}
	r.call(t, "goals.get", map[string]string{"id": id}, &got)
	if got.Goal["needs_input"] != true || len(got.Goal["decisions"].([]any)) != 2 || len(got.Goal["status"].(map[string]any)["actions"].([]any)) == 0 {
		t.Fatalf("decisions = %+v status = %+v", got.Goal["decisions"], got.Goal["status"])
	}
	if status := r.call(t, "goals.answer", map[string]any{"id": id, "question_id": proposal.ID, "option": "同意"}, &got); status != http.StatusOK || got.Goal["report_style"] != style {
		t.Fatalf("proposal answer %d %+v", status, got.Goal)
	}
	if status := r.call(t, "goals.dismiss", map[string]any{"id": id, "question_id": decision.ID}, &got); status != http.StatusOK || got.Goal["needs_input"] != false {
		t.Fatalf("dismiss %d %+v", status, got.Goal)
	}

	// Records page newest first with a seq cursor.
	var page struct {
		Records []map[string]any `json:"records"`
		Next    int64            `json:"next_before_seq"`
	}
	r.call(t, "goals.records", map[string]any{"id": id, "limit": 2}, &page)
	if len(page.Records) != 2 || page.Next == 0 || int64(page.Records[1]["seq"].(float64)) != page.Next {
		t.Fatalf("records page = %+v", page)
	}
	first := page.Records[0]["seq"].(float64)
	before := page.Next
	page.Records, page.Next = nil, 0
	r.call(t, "goals.records", map[string]any{"id": id, "limit": 50, "before_seq": before}, &page)
	if len(page.Records) == 0 || page.Next != 0 {
		t.Fatalf("second page = %+v", page)
	}
	for _, rec := range page.Records {
		if rec["seq"].(float64) >= first-1 {
			t.Fatalf("second page overlaps the first: %+v", page.Records)
		}
		if _, ok := rec["provenance"]; !ok {
			t.Fatalf("record without provenance: %+v", rec)
		}
	}

	// goals.review queues a hidden review; running it writes a digest.
	var queued map[string]bool
	if status := r.call(t, "goals.review", map[string]string{"id": id}, &queued); status != http.StatusOK || !queued["queued"] {
		t.Fatalf("review %d %+v", status, queued)
	}
	if doc, _, _ = r.repo.GetGoal(r.ctx, app.DefaultOwnerID, id, 1); !doc.Goal.Flags.ReviewQueued {
		t.Fatal("review flag not set")
	}
	if err := r.b.server.RunScheduledGoalReview(r.ctx, app.DefaultOwnerID, id, goal.ReviewManual); err != nil {
		t.Fatal(err)
	}
	r.idle(t, sessionID)
	r.call(t, "goals.get", map[string]string{"id": id}, &got)
	digest, _ := got.Goal["latest_digest"].(map[string]any)
	if digest == nil || got.Goal["unread_digest"] != true || digest["summary"] == "" {
		t.Fatalf("digest = %+v", got.Goal["latest_digest"])
	}
	var digests struct {
		Digests []map[string]any `json:"digests"`
	}
	r.call(t, "goals.digests", map[string]any{"id": id}, &digests)
	if len(digests.Digests) != 1 || digests.Digests[0]["id"] != digest["id"] {
		t.Fatalf("digests = %+v", digests)
	}
	r.call(t, "goals.read", map[string]string{"id": id}, &got)
	if got.Goal["unread_digest"] != false {
		t.Fatal("read did not clear the unread digest")
	}

	// Ending: every goal can end; the closing review runs first.
	if status := r.call(t, "goals.complete", map[string]string{"id": id}, &got); status != http.StatusOK || got.Goal["state"] != "done" {
		t.Fatalf("complete %d %+v", status, got.Goal)
	}
	doc, _, _ = r.repo.GetGoal(r.ctx, app.DefaultOwnerID, id, 1)
	if doc.Goal.ReminderID != "" {
		t.Fatal("a finished goal kept its reminder")
	}
	if doc.Goal.Flags.Closing {
		if err := r.b.server.RunScheduledGoalReview(r.ctx, app.DefaultOwnerID, id, goal.ReviewClose); err != nil {
			t.Fatal(err)
		}
		r.idle(t, sessionID)
	}
	doc, _, _ = r.repo.GetGoal(r.ctx, app.DefaultOwnerID, id, 1)
	if doc.Records[0].Outcome != goal.OutcomeDone || doc.Goal.Flags.Closing {
		t.Fatalf("closed goal = %+v %+v", doc.Goal.Flags, doc.Records[0])
	}
	_ = agent.GoalAction{}
}
