package store

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
)

const defaultRecoveryProbeInterval = 30 * time.Second

type RuntimeOptions struct {
	Backend          BackendKind
	Timeouts         OperationTimeouts
	PostgresDSN      string
	RecoveryInterval time.Duration
}

// Repositories is every repository one backend implements. A new
// repository changes this interface and the Memory and Postgres stores.
type Repositories interface {
	MedicineRepository
	EmailRepository
	EmailPresentationRepository
	ISCPOnboardingRepository
	OwnerRepository
	ClientRepository
	CredentialRepository
	ConnectorRepository
	SessionRepository
	ConversationRepository
	RunRepository
	DocumentRepository
	ApprovalRepository
	AuditRepository
	EvaluationRepository
	ArtifactMetadataRepository
	BrowserStateRepository
	MemoryRepository
	ScheduleRepository
	PassiveNotificationRepository
	DeliveryRecordRepository
	ExternalChatRepository
	MCPRepository
	ConversationSyncRepository
	EmailSendLedgerRepository
	GoalRepository
	LedgerRetentionRepository
}

var (
	_ Repositories = (*MemoryStore)(nil)
	_ Repositories = (*PostgresStore)(nil)
)

type Runtime struct {
	repositories   Repositories
	supervisor     *Supervisor
	probe          func(context.Context) error
	probeTimeout   time.Duration
	recoveryEvery  time.Duration
	closeBackend   func() error
	probeGate      chan struct{}
	recoveryMu     sync.Mutex
	recoveryCancel context.CancelFunc
	recoveryDone   chan struct{}
	closing        bool
	closeOnce      sync.Once
	closeErr       error
}

func NewRuntime(ctx context.Context, opts RuntimeOptions) (*Runtime, error) {
	backend := opts.Backend
	if backend == "" {
		backend = BackendPostgres
	}
	supervisor := newSupervisor(backend, nil)
	timeouts := normalizeOperationTimeouts(opts.Timeouts)
	timeouts.supervisor = supervisor
	recoveryEvery := opts.RecoveryInterval
	if recoveryEvery <= 0 {
		recoveryEvery = defaultRecoveryProbeInterval
	}
	runtime := &Runtime{
		supervisor: supervisor, probeTimeout: timeouts.Transaction,
		recoveryEvery: recoveryEvery, probeGate: make(chan struct{}, 1),
	}
	runtime.probeGate <- struct{}{}

	switch backend {
	case BackendMemory:
		memory := NewMemoryStoreWithOptions(timeouts)
		runtime.repositories = memory
		runtime.probe = func(context.Context) error { return probeMemoryStore(memory) }
		runtime.closeBackend = func() error { return nil }
	case BackendPostgres:
		postgres, err := NewPostgresStoreWithOptions(ctx, opts.PostgresDSN, timeouts)
		if err != nil {
			return nil, err
		}
		runtime.repositories = postgres
		runtime.probe = func(ctx context.Context) error { return probePostgresStore(ctx, postgres) }
		runtime.closeBackend = func() error {
			postgres.Close()
			return nil
		}
	case BackendFile:
		return nil, errors.New("the file state backend was removed; set state.backend to postgres (or memory for tests)")
	default:
		return nil, fmt.Errorf("unsupported state backend %q", backend)
	}

	if err := runtime.Probe(ctx); err != nil {
		_ = runtime.closeBackend()
		return nil, fmt.Errorf("probe %s store: %w", backend, err)
	}
	return runtime, nil
}

func (r *Runtime) ISCPOnboardingRepository() ISCPOnboardingRepository {
	return r.repositories
}
func (r *Runtime) OwnerRepository() OwnerRepository               { return r.repositories }
func (r *Runtime) ClientRepository() ClientRepository             { return r.repositories }
func (r *Runtime) CredentialRepository() CredentialRepository     { return r.repositories }
func (r *Runtime) ConnectorRepository() ConnectorRepository       { return r.repositories }
func (r *Runtime) SessionRepository() SessionRepository           { return r.repositories }
func (r *Runtime) ConversationRepository() ConversationRepository { return r.repositories }

