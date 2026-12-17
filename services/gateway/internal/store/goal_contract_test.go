package store

import (
	"errors"
	"os"
	"testing"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/goal"
)

func goalRepositoryCases(t *testing.T) map[string]GoalRepository {
	t.Helper()
	cases := map[string]GoalRepository{"memory": NewMemoryStore()}
	if dsn := os.Getenv("SPARKCLAW_TEST_POSTGRES_DSN"); dsn != "" {
		postgres, err := NewPostgresStore(t.Context(), dsn)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(postgres.Close)
		cases["postgres"] = postgres
	}
	return cases
}

func TestGoalRepositoryLifecycle(t *testing.T) {
	for name, repo := range goalRepositoryCases(t) {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			now := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
			g, err := goal.NewGoal(goal.NewGoalInput{OwnerID: "owner-a", Kind: goal.KindTrack, Category: goal.CategoryFinance, Request: "每天收盘后告诉我大盘"}, now)
			if err != nil {
				t.Fatal(err)
			}
			doc, err := repo.ApplyGoalChange(ctx, "owner-a", goal.Change{Create: true, Goal: g})
			if err != nil || doc.Goal.Revision != 1 {
				t.Fatalf("create = %#v, %v", doc.Goal, err)
			}
			if _, err := repo.ApplyGoalChange(ctx, "owner-a", goal.Change{Create: true, Goal: g}); StoreErrorCodeOf(err) != StoreErrorConflict {
				t.Fatalf("duplicate create error = %v", err)
			}
			if doc, err = repo.ApplyGoalChange(ctx, "owner-a", goal.LinkSession(doc, "s1", now)); err != nil {
				t.Fatal(err)
			}
			change, _, err := goal.ApplyUpdate(doc, goal.UpdateContext{Operation: goal.OperationUpdate, Trigger: goal.TriggerSchedule, SessionID: "s1"},
				goal.Update{Status: &goal.Status{Headline: "大盘收跌"}, Record: &goal.RecordDraft{Outcome: goal.OutcomeChanged, Headline: "大盘收跌", Body: "正文"}}, now)
			if err != nil {
				t.Fatal(err)
			}
			_, note, _ := goal.PutNote(doc, "", "只看信息", goal.NotePreference, now)
			change.PutNotes = append(change.PutNotes, note)
			doc, err = repo.ApplyGoalChange(ctx, "owner-a", change)
			if err != nil {
				t.Fatal(err)
			}
			if doc.RecordCount != 1 || doc.Records[0].Seq != 1 || len(doc.Notes) != 1 || doc.Goal.UnreadRecordID != doc.Records[0].ID {
				t.Fatalf("after update = %#v", doc)
			}
			// A stale revision is refused.
			if _, err := repo.ApplyGoalChange(ctx, "owner-a", change); !errors.Is(err, goal.ErrConflict) || StoreErrorCodeOf(err) != StoreErrorConflict {
				t.Fatalf("stale change error = %v", err)
			}
			// Another owner sees nothing.
			if _, found, _ := repo.GetGoal(ctx, "owner-b", g.ID, 5); found {
				t.Fatal("goal leaked to another owner")
			}
			if list, _ := repo.ListGoals(ctx, "owner-b"); len(list) != 0 {
				t.Fatal("list leaked to another owner")
			}
			links, err := repo.ListGoalSessions(ctx, "owner-a")
			if err != nil || len(links) != 1 || links[0].SessionID != "s1" || links[0].GoalID != g.ID {
				t.Fatalf("links = %#v, %v", links, err)
			}
			second, _, _ := goal.ApplyUpdate(doc, goal.UpdateContext{Operation: goal.OperationUpdate, Trigger: goal.TriggerManual}, goal.Update{Record: &goal.RecordDraft{Outcome: goal.OutcomeUnchanged, Headline: "无变化"}}, now)
			if doc, err = repo.ApplyGoalChange(ctx, "owner-a", second); err != nil || doc.Records[0].Seq != 2 {
				t.Fatalf("second record = %#v, %v", doc.Records, err)
			}
			records, err := repo.ListGoalRecords(ctx, "owner-a", g.ID, 0, 10)
			if err != nil || len(records) != 2 || records[0].Seq != 2 {
				t.Fatalf("records = %#v, %v", records, err)
			}
			del, err := goal.DeleteRecord(doc, records[1].ID, true, now)
			if err != nil {
				t.Fatal(err)
			}
			if doc, err = repo.ApplyGoalChange(ctx, "owner-a", del); err != nil || doc.RecordCount != 1 {
				t.Fatalf("delete record = %d, %v", doc.RecordCount, err)
			}
			gone, _ := goal.Delete(doc, false, now)
			if _, err = repo.ApplyGoalChange(ctx, "owner-a", gone); err != nil {
				t.Fatal(err)
			}
			if _, found, _ := repo.GetGoal(ctx, "owner-a", g.ID, 5); found {
				t.Fatal("deleted goal is still readable")
			}
			// Its conversations stay goal conversations (desktop filter).
			if links, _ := repo.ListGoalSessions(ctx, "owner-a"); len(links) != 1 {
				t.Fatalf("links after delete = %#v", links)
			}
		})
	}
}

