package agent

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/goals"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/goal"
)

// newRealGoalRuntime is a goal runtime on the configured real model with a
// fake mailbox, so no search or mail account is touched.
func newRealGoalRuntime(t *testing.T) (Runtime, *sourceGoalBackend, app.Session) {
	t.Helper()
	runtime, st, session, _ := newRealModelRuntime(t, "SPARKCLAW_RUN_REAL_GOALS")
	backend := &sourceGoalBackend{fakeGoalBackend: &fakeGoalBackend{MemoryStore: st}}
	return runtime.WithGoals(backend), backend, session
}

func createRealGoal(t *testing.T, b *sourceGoalBackend, session app.Session, in goal.NewGoalInput, state string) goal.Doc {
	t.Helper()
	in.OwnerID = app.DefaultOwnerID
	g, err := goal.NewGoal(in, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	g.State, g.Workspace = state, t.TempDir()
	doc, err := b.MemoryStore.ApplyGoalChange(t.Context(), app.DefaultOwnerID, goal.Change{Create: true, Goal: g})
	if err != nil {
		t.Fatal(err)
	}
	doc, err = b.MemoryStore.ApplyGoalChange(t.Context(), app.DefaultOwnerID, goal.LinkSession(doc, session.ID, time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

// Setup classifies a goal whose category the owner left open, and gives its
// external items the channel the request points at.
func TestRealGoalSetup(t *testing.T) {
	for _, c := range []struct{ request, category, channel string }{
		{"帮我盯着黄金价格，跌了告诉我", goal.CategoryFinance, goal.ChannelSearch},
		{"每天提醒我量血压，帮我记录变化", goal.CategoryHealth, ""},
		{"我想盯着罗技 G304 鼠标在京东和淘宝的价格，降到 100 以下告诉我", "", goal.ChannelShopping},
		{"留意学校发来的录取通知邮件，有消息告诉我", "", goal.ChannelMail},
		{"每周汇总一次人工智能行业的重要新闻", goal.CategoryNews, goal.ChannelSearch},
		{"I want to run a 10K in three months, keep me on track", goal.CategorySport, ""},
	} {
		t.Run(c.request, func(t *testing.T) {
			runtime, backend, session := newRealGoalRuntime(t)
			doc := createRealGoal(t, backend, session, goal.NewGoalInput{CategoryAuto: true, Request: c.request}, goal.StateSettingUp)
			result, err := runtime.HandleGoalAction(t.Context(), session.ID, "", "", c.request, GoalAction{GoalID: doc.Goal.ID, Operation: goal.OperationCreate, Trigger: goal.TriggerSetup}, nil, nil)
			if err != nil || result.Run.State != "completed" {
				t.Fatalf("run = %+v err = %v reply = %q", result.Run.State, err, result.Message.Content)
			}
			doc = goalDoc(t, backend.fakeGoalBackend, doc.Goal.ID)
			channels := []string{}
			for _, w := range doc.LiveWatchItems() {
				t.Logf("item %q source=%s channel=%s spec=%+v", w.Name, w.Source, w.ChannelOf(), w.SourceSpec)
				if w.Source == goal.SourceExternal {
					channels = append(channels, w.ChannelOf())
				}
			}
			t.Logf("title=%q category=%s", doc.Goal.Title, doc.Goal.Category)
			if c.category != "" && doc.Goal.Category != c.category {
				t.Errorf("category = %s, want %s", doc.Goal.Category, c.category)
			}
			if c.channel == "" {
				return
			}
			if len(doc.LiveWatchItems()) == 0 {
				// Setup may ask what to watch before it lists anything.
				t.Logf("reply=%q", result.Message.Content)
				if !strings.Contains(result.Message.Content, "关注") && !strings.Contains(result.Message.Content, "盯") {
					t.Error("setup listed nothing to watch and did not ask")
				}
				return
			}
			if !slices.Contains(channels, c.channel) {
				t.Errorf("channels = %v, want %s", channels, c.channel)
			}
		})
	}
}

// The date a check needs stands far down a long mail: the excerpt must reach
// it and the model must report it.
func TestRealGoalCheckReadsALongMail(t *testing.T) {
	runtime, backend, session := newRealGoalRuntime(t)
	doc := createRealGoal(t, backend, session, goal.NewGoalInput{Category: goal.CategoryLife, Request: "盯着 Acme 的面试安排"}, goal.StateActive)
	intro := strings.Repeat("感谢您对 Acme 的关注，我们重视每一位候选人的体验，并会在流程中提供必要的支持。", 60)
	backend.mails = []goals.GoalMail{{ID: "m1", From: "hr@acme.example", Subject: "Acme 面试流程说明", ArrivedAt: time.Now().UTC().Add(-time.Hour).Format(time.RFC3339), Body: intro + "您的终面安排在 1 月 14 日 15:30，地点为 3 号楼 502 室。"}}
	doc, id := putSourceItem(t, backend, doc, "终面安排", "Acme 终面的日期、时间和地点", &goal.SourceSpec{Channel: goal.ChannelMail, Keywords: []string{"Acme"}})
	runGoalCheck(t, runtime, session, doc)
	after := goalDoc(t, backend.fakeGoalBackend, doc.Goal.ID)
	w, _ := after.WatchItem(id)
	t.Logf("value=%q headline=%q", w.Value, after.Records[0].Headline)
	if !strings.Contains(w.Value, "15:30") || !strings.Contains(w.Value, "502") {
		t.Errorf("watch value = %q", w.Value)
	}
}

// A review writes a digest that follows the records: the direction is right
// and no figure is made up.
func TestRealGoalReview(t *testing.T) {
	runtime, backend, session := newRealGoalRuntime(t)
	doc := createRealGoal(t, backend, session, goal.NewGoalInput{Category: goal.CategoryHealth, Request: "三个月内把体重从 80 公斤减到 72 公斤"}, goal.StateActive)
	weights := []string{"80.0", "79.4", "79.1", "78.2", "78.5", "77.3", "76.8"}
	for i, kg := range weights {
		c := goal.Base(doc, time.Now())
		at := time.Now().Add(time.Duration(i-len(weights)) * 7 * 24 * time.Hour)
		c.AppendRecords = []goal.Record{{ID: goal.NewID("grc"), GoalID: doc.Goal.ID, Seq: int64(i + 1), Trigger: goal.TriggerSchedule, Outcome: goal.OutcomeChanged, Headline: "体重 " + kg + " 公斤", Summary: fmt.Sprintf("第 %d 周称重 %s 公斤。", i+1, kg), Metrics: []goal.Metric{{Label: "体重", Value: kg + " kg"}}, StartedAt: at, FinishedAt: at}}
		var err error
		if doc, err = backend.MemoryStore.ApplyGoalChange(t.Context(), app.DefaultOwnerID, c); err != nil {
			t.Fatal(err)
		}
	}
	result, err := runtime.HandleGoalAction(t.Context(), session.ID, "", "", "复盘", GoalAction{GoalID: doc.Goal.ID, Operation: goal.OperationReview, Trigger: goal.TriggerReview, Review: goal.ReviewAuto}, nil, nil)
	if err != nil || result.Run.State != "completed" {
		t.Fatalf("run = %+v err = %v", result.Run.State, err)
	}
	digest, ok := goalDoc(t, backend.fakeGoalBackend, doc.Goal.ID).LatestDigest()
	if !ok {
		t.Fatal("the review wrote no digest")
	}
	text := digest.Summary + digest.Progress + strings.Join(digest.Patterns, "") + digest.Body
	t.Logf("digest = %+v", digest)
	if !strings.Contains(text, "76.8") || !strings.Contains(text, "3.2") {
		t.Error("the digest leaves out the latest weight or the total change")
	}
}
