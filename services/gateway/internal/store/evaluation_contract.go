package store

import (
	"errors"
	"slices"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

var errEvalRunJSONDecode = errors.New("decode evaluation run JSON")

func prepareEvalRun(run app.EvalRun, now time.Time) app.EvalRun {
	if run.ID == "" {
		run.ID = app.NewID("eval")
	}
	if run.StartedAt.IsZero() {
		run.StartedAt = now
	}
	run.StartedAt = postgresTime(run.StartedAt)
	if run.CompletedAt != nil {
		completedAt := postgresTime(*run.CompletedAt)
		run.CompletedAt = &completedAt
	}
	return cloneEvalRun(run)
}

func cloneEvalRun(run app.EvalRun) app.EvalRun {
	run.Cases = slices.Clone(run.Cases)
	run.FailureArchives = slices.Clone(run.FailureArchives)
	run.CompletedAt = cloneTimePointer(run.CompletedAt)
	return run
}

// evalRunRecords is the storage an evaluation command runs on. Memory and
// Postgres implement it; the rules of the evaluation domain live once in the
// functions below, as the mail engine does over emailRecords.
type evalRunRecords interface {
	getEvalRun(id string) (app.EvalRun, bool, error)
	// listEvalRuns returns every run, newest start first, then by ID.
	listEvalRuns() ([]app.EvalRun, error)
	// putEvalRun inserts the run or replaces the run with its ID.
	putEvalRun(app.EvalRun) error
	appendEvalLifecycle(evalLifecycle) error
}

// evalLifecycle is the audit event and the run event that one save records.
type evalLifecycle struct {
	Type        string
	Summary     string
	AuditFields map[string]any
	Run         app.EvalRun
}

func saveEvalRun(db evalRunRecords, run app.EvalRun, now time.Time) (app.EvalRun, error) {
	prepared := prepareEvalRun(run, now)
	if err := db.putEvalRun(prepared); err != nil {
		return app.EvalRun{}, err
	}
	if err := db.appendEvalLifecycle(evalLifecycle{
		Type:    "eval." + prepared.Status,
		Summary: prepared.Summary,
		AuditFields: map[string]any{
			"profile":          prepared.Profile,
			"id":               prepared.ID,
			"failure_archives": len(prepared.FailureArchives),
		},
		Run: prepared,
	}); err != nil {
		return app.EvalRun{}, err
	}
	return cloneEvalRun(prepared), nil
}

func getEvalRun(db evalRunRecords, id string) (app.EvalRun, bool, error) {
	run, found, err := db.getEvalRun(id)
	if err != nil || !found {
		return app.EvalRun{}, false, err
	}
	return cloneEvalRun(run), true, nil
}

func listEvalRuns(db evalRunRecords) ([]app.EvalRun, error) {
	runs, err := db.listEvalRuns()
	if err != nil {
		return nil, err
	}
	out := make([]app.EvalRun, 0, len(runs))
	for _, run := range runs {
		out = append(out, cloneEvalRun(run))
	}
	return out, nil
}