func TestGoalRepositoryVersion4Parts(t *testing.T) {
	for name, repo := range goalRepositoryCases(t) {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			now := time.Now().UTC().Truncate(time.Second)
			g, err := goal.NewGoal(goal.NewGoalInput{OwnerID: "owner-v4", Category: goal.CategorySport, Request: "每周跑 3 次，每晚问我"}, now)
			if err != nil {
				t.Fatal(err)
			}
			g.State = goal.StateActive
			doc, err := repo.ApplyGoalChange(ctx, "owner-v4", goal.Change{Create: true, Goal: g})
			if err != nil {
				t.Fatal(err)
			}
			if doc.Goal.Kind != "" || !doc.Goal.Cadence.Valid() {
				t.Fatalf("new goal %#v", doc.Goal)
			}
			// Setup writes requirements, watch items and a plan.
			done, cadence := "连续 4 周每周跑满 3 次", goal.Cadence{Kind: goal.CadenceWeekdays, Weekdays: []int{1, 3, 5}, Time: "21:00"}
			bounds := []string{"不安排连续两天跑步"}
			setup, _, err := goal.ApplyUpdate(doc, goal.UpdateContext{Operation: goal.OperationCreate, Trigger: goal.TriggerSetup}, goal.Update{
				Requirements: &goal.RequirementsPatch{DoneCriteria: &done, Cadence: &cadence, Boundaries: &bounds},
				WatchItems:   []goal.WatchItemOp{{Op: goal.WatchUpsert, Name: "跑步", Need: "今天跑了没有", Source: goal.SourceUser, Target: &goal.Target{Value: 3, Unit: "次", Period: "每周"}}},
				Plan:         &goal.Plan{CurrentActions: []goal.PlanAction{{Text: "周六长跑", Who: goal.WhoUser}}},
			}, now)
			if err != nil {
				t.Fatal(err)
			}
			if doc, err = repo.ApplyGoalChange(ctx, "owner-v4", setup); err != nil {
				t.Fatal(err)
			}
			items := doc.LiveWatchItems()
			if len(items) != 1 || items[0].Target == nil || items[0].Target.Value != 3 || doc.Goal.DoneCriteria != done || !doc.Goal.Cadence.Same(cadence) ||
				len(doc.Goal.Boundaries) != 1 || len(doc.Goal.Plan.CurrentActions) != 1 || doc.Goal.DailyTime != "21:00" {
				t.Fatalf("after setup %#v items %#v", doc.Goal, items)
			}
			// A check asks; the record is awaiting.
			check, rec, err := goal.ApplyUpdate(doc, goal.UpdateContext{Operation: goal.OperationUpdate, Trigger: goal.TriggerSchedule, Provenance: []goal.Provenance{{Source: "info", Need: "n", FetchedAt: "t", URL: "https://example.com"}}},
				goal.Update{Asks: []goal.AskDraft{{ItemID: items[0].ID, Text: "今天跑了吗？", Options: []string{"跑了", "没跑"}}}, Record: &goal.RecordDraft{Outcome: goal.OutcomeAwaiting, Headline: "等你汇报"}}, now)
			if err != nil {
				t.Fatal(err)
			}
			if doc, err = repo.ApplyGoalChange(ctx, "owner-v4", check); err != nil {
				t.Fatal(err)
			}
			if !doc.Awaiting() || doc.Records[0].Outcome != goal.OutcomeAwaiting || len(doc.Records[0].Provenance) != 1 || doc.Records[0].Provenance[0].URL != "https://example.com" {
				t.Fatalf("after check %#v %#v", doc.Questions, doc.Records[0])
			}
			// Answering completes the same record.
			q := doc.OpenQuestions(goal.QuestionAsk)[0]
			answer, _, err := goal.ApplyUpdate(doc, goal.UpdateContext{Operation: goal.OperationAnswer, Trigger: goal.TriggerAnswer, Question: &q, Answer: "跑了"},
				goal.Update{Record: &goal.RecordDraft{Outcome: goal.OutcomeChanged, Headline: "跑了 5 公里", Body: "今天跑了 5 公里"}}, now)
			if err != nil {
				t.Fatal(err)
			}
			if doc, err = repo.ApplyGoalChange(ctx, "owner-v4", answer); err != nil {
				t.Fatal(err)
			}
			if doc.Awaiting() || doc.RecordCount != 1 || rec.ID != doc.Records[0].ID || doc.Records[0].Outcome != goal.OutcomeChanged || doc.Records[0].CompletedAt == nil || doc.Records[0].Headline != "跑了 5 公里" {
				t.Fatalf("after answer %#v %#v", doc.Questions, doc.Records[0])
			}
			if w, _ := doc.WatchItem(items[0].ID); w.Value != "跑了" || w.ValueAt == nil {
				t.Fatalf("item after answer %#v", w)
			}
			if len(doc.Questions) != 1 || doc.Questions[0].State != goal.QuestionAnswered {
				t.Fatalf("answered question is not kept for 30 days: %#v", doc.Questions)
			}
			// More records, then a review: records page by seq, digests by to_seq.
			for i := 0; i < 5; i++ {
				c, _, err := goal.ApplyUpdate(doc, goal.UpdateContext{Operation: goal.OperationUpdate, Trigger: goal.TriggerSchedule}, goal.Update{Record: &goal.RecordDraft{Outcome: goal.OutcomeUnchanged, Headline: "无变化"}}, now)
				if err != nil {
					t.Fatal(err)
				}
				if doc, err = repo.ApplyGoalChange(ctx, "owner-v4", c); err != nil {
					t.Fatal(err)
				}
			}
			if doc.Unreviewed != 6 {
				t.Fatalf("unreviewed = %d", doc.Unreviewed)
			}
			review, _, err := goal.ApplyUpdate(doc, goal.UpdateContext{Operation: goal.OperationReview, Trigger: goal.TriggerReview},
				goal.Update{Digest: &goal.DigestDraft{PeriodFrom: "11/25", PeriodTo: "12/1", Summary: "周三总是没跑", Patterns: []string{"周三没跑"}, Body: "正文"},
					DecisionsAdd: []goal.DecisionDraft{{Text: "要不要把周三换成周四？", Proposal: &goal.Proposal{Requirements: &goal.RequirementsPatch{Cadence: &goal.Cadence{Kind: goal.CadenceWeekdays, Weekdays: []int{1, 4, 5}, Time: "21:00"}}}}}}, now)
			if err != nil {
				t.Fatal(err)
			}
			if doc, err = repo.ApplyGoalChange(ctx, "owner-v4", review); err != nil {
				t.Fatal(err)
			}
			dg, ok := doc.LatestDigest()
			if !ok || dg.ToSeq != 6 || dg.FromSeq != 1 || doc.Goal.LastReviewSeq != 6 || doc.Unreviewed != 0 || len(dg.Patterns) != 1 || doc.Records[0].Outcome != goal.OutcomeDigest {
				t.Fatalf("after review digest %#v goal seq %d unreviewed %d", dg, doc.Goal.LastReviewSeq, doc.Unreviewed)
			}
			decisions := doc.OpenQuestions(goal.QuestionDecide)
			if len(decisions) != 1 || decisions[0].Proposal == nil || decisions[0].Proposal.Requirements == nil || decisions[0].Proposal.Requirements.Cadence == nil {
				t.Fatalf("proposal not stored: %#v", decisions)
			}
			page, err := repo.ListGoalRecords(ctx, "owner-v4", g.ID, 0, 3)
			if err != nil || len(page) != 3 || page[0].Seq != 7 || page[2].Seq != 5 {
				t.Fatalf("first page %#v %v", page, err)
			}
			page, err = repo.ListGoalRecords(ctx, "owner-v4", g.ID, page[2].Seq, 3)
			if err != nil || len(page) != 3 || page[0].Seq != 4 || page[2].Seq != 2 {
				t.Fatalf("second page %#v %v", page, err)
			}
			page, _ = repo.ListGoalRecords(ctx, "owner-v4", g.ID, 2, 3)
			if len(page) != 1 || page[0].Seq != 1 {
				t.Fatalf("last page %#v", page)
			}
			digests, err := repo.ListGoalDigests(ctx, "owner-v4", g.ID, 0, 5)
			if err != nil || len(digests) != 1 || digests[0].ID != dg.ID {
				t.Fatalf("digests %#v %v", digests, err)
			}
			if digests, _ = repo.ListGoalDigests(ctx, "owner-v4", g.ID, dg.ToSeq, 5); len(digests) != 0 {
				t.Fatalf("digests before the first %#v", digests)
			}
			// Agreeing to the proposal writes it without the model.
			c, stale, _, err := goal.AnswerProposal(doc, decisions[0].ID, "同意", "", now)
			if err != nil || stale {
				t.Fatal(err, stale)
			}
			if doc, err = repo.ApplyGoalChange(ctx, "owner-v4", c); err != nil {
				t.Fatal(err)
			}
			if doc.NeedsInput() || !doc.Goal.Cadence.Same(goal.Cadence{Kind: goal.CadenceWeekdays, Weekdays: []int{1, 4, 5}, Time: "21:00"}) {
				t.Fatalf("after agree %#v", doc.Goal.Cadence)
			}
			// Removing the item hides it.
			edit, _, err := goal.ApplyUpdate(doc, goal.UpdateContext{Operation: goal.OperationEdit, Trigger: goal.TriggerEdit}, goal.Update{
				WatchItems: []goal.WatchItemOp{{ID: items[0].ID, Op: goal.WatchRemove}}, Record: &goal.RecordDraft{Outcome: goal.OutcomeAdjusted, Headline: "不再问跑步"}}, now)
			if err != nil {
				t.Fatal(err)
			}
			if doc, err = repo.ApplyGoalChange(ctx, "owner-v4", edit); err != nil || len(doc.LiveWatchItems()) != 0 {
				t.Fatalf("after remove %#v %v", doc.WatchItems, err)
			}
		})
	}
}

