package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// The PostgreSQL session and transaction seam every repository uses. It
// was introduced with the ISCP onboarding repository (S2), which keeps the
// "onboarding" in its names; that repository was removed with local ISCP
// pairing (D7).

type onboardingPostgresRow interface {
	Scan(...any) error
}

type onboardingPostgresRows interface {
	Next() bool
	Scan(...any) error
	Err() error
	Close()
}

type onboardingPostgresTx interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
	QueryRow(context.Context, string, ...any) onboardingPostgresRow
	Query(context.Context, string, ...any) (onboardingPostgresRows, error)
	Commit(context.Context) error
	Rollback(context.Context) error
}

type onboardingPostgresSession interface {
	Begin(context.Context, pgx.TxOptions) (onboardingPostgresTx, error)
	Release()
	Terminate(context.Context) error
}

type onboardingPostgresOps interface {
	Acquire(context.Context) (onboardingPostgresSession, error)
}

type pgxOnboardingPostgresOps struct {
	pool *pgxpool.Pool
}

func (o pgxOnboardingPostgresOps) Acquire(ctx context.Context) (onboardingPostgresSession, error) {
	connection, err := o.pool.Acquire(ctx)
	if err != nil {
		return nil, err
	}
	return &pgxOnboardingPostgresSession{connection: connection}, nil
}

type pgxOnboardingPostgresSession struct {
	connection *pgxpool.Conn
}

func (s *pgxOnboardingPostgresSession) Begin(ctx context.Context, options pgx.TxOptions) (onboardingPostgresTx, error) {
	transaction, err := s.connection.BeginTx(ctx, options)
	if err != nil {
		return nil, err
	}
	return pgxOnboardingPostgresTx{transaction: transaction}, nil
}

func (s *pgxOnboardingPostgresSession) Release() {
	if s.connection != nil {
		s.connection.Release()
		s.connection = nil
	}
}

func (s *pgxOnboardingPostgresSession) Terminate(ctx context.Context) error {
	if s.connection == nil {
		return nil
	}
	raw := s.connection.Hijack()
	s.connection = nil
	closeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	return raw.PgConn().Close(closeCtx)
}

type pgxOnboardingPostgresTx struct {
	transaction pgx.Tx
}

func (t pgxOnboardingPostgresTx) Exec(ctx context.Context, sql string, arguments ...any) (pgconn.CommandTag, error) {
	return t.transaction.Exec(ctx, sql, arguments...)
}

func (t pgxOnboardingPostgresTx) QueryRow(ctx context.Context, sql string, arguments ...any) onboardingPostgresRow {
	return t.transaction.QueryRow(ctx, sql, arguments...)
}

func (t pgxOnboardingPostgresTx) Query(ctx context.Context, sql string, arguments ...any) (onboardingPostgresRows, error) {
	return t.transaction.Query(ctx, sql, arguments...)
}

func (t pgxOnboardingPostgresTx) Commit(ctx context.Context) error {
	return t.transaction.Commit(ctx)
}

func (t pgxOnboardingPostgresTx) Rollback(ctx context.Context) error {
	return t.transaction.Rollback(ctx)
}

func classifyPostgresPreTransaction(operation StoreOperation, ctx context.Context, cause error) error {
	if errors.Is(cause, context.Canceled) || errors.Is(ctx.Err(), context.Canceled) ||
		errors.Is(cause, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return contextStoreError(operation, ctx, cause)
	}
	return storeError(ctx, operation, StoreErrorUnavailable, cause)
}

func classifyPostgresReadError(operation StoreOperation, ctx context.Context, cause error) error {
	if errors.Is(cause, context.Canceled) || errors.Is(ctx.Err(), context.Canceled) ||
		errors.Is(cause, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return contextStoreError(operation, ctx, cause)
	}
	return storeError(ctx, operation, StoreErrorUnavailable, cause)
}

func rollbackPostgresOnboardingRead(
	ctx context.Context,
	session onboardingPostgresSession,
	transaction onboardingPostgresTx,
	release *bool,
	cause error,
) error {
	if rollbackErr := transaction.Rollback(ctx); rollbackErr != nil && !errors.Is(rollbackErr, pgx.ErrTxClosed) {
		*release = false
		return errors.Join(cause, rollbackErr, session.Terminate(ctx))
	}
	return cause
}
