package store

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Test doubles for the PostgreSQL session and transaction seam in
// postgres_tx.go.

type safePostgresRetryError struct{ error }

func (safePostgresRetryError) SafeToRetry() bool { return true }

type fakeOnboardingPostgresSession struct {
	transaction  *fakeOnboardingPostgresTx
	beginErr     error
	options      []pgx.TxOptions
	releases     int
	terminates   int
	terminateErr error
}

func (s *fakeOnboardingPostgresSession) Begin(_ context.Context, options pgx.TxOptions) (onboardingPostgresTx, error) {
	s.options = append(s.options, options)
	if s.beginErr != nil {
		return nil, s.beginErr
	}
	return s.transaction, nil
}

func (s *fakeOnboardingPostgresSession) Release() { s.releases++ }

func (s *fakeOnboardingPostgresSession) Terminate(context.Context) error {
	s.terminates++
	return s.terminateErr
}

type fakeOnboardingPostgresTx struct {
	execErrors         []error
	execSQL            []string
	row                onboardingPostgresRow
	rowSQL             []string
	rows               onboardingPostgresRows
	queryErr           error
	querySQL           []string
	commitErr          error
	rollbackErr        error
	commits            int
	rollbacks          int
	rollbackRowsClosed bool
	execHook           func()
}

func (t *fakeOnboardingPostgresTx) Exec(_ context.Context, sql string, _ ...any) (pgconn.CommandTag, error) {
	t.execSQL = append(t.execSQL, sql)
	if t.execHook != nil {
		hook := t.execHook
		t.execHook = nil
		hook()
	}
	index := len(t.execSQL) - 1
	if index < len(t.execErrors) {
		return pgconn.CommandTag{}, t.execErrors[index]
	}
	return pgconn.CommandTag{}, nil
}

func (t *fakeOnboardingPostgresTx) QueryRow(_ context.Context, sql string, _ ...any) onboardingPostgresRow {
	t.rowSQL = append(t.rowSQL, sql)
	return t.row
}

func (t *fakeOnboardingPostgresTx) Query(_ context.Context, sql string, _ ...any) (onboardingPostgresRows, error) {
	t.querySQL = append(t.querySQL, sql)
	return t.rows, t.queryErr
}

func (t *fakeOnboardingPostgresTx) Commit(context.Context) error {
	t.commits++
	return t.commitErr
}

func (t *fakeOnboardingPostgresTx) Rollback(context.Context) error {
	t.rollbacks++
	if rows, ok := t.rows.(*fakeOnboardingPostgresRows); ok {
		t.rollbackRowsClosed = rows.closed
	}
	return t.rollbackErr
}

type fakeOnboardingPostgresRow struct {
	raw []byte
	err error
}

func (r fakeOnboardingPostgresRow) Scan(destinations ...any) error {
	if r.err != nil {
		return r.err
	}
	*(destinations[0].(*[]byte)) = append([]byte(nil), r.raw...)
	return nil
}

type fakeOnboardingPostgresRows struct {
	values  []fakeOnboardingPostgresListRow
	index   int
	scanErr error
	err     error
	closed  bool
}

type fakeOnboardingPostgresListRow struct {
	id      string
	ownerID string
	raw     []byte
}

func (r *fakeOnboardingPostgresRows) Next() bool { return r.index < len(r.values) }

func (r *fakeOnboardingPostgresRows) Scan(destinations ...any) error {
	if r.scanErr != nil {
		return r.scanErr
	}
	row := r.values[r.index]
	*(destinations[0].(*string)) = row.id
	*(destinations[1].(*string)) = row.ownerID
	*(destinations[2].(*[]byte)) = append([]byte(nil), row.raw...)
	r.index++
	return nil
}

func (r *fakeOnboardingPostgresRows) Err() error { return r.err }
func (r *fakeOnboardingPostgresRows) Close()     { r.closed = true }