func TestGoalRepositoryPurgesExpiredGoals(t *testing.T) {
	for name, repo := range goalRepositoryCases(t) {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			now := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
			create := func(request string) goal.Doc {
				g, err := goal.NewGoal(goal.NewGoalInput{OwnerID: "owner-p", Kind: goal.KindTrack, Category: goal.CategoryFinance, Request: request}, now)
				if err != nil {
					t.Fatal(err)
				}
				doc, err := repo.ApplyGoalChange(ctx, "owner-p", goal.Change{Create: true, Goal: g})
				if err == nil {
					doc, err = repo.ApplyGoalChange(ctx, "owner-p", goal.LinkSession(doc, "s-"+g.ID, now))
				}
				if err != nil {
					t.Fatal(err)
				}
				change, _, err := goal.ApplyUpdate(doc, goal.UpdateContext{Operation: goal.OperationUpdate, Trigger: goal.TriggerSchedule},
					goal.Update{Status: &goal.Status{Headline: "h"}, Record: &goal.RecordDraft{Outcome: goal.OutcomeChanged, Headline: "r",
						Files: []goal.FileDraft{{Title: "f", MediaType: "text/csv", Content: "a,b\n"}}}}, now)
				if err != nil {
					t.Fatal(err)
				}
				_, note, _ := goal.PutNote(doc, "", "n", "", now)
				change.PutNotes = append(change.PutNotes, note)
				if doc, err = repo.ApplyGoalChange(ctx, "owner-p", change); err != nil {
					t.Fatal(err)
				}
				return doc
			}
			live, old := create("每天看大盘"), create("每天看汇率")
			if err := repo.PurgeGoal(ctx, "owner-p", live.Goal.ID); StoreErrorCodeOf(err) == "" {
				t.Fatal("a live goal was purged")
			}
			gone, _ := goal.Delete(old, true, now)
			if _, err := repo.ApplyGoalChange(ctx, "owner-p", gone); err != nil {
				t.Fatal(err)
			}
			if expired, err := repo.ListExpiredGoals(ctx, now, 10); err != nil || len(expired) != 0 {
				t.Fatalf("expired at deletion = %d, %v", len(expired), err)
			}
			expired, err := repo.ListExpiredGoals(ctx, now.Add(goal.DeletedRetention+time.Minute), 10)
			if err != nil || len(expired) != 1 {
				t.Fatalf("expired = %d, %v", len(expired), err)
			}
			e := expired[0]
			if e.Goal.ID != old.Goal.ID || !e.Goal.Flags.DeleteSessions || len(e.Sessions) != 1 || len(e.Objects) != 1 || len(e.Records) != 1 {
				t.Fatalf("expired doc = %#v", e)
			}
			if err := repo.PurgeGoal(ctx, "someone-else", old.Goal.ID); StoreErrorCodeOf(err) != StoreErrorNotFound {
				t.Fatalf("another owner's purge = %v", err)
			}
			if err := repo.PurgeGoal(ctx, "owner-p", old.Goal.ID); err != nil {
				t.Fatal(err)
			}
			if expired, _ := repo.ListExpiredGoals(ctx, now.Add(goal.DeletedRetention+time.Minute), 10); len(expired) != 0 {
				t.Fatalf("purged goal still listed: %#v", expired)
			}
			links, err := repo.ListGoalSessions(ctx, "owner-p")
			if err != nil || len(links) != 1 || links[0].GoalID != live.Goal.ID {
				t.Fatalf("sessions after purge = %#v, %v", links, err)
			}
			if doc, found, err := repo.GetGoal(ctx, "owner-p", live.Goal.ID, 5); err != nil || !found || len(doc.Records) != 1 || len(doc.Objects) != 1 {
				t.Fatalf("live goal after purge = %#v %v %v", doc, found, err)
			}
		})
	}
}