// ConversationSyncRepository serves link-layer conversation sync.
func (r *Runtime) ConversationSyncRepository() ConversationSyncRepository {
	return r.repositories
}
func (r *Runtime) RunRepository() RunRepository               { return r.repositories }
func (r *Runtime) DocumentRepository() DocumentRepository     { return r.repositories }
func (r *Runtime) ApprovalRepository() ApprovalRepository     { return r.repositories }
func (r *Runtime) AuditRepository() AuditRepository           { return r.repositories }
func (r *Runtime) EvaluationRepository() EvaluationRepository { return r.repositories }
func (r *Runtime) ArtifactMetadataRepository() ArtifactMetadataRepository {
	return r.repositories
}
func (r *Runtime) BrowserStateRepository() BrowserStateRepository { return r.repositories }
func (r *Runtime) MemoryRepository() MemoryRepository             { return r.repositories }
func (r *Runtime) ScheduleRepository() ScheduleRepository         { return r.repositories }
func (r *Runtime) PassiveNotificationRepository() PassiveNotificationRepository {
	return r.repositories
}
func (r *Runtime) DeliveryRecordRepository() DeliveryRecordRepository {
	return r.repositories
}
func (r *Runtime) ExternalChatRepository() ExternalChatRepository { return r.repositories }
func (r *Runtime) MCPRepository() MCPRepository                   { return r.repositories }

func (r *Runtime) Status() RuntimeStatus { return r.supervisor.Status() }

func (r *Runtime) Metrics() []OperationMetric { return r.supervisor.Metrics() }

func (r *Runtime) Probe(ctx context.Context) error {
	probeCtx, cancel := boundedContext(ctx, r.probeTimeout)
	defer cancel()
	if err := r.acquireProbe(probeCtx); err != nil {
		return err
	}
	defer r.releaseProbe()
	if status := r.supervisor.Status(); status.State == RuntimeStateClosing || status.State == RuntimeStateClosed {
		return ErrRuntimeClosing
	}
	err := r.probe(probeCtx)
	r.supervisor.recordProbe(err)
	return err
}

func (r *Runtime) StartRecovery(ctx context.Context) {
	r.recoveryMu.Lock()
	if r.closing || r.recoveryCancel != nil {
		r.recoveryMu.Unlock()
		return
	}
	recoveryCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	r.recoveryCancel = cancel
	r.recoveryDone = done
	r.recoveryMu.Unlock()
	go r.runRecovery(recoveryCtx, done)
}

func (r *Runtime) runRecovery(ctx context.Context, done chan struct{}) {
	defer close(done)
	ticker := time.NewTicker(r.recoveryEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if !r.Status().Ready {
				_ = r.Probe(ctx)
			}
		}
	}
}

func (r *Runtime) Close(ctx context.Context) error {
	r.closeOnce.Do(func() {
		closeCtx, cancel := boundedContext(ctx, r.probeTimeout)
		defer cancel()
		r.supervisor.startClose()
		r.recoveryMu.Lock()
		r.closing = true
		r.recoveryMu.Unlock()
		r.stopRecovery(closeCtx)
		probeErr := r.acquireProbe(closeCtx)
		waitErr := r.supervisor.wait(closeCtx)
		closeErr := r.closeBackend()
		if probeErr == nil {
			r.releaseProbe()
		}
		r.closeErr = errors.Join(probeErr, waitErr, closeErr)
		r.supervisor.finishClose()
	})
	return r.closeErr
}

func (r *Runtime) acquireProbe(ctx context.Context) error {
	select {
	case <-r.probeGate:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (r *Runtime) releaseProbe() {
	r.probeGate <- struct{}{}
}

func (r *Runtime) stopRecovery(ctx context.Context) {
	r.recoveryMu.Lock()
	cancel := r.recoveryCancel
	done := r.recoveryDone
	r.recoveryMu.Unlock()
	if cancel == nil {
		return
	}
	cancel()
	select {
	case <-done:
	case <-ctx.Done():
	}
}

func boundedContext(parent context.Context, timeout time.Duration) (context.Context, context.CancelFunc) {
	if deadline, exists := parent.Deadline(); exists && time.Until(deadline) <= timeout {
		return context.WithCancel(parent)
	}
	return context.WithTimeout(parent, timeout)
}

func (r *Runtime) EmailRepository() EmailRepository { return r.repositories }

// GoalRepository persists 目标 documents.
func (r *Runtime) GoalRepository() GoalRepository { return r.repositories }

func (r *Runtime) EmailSendLedgerRepository() EmailSendLedgerRepository {
	return r.repositories
}

// LedgerRetentionRepository ages out ledger rows past their retention window.
func (r *Runtime) LedgerRetentionRepository() LedgerRetentionRepository {
	return r.repositories
}

func (r *Runtime) EmailPresentationRepository() EmailPresentationRepository {
	return r.repositories
}

func (r *Runtime) MedicineRepository() MedicineRepository { return r.repositories }
