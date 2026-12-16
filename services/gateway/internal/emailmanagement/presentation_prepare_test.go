package emailmanagement

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
)

type preparePresentationRepo struct {
	*store.MemoryStore
	mails    map[string]app.EmailMail
	targets  map[string]string
	language string
	ensured  []store.EmailPresentationQuery
	listed   int
}

func (r *preparePresentationRepo) GetEmailMail(_ context.Context, _, id string) (app.EmailMail, bool, error) {
	m, ok := r.mails[id]
	return m, ok, nil
}
func (r *preparePresentationRepo) GetEmailAnalysisTarget(_ context.Context, _, kind, id string) (app.EmailAnalysisTarget, bool, error) {
	state, ok := r.targets[kind+":"+id]
	return app.EmailAnalysisTarget{Kind: kind, TargetID: id, State: state}, ok, nil
}
func (r *preparePresentationRepo) GetOwnerProfileByID(context.Context, string) (app.OwnerProfile, bool, error) {
	return app.OwnerProfile{ID: "owner", Preferences: map[string]string{app.OwnerPreferenceLanguage: r.language}}, true, nil
}
func (r *preparePresentationRepo) EnsureEmailPresentations(_ context.Context, c store.EmailPresentationCommand) ([]app.EmailLocalizedPresentation, error) {
	r.ensured = append(r.ensured, c.Query)
	return nil, nil
}
func (r *preparePresentationRepo) ListEmailMails(context.Context, store.EmailQuery) (store.EmailMailPage, error) {
	r.listed++
	page := store.EmailMailPage{}
	for _, m := range r.mails {
		page.Items = append(page.Items, m)
	}
	return page, nil
}

func newPrepareService(repo *preparePresentationRepo, now time.Time) *Service {
	return &Service{repository: repo, wake: make(chan struct{}, 1), now: func() time.Time { return now }}
}

func classified(id string) app.EmailMail {
	return app.EmailMail{ID: id, RepresentationID: "repr-" + id, Classification: &app.EmailClassification{Category: "notification", NotificationSubtype: "general", Source: "model"}}
}

func TestPresentationPreparedOnlyAfterAnalysisSettles(t *testing.T) {
	repo := &preparePresentationRepo{MemoryStore: store.NewMemoryStore(), language: "zh", mails: map[string]app.EmailMail{
		"settled":     classified("settled"),
		"assigning":   classified("assigning"),
		"no-body":     {ID: "no-body", Classification: &app.EmailClassification{Category: "notification"}},
		"pattern":     classified("pattern"),
		"unclassfied": {ID: "unclassfied", RepresentationID: "r"},
	}, targets: map[string]string{
		"classification:settled": app.EmailSummaryCurrent, "assignment:settled": app.EmailSummaryCurrent,
		"classification:assigning": app.EmailSummaryCurrent, "assignment:assigning": app.EmailSummaryPending,
		"classification:no-body": app.EmailSummaryCurrent,
		// Pattern verification skips assignment by marking that target current.
		"classification:pattern": app.EmailSummaryCurrent, "assignment:pattern": app.EmailSummaryCurrent,
	}}
	s := newPrepareService(repo, time.Now())
	for _, id := range []string{"settled", "assigning", "no-body", "pattern", "unclassfied"} {
		s.afterAnalysis(t.Context(), app.EmailJob{ID: "j-" + id, OwnerID: "owner", Kind: app.EmailJobAssignment, TargetID: id})
	}
	var got []string
	for _, q := range repo.ensured {
		if q.Language != "zh" || q.TargetKind != "mail" || q.OwnerID != "owner" {
			t.Fatalf("unexpected ensure query %+v", q)
		}
		got = append(got, q.TargetIDs...)
	}
	slices.Sort(got)
	if !slices.Equal(got, []string{"pattern", "settled"}) {
		t.Fatalf("prepared %v, want only settled mail", got)
	}
	// Other job kinds (summaries, discovery) never prepare presentations.
	repo.ensured = nil
	s.afterAnalysis(t.Context(), app.EmailJob{OwnerID: "owner", Kind: app.EmailJobMessageSummary, TargetID: "settled"})
	if len(repo.ensured) != 0 {
		t.Fatal("message summary completion prepared a presentation")
	}
}

func TestPresentationPreparedInOwnerLanguageAndSweptPeriodically(t *testing.T) {
	repo := &preparePresentationRepo{MemoryStore: store.NewMemoryStore(), language: "en", mails: map[string]app.EmailMail{"a": classified("a")}, targets: map[string]string{"classification:a": app.EmailSummaryCurrent}}
	now := time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)
	s := newPrepareService(repo, now)
	if err := s.sweepPresentations(t.Context(), "owner"); err != nil {
		t.Fatal(err)
	}
	if err := s.sweepPresentations(t.Context(), "owner"); err != nil {
		t.Fatal(err)
	}
	if repo.listed != 1 || len(repo.ensured) != 1 || repo.ensured[0].Language != "en" {
		t.Fatalf("sweep listed=%d ensured=%+v", repo.listed, repo.ensured)
	}
	s.now = func() time.Time { return now.Add(presentationSweepInterval) }
	if err := s.sweepPresentations(t.Context(), "owner"); err != nil {
		t.Fatal(err)
	}
	if repo.listed != 2 {
		t.Fatalf("sweep did not run after its interval: listed=%d", repo.listed)
	}
}