// A watch item's source spec (mail keywords, product and tracked listing) survives a
// round trip; nil stays nil.
func TestGoalRepositoryWatchSourceSpec(t *testing.T) {
	for name, repo := range goalRepositoryCases(t) {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			now := time.Now().UTC().Truncate(time.Second)
			g, err := goal.NewGoal(goal.NewGoalInput{OwnerID: "owner-spec", Category: goal.CategoryLife, Request: "盯着鼠标价格和面试邮件"}, now)
			if err != nil {
				t.Fatal(err)
			}
			doc, err := repo.ApplyGoalChange(ctx, "owner-spec", goal.Change{Create: true, Goal: g})
			if err != nil {
				t.Fatal(err)
			}
			setup, _, err := goal.ApplyUpdate(doc, goal.UpdateContext{Operation: goal.OperationCreate, Trigger: goal.TriggerSetup}, goal.Update{WatchItems: []goal.WatchItemOp{
				{Op: goal.WatchUpsert, Name: "面试", Need: "面试通知", Source: goal.SourceExternal, Spec: &goal.SourceSpec{Channel: goal.ChannelMail, Keywords: []string{"Acme"}}},
				{Op: goal.WatchUpsert, Name: "鼠标", Need: "罗技 G304 价格", Source: goal.SourceExternal, Spec: &goal.SourceSpec{Channel: goal.ChannelShopping, Product: &goal.ProductQuery{Brand: "罗技", Model: "G304"}}},
				{Op: goal.WatchUpsert, Name: "新闻", Need: "新闻", Source: goal.SourceExternal},
			}}, now)
			if err != nil {
				t.Fatal(err)
			}
			if doc, err = repo.ApplyGoalChange(ctx, "owner-spec", setup); err != nil {
				t.Fatal(err)
			}
			items := doc.LiveWatchItems()
			shop := items[1]
			specs := map[string]goal.SourceSpec{shop.ID: {Channel: goal.ChannelShopping, Product: shop.SourceSpec.Product, Tracked: map[string]string{goal.PlatformJD: "7571300"}}}
			change, ok := goal.SetSourceSpecs(doc, specs, now)
			if !ok {
				t.Fatal("spec change empty")
			}
			if _, err = repo.ApplyGoalChange(ctx, "owner-spec", change); err != nil {
				t.Fatal(err)
			}
			doc, _, err = repo.GetGoal(ctx, "owner-spec", doc.Goal.ID, 10)
			if err != nil {
				t.Fatal(err)
			}
			items = doc.LiveWatchItems()
			if len(items) != 3 || items[0].SourceSpec == nil || items[0].SourceSpec.Keywords[0] != "Acme" ||
				items[1].SourceSpec == nil || items[1].SourceSpec.Product.Model != "G304" || items[1].SourceSpec.Tracked[goal.PlatformJD] != "7571300" ||
				items[2].SourceSpec != nil {
				t.Fatalf("items = %#v", items)
			}
		})
	}
}
