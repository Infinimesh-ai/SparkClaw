package store

import (
	"context"
	"errors"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// evalRunStatements is what evaluation records need from a pool or a
// transaction.
type evalRunStatements interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
	QueryRow(context.Context, string, ...any) onboardingPostgresRow
	Query(context.Context, string, ...any) (onboardingPostgresRows, error)
}

// postgresEvalRunRecords is evalRunRecords over eval_runs. Errors are returned
// raw; the PostgresStore methods classify them.
type postgresEvalRunRecords struct {
	ctx context.Context
	db  evalRunStatements
}

func (p postgresEvalRunRecords) getEvalRun(id string) (app.EvalRun, bool, error) {
	run, err := scanEvalRun(p.db.QueryRow(p.ctx, `
		SELECT id, profile, status, summary, cases, failure_archives, started_at, completed_at
		FROM eval_runs
		WHERE id = $1
	`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return app.EvalRun{}, false, nil
	}
	if err != nil {
		return app.EvalRun{}, false, err
	}
	return run, true, nil
}

func (p postgresEvalRunRecords) listEvalRuns() ([]app.EvalRun, error) {
	rows, err := p.db.Query(p.ctx, `
		SELECT id, profile, status, summary, cases, failure_archives, started_at, completed_at
		FROM eval_runs
		ORDER BY started_at DESC, id ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	runs := []app.EvalRun{}
	for rows.Next() {
		run, err := scanEvalRun(rows)
		if err != nil {
			return nil, err
		}
		runs = append(runs, run)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return runs, nil
}

func (p postgresEvalRunRecords) putEvalRun(run app.EvalRun) error {
	_, err := p.db.Exec(p.ctx, `
		INSERT INTO eval_runs (id, profile, status, summary, cases, failure_archives, started_at, completed_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		ON CONFLICT (id) DO UPDATE SET
			profile = EXCLUDED.profile,
			status = EXCLUDED.status,
			summary = EXCLUDED.summary,
			cases = EXCLUDED.cases,
			failure_archives = EXCLUDED.failure_archives,
			started_at = EXCLUDED.started_at,
			completed_at = EXCLUDED.completed_at
	`, run.ID, run.Profile, run.Status, run.Summary, mustJSON(run.Cases), mustJSON(run.FailureArchives), run.StartedAt, run.CompletedAt)
	return err
}

func (p postgresEvalRunRecords) appendEvalLifecycle(lifecycle evalLifecycle) error {
	at := postgresTime(time.Now().UTC())
	if _, err := p.db.Exec(p.ctx, `
		INSERT INTO audit_events (id, happened_at, type, session_id, run_id, actor, summary, fields)
		VALUES ($1, $2, $3, NULL, NULL, 'evaluator', $4, $5)
	`, app.NewID("audit"), at, lifecycle.Type, lifecycle.Summary, optionalJSON(lifecycle.AuditFields)); err != nil {
		return err
	}
	_, err := p.db.Exec(p.ctx, `
		INSERT INTO events (id, happened_at, type, session_id, run_id, payload)
		VALUES ($1, $2, $3, NULL, $4, $5)
	`, app.NewID("evt"), at, lifecycle.Type, lifecycle.Run.ID, mustJSON(lifecycle.Run))
	return err
}

func (s *PostgresStore) SaveEvalRun(ctx context.Context, run app.EvalRun) (app.EvalRun, error) {
	ctx, cancel := operationContext(ctx, OperationEvaluationSave, s.operationTimeouts)
	defer cancel()
	if err := operationContextError(OperationEvaluationSave, ctx); err != nil {
		return app.EvalRun{}, err
	}
	now := time.Now().UTC()
	session, transaction, release, err := beginPostgresTransaction(ctx, OperationEvaluationSave, s.evaluationPostgres)
	if err != nil {
		return app.EvalRun{}, err
	}
	defer releasePostgresSession(session, release)
	saved, err := saveEvalRun(postgresEvalRunRecords{ctx: ctx, db: transaction}, run, now)
	if err != nil {
		return app.EvalRun{}, finishEvaluationPostgresStatement(ctx, session, transaction, release, err)
	}
	if err := transaction.Commit(ctx); err != nil {
		*release = false
		return saved, storeError(ctx, OperationEvaluationSave, StoreErrorUnknownOutcome, errors.Join(err, session.Terminate(ctx)))
	}
	return saved, nil
}

func (s *PostgresStore) GetEvalRun(ctx context.Context, id string) (app.EvalRun, bool, error) {
	ctx, cancel := operationContext(ctx, OperationEvaluationGet, s.operationTimeouts)
	defer cancel()
	if err := operationContextError(OperationEvaluationGet, ctx); err != nil {
		return app.EvalRun{}, false, err
	}
	run, found, err := getEvalRun(postgresEvalRunRecords{ctx: ctx, db: s.evaluationPostgres}, id)
	if err != nil {
		return app.EvalRun{}, false, classifyEvaluationPostgresError(OperationEvaluationGet, ctx, err)
	}
	return run, found, nil
}

func (s *PostgresStore) ListEvalRuns(ctx context.Context) ([]app.EvalRun, error) {
	ctx, cancel := operationContext(ctx, OperationEvaluationList, s.operationTimeouts)
	defer cancel()
	if err := operationContextError(OperationEvaluationList, ctx); err != nil {
		return nil, err
	}
	runs, err := listEvalRuns(postgresEvalRunRecords{ctx: ctx, db: s.evaluationPostgres})
	if err != nil {
		return nil, classifyEvaluationPostgresError(OperationEvaluationList, ctx, err)
	}
	return runs, nil
}

func finishEvaluationPostgresStatement(ctx context.Context, session onboardingPostgresSession, transaction onboardingPostgresTx, release *bool, cause error) error {
	cause = rollbackPostgresTransaction(ctx, session, transaction, release, cause)
	return classifyEvaluationPostgresError(OperationEvaluationSave, ctx, cause)
}

func classifyEvaluationPostgresError(operation StoreOperation, ctx context.Context, cause error) error {
	if errors.Is(cause, errEvalRunJSONDecode) {
		return storeError(ctx, operation, StoreErrorCorrupt, cause)
	}
	return classifyPostgresReadError(operation, ctx, cause)
}
