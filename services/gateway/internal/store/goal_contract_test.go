package store

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/goal"
)

func goalRepositoryCases(t *testing.T) map[string]GoalRepository {
	t.Helper()
	file, err := NewFileStoreWithOptions(FileStoreOptions{Path: filepath.Join(t.TempDir(), "state.json")})
	if err != nil {
		t.Fatal(err)
	}
	cases := map[string]GoalRepository{"memory": NewMemoryStore(), "file": file}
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
				goal.Update{Status: &goal.Status{Headline: "大盘收跌"}, Record: &goal.RecordDraft{Outcome: goal.OutcomeChanged, Headline: "大盘收跌", Body: "正文"}, NotesAdd: []string{"只看信息"}}, now)
			if err != nil {
				t.Fatal(err)
			}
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
			records, err := repo.ListGoalRecords(ctx, "owner-a", g.ID, 10)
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

func TestGoalFileStorePersists(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	file, err := NewFileStoreWithOptions(FileStoreOptions{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	g, _ := goal.NewGoal(goal.NewGoalInput{OwnerID: "owner", Kind: goal.KindPlan, Category: goal.CategorySport, Request: "run 3 times a week"}, time.Now())
	if _, err := file.ApplyGoalChange(t.Context(), "owner", goal.Change{Create: true, Goal: g}); err != nil {
		t.Fatal(err)
	}
	reopened, err := NewFileStoreWithOptions(FileStoreOptions{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	doc, found, err := reopened.GetGoal(t.Context(), "owner", g.ID, 5)
	if err != nil || !found || doc.Goal.Title != g.Title || doc.Goal.Language != "en" {
		t.Fatalf("reopened = %#v %v %v", doc.Goal, found, err)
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
					goal.Update{Status: &goal.Status{Headline: "h"}, NotesAdd: []string{"n"}, Record: &goal.RecordDraft{Outcome: goal.OutcomeChanged, Headline: "r",
						Files: []goal.FileDraft{{Title: "f", MediaType: "text/csv", Content: "a,b\n"}}}}, now)
				if err != nil {
					t.Fatal(err)
				}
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
