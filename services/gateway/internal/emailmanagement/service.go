package emailmanagement

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/browsercontrol"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/emailautomation"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
)

type Repository interface {
	GetEmailProviderSetting(context.Context, string, string) (app.EmailProviderSetting, bool, error)
	store.EmailRepository
	store.EmailPresentationRepository
	store.OwnerRepository
	store.RunRepository
}

type Browser interface {
	AdmitIntake(context.Context, string, string) (app.EmailAdmissionBinding, error)
	DiscoverForOwner(context.Context, string, app.EmailReadRequest) (app.EmailDiscoveryResult, error)
}

type Options struct {
	// AnalysisInputBytes bounds one analysis or presentation request; it is a
	// share of the Fast input window. Zero keeps the default.
	AnalysisInputBytes     int
	ObserverTransport      browsercontrol.MailObserverTransport
	WorkspaceRoot          string
	ScanInterval           time.Duration
	LeaseDuration          time.Duration
	JobTimeout             time.Duration
	ModelWorkers           int
	QualifiedProviderModes map[string]string
	// A provider may use the quiet tier only after its notification adapter
	// passed protocol fixtures and live qualification on this runtime.
	QualifiedWakeProviders map[string]bool
	PushDirectFetch        PushDirectFetchOptions
	// AnalysisOff keeps mail away from every model, as the Gateway does: no summaries,
	// classification, assignment, presentations or reply polishing. Mail is
	// received and parsed as before.
	AnalysisOff bool
}

func (s *Service) verificationInterval(box app.EmailMailbox) time.Duration {
	base := s.opts.ScanInterval
	// Notifications carry a qualified provider's arrivals; the sweep remains
	// for coverage, and any degradation returns it to the normal cadence.
	if relaxed, _ := s.pushq.relaxedInterval(box.OwnerID, box); relaxed > 0 && box.WatchState == "watching" {
		return max(base, relaxed)
	}
	if !s.opts.QualifiedWakeProviders[box.Provider] || !box.WakeAdapterQualified || box.WatchState != "watching" {
		return base
	}
	if box.LastPeriodicOnlyDiscovery.IsZero() {
		return 5 * base
	}
	switch box.PeriodicEmptyStreak {
	case 0:
		return base
	case 1:
		return 2 * base
	case 2:
		return 4 * base
	default:
		return 5 * base
	}
}

// pollCommandKey names one schedule request. Command receipts replay, so a
// return to an interval used before needs a key of its own: while the relaxed
// sweep is configured, the push gate's transition epoch is part of the key.
func (s *Service) pollCommandKey(owner string, box app.EmailMailbox, interval time.Duration) string {
	key := fmt.Sprintf("poll-v1:%s:%d:%d", box.ID, box.BindingGeneration, interval)
	if s.opts.PushDirectFetch.Enabled && s.opts.PushDirectFetch.QualifiedPollInterval > 0 {
		_, epoch := s.pushq.relaxedInterval(owner, box)
		key = fmt.Sprintf("%s:q%d", key, epoch)
	}
	return key
}

func (s *Service) incrementalMode(provider string) string {
	mode := s.opts.QualifiedProviderModes[provider]
	if mode != app.EmailProviderModeChangeCursor && mode != app.EmailProviderModeTimeRange {
		return app.EmailProviderModeUnqualified
	}
	return mode
}

type Service struct {
	repository  Repository
	browser     Browser
	registry    emailautomation.Registry
	analyzer    Analyzer
	extractor   DocumentExtractor
	opts        Options
	mu          sync.Mutex
	cancel      context.CancelFunc
	done        chan struct{}
	wake        chan struct{}
	now         func() time.Time
	ownerTurn   atomic.Uint64
	browserJobs map[string]browserJobExecution
	push        pushCandidates
	pushq       *pushQualifications
	// Idle workers wait on workWake; signal closes it so a notification or new
	// plan reaches a worker immediately instead of after its idle sleep.
	wakeMu   sync.Mutex
	workWake chan struct{}
	// Last presentation sweep per owner, guarded by mu.
	presentationSwept map[string]time.Time
}

func New(repository Repository, browser Browser, registry emailautomation.Registry, analyzer Analyzer, extractor DocumentExtractor, opts Options) (*Service, error) {
	if repository == nil || browser == nil || opts.WorkspaceRoot == "" {
		return nil, errors.New("email management dependencies are required")
	}
	if opts.ScanInterval == 0 {
		opts.ScanInterval = time.Minute
	}
	if opts.LeaseDuration == 0 {
		opts.LeaseDuration = 3 * time.Minute
	}
	if opts.JobTimeout == 0 {
		opts.JobTimeout = 5 * time.Minute
	}
	if opts.ModelWorkers == 0 {
		opts.ModelWorkers = 2
	}
	if opts.ScanInterval < time.Second || opts.LeaseDuration < 3*time.Second || opts.JobTimeout < time.Second || opts.ModelWorkers < 1 || opts.ModelWorkers > 4 {
		return nil, errors.New("email management limits are invalid")
	}
	if opts.PushDirectFetch.Threshold == 0 {
		opts.PushDirectFetch.Threshold = 3
	}
	if opts.PushDirectFetch.Threshold < 1 || opts.PushDirectFetch.QualifiedPollInterval < 0 || opts.PushDirectFetch.QualifiedPollInterval > 5*time.Minute {
		return nil, errors.New("email push direct fetch limits are invalid")
	}
	if opts.AnalysisOff {
		analyzer = nil
	}
	return &Service{repository: repository, browser: browser, registry: registry, analyzer: analyzer, extractor: extractor, opts: opts, pushq: newPushQualifications(opts.WorkspaceRoot, opts.PushDirectFetch), wake: make(chan struct{}, 1), now: func() time.Time { return time.Now().UTC() }}, nil
}

func (s *Service) Start(parent context.Context) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cancel != nil {
		return
	}
	if err := s.cleanupAttachmentStages(); err != nil {
		slog.Warn("email attachment staging cleanup failed", "code", safeCode(err))
	}
	ctx, cancel := context.WithCancel(parent)
	s.cancel, s.done = cancel, make(chan struct{})
	go func() {
		defer close(s.done)
		var workers sync.WaitGroup
		if s.opts.ObserverTransport != nil {
			workers.Add(1)
			go func() { defer workers.Done(); s.observeMail(ctx) }()
		}
		// Verify committed originals once per service start, outside the polling
		// ticker. Power-loss recovery must not add file hashing to every poll.
		workers.Add(1)
		go func() {
			defer workers.Done()
			if err := s.reconcilePurgedSources(ctx); err != nil && ctx.Err() == nil {
				slog.Warn("email startup cleanup recovery failed", "code", safeCode(err))
			}
			if err := s.reconcileCommittedSources(ctx); err != nil && ctx.Err() == nil {
				slog.Warn("email startup source recovery failed", "code", safeCode(err))
			}
		}()
		start := func(kinds []string) { workers.Add(1); go func() { defer workers.Done(); s.worker(ctx, kinds) }() }
		// One slot per registered provider lets independent mailboxes receive
		// together. Store claims serialize all browser job kinds per mailbox;
		// provider admission also protects the shared account's browser effects.
		browserKinds := []string{app.EmailJobDiscover}
		for range s.registry.List() {
			start(browserKinds)
		}
		// Legacy source-recovery jobs must not scan historical indexes during
		// ordinary polling. Timeline journals own in-flight source recovery.
		start([]string{app.EmailJobParse})
		for i := 0; i < s.opts.ModelWorkers && !s.opts.AnalysisOff; i++ {
			start([]string{app.EmailJobMessageSummary, app.EmailJobClassification, app.EmailJobAssignment, app.EmailJobRelationshipCheck, app.EmailJobConversationSummary, app.EmailJobPresentation})
		}
		s.planLoop(ctx)
		workers.Wait()
	}()
}

func (s *Service) Close(ctx context.Context) error {
	s.mu.Lock()
	cancel, done := s.cancel, s.done
	s.mu.Unlock()
	if cancel == nil {
		return nil
	}
	cancel()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *Service) signal() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
	s.wakeWorkers()
}

func (s *Service) workSignal() <-chan struct{} {
	s.wakeMu.Lock()
	defer s.wakeMu.Unlock()
	if s.workWake == nil {
		s.workWake = make(chan struct{})
	}
	return s.workWake
}

func (s *Service) wakeWorkers() {
	s.wakeMu.Lock()
	defer s.wakeMu.Unlock()
	if s.workWake != nil {
		close(s.workWake)
		s.workWake = nil
	}
}

func (s *Service) planLoop(ctx context.Context) {
	ticker := time.NewTicker(s.opts.ScanInterval)
	defer ticker.Stop()
	for {
		if err := s.plan(ctx); err != nil && ctx.Err() == nil {
			slog.Warn("email scheduling failed", "code", safeCode(err))
		}
		s.wakeWorkers()
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-s.wake:
		}
	}
}

func (s *Service) plan(ctx context.Context) error {
	owners, err := s.repository.ListOwnerProfiles(ctx)
	if err != nil {
		return err
	}
	for _, owner := range owners {
		if _, err := s.repository.ActivateEmailEventPolicy(ctx, command(owner.ID, "activate-source-events-v4")); err != nil {
			return err
		}
		mailboxes, err := s.repository.ListEmailMailboxes(ctx, owner.ID)
		if err != nil {
			return err
		}
		for _, mailbox := range mailboxes {
			if !mailbox.Active || !mailbox.IntakeEnabled {
				continue
			}
			// No provider is allowed onto the normal scheduler until a live
			// acceptance artifact qualifies a true change cursor or time range.
			if s.incrementalMode(mailbox.Provider) == app.EmailProviderModeUnqualified {
				continue
			}
			interval := s.verificationInterval(mailbox)
			_, err = s.repository.RequestEmailJob(ctx, store.EmailJobRequest{EmailCommand: command(owner.ID, s.pollCommandKey(owner.ID, mailbox, interval)), Kind: app.EmailJobDiscover, TargetID: mailbox.ID, MailboxID: mailbox.ID, BindingGeneration: mailbox.BindingGeneration, Rearm: true, RearmFailed: true, AutomaticPoll: true, RepeatInterval: interval})
			if err != nil {
				return err
			}
		}
		if s.opts.AnalysisOff {
			// Nothing would work the presentations off.
		} else if err := s.sweepPresentations(ctx, owner.ID); err != nil && ctx.Err() == nil {
			slog.Warn("email presentation sweep failed", "code", safeCode(err))
		}
		refresh, refreshErr := s.repository.ExpandEmailRefresh(ctx, store.EmailRefreshCommand{EmailCommand: command(owner.ID, app.NewID("refresh")), Limit: 50})
		err = refreshErr
		if refresh.Remaining {
			s.signal()
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) worker(ctx context.Context, kinds []string) {
	turn := 0
	for {
		// Take the wake channel before looking for work so a signal raised
		// during the claim is not missed by the idle wait below.
		woken := s.workSignal()
		ordered := append(append([]string{}, kinds[turn:]...), kinds[:turn]...)
		turn = (turn + 1) % len(kinds)
		worked, err := s.workOne(ctx, ordered)
		if err != nil && ctx.Err() == nil {
			slog.Warn("email worker failed", "code", safeCode(err))
		}
		if ctx.Err() != nil {
			return
		}
		if worked {
			continue
		}
		timer := time.NewTimer(time.Second)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-woken:
			timer.Stop()
		case <-timer.C:
		}
	}
}

func (s *Service) workOne(ctx context.Context, kinds []string) (bool, error) {
	owners, err := s.repository.ListOwnerProfiles(ctx)
	if err != nil {
		return false, err
	}
	if len(owners) == 0 {
		return false, nil
	}
	start := int(s.ownerTurn.Add(1)-1) % len(owners)
	for offset := range owners {
		owner := owners[(start+offset)%len(owners)]
		if _, err := s.repository.ActivateEmailEventPolicy(ctx, command(owner.ID, "activate-source-events-v4")); err != nil {
			return false, err
		}
		// A single-kind claim keeps a historical capture backlog from delaying
		// discovery, remote read effects, or the other semantic job classes.
		for _, kind := range kinds {
			job, found, err := s.repository.ClaimEmailJob(ctx, store.EmailJobClaim{OwnerID: owner.ID, Kinds: []string{kind}, Now: s.now(), LeaseDuration: s.opts.LeaseDuration})
			if err != nil {
				return false, err
			}
			if !found {
				continue
			}
			s.execute(ctx, job)
			return true, nil
		}
	}
	return false, nil
}

func (s *Service) jobTimeout(kind string) time.Duration {
	timeout := s.opts.JobTimeout
	if _, pageMode := s.browser.(PageBrowser); pageMode && kind == app.EmailJobDiscover {
		// One bounded provider response plus direct local source publication.
		timeout = max(timeout, 10*time.Minute)
	}
	return timeout
}

func (s *Service) execute(parent context.Context, job app.EmailJob) {
	deadlineCtx, deadlineCancel := context.WithTimeout(parent, s.jobTimeout(job.Kind))
	defer deadlineCancel()
	ctx, cancelCause := context.WithCancelCause(deadlineCtx)
	cancel := func() { cancelCause(context.Canceled) }
	defer s.trackBrowserJob(job, cancel)()
	leaseDone := make(chan struct{})
	go func() {
		defer close(leaseDone)
		ticker := time.NewTicker(s.opts.LeaseDuration / 3)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if _, err := s.repository.RenewEmailJob(ctx, store.EmailJobRenew{EmailJobLease: lease(job, s.now()), LeaseDuration: s.opts.LeaseDuration}); err != nil {
					cancelCause(&jobRenewalFailure{cause: err})
					return
				}
			}
		}
	}()
	err := s.dispatch(ctx, job)
	if err != nil {
		cancelCause(err)
	}
	// A private completion sentinel distinguishes ordinary cleanup from a
	// real cancellation. Read the first cause after the renewer has stopped,
	// so a concurrent renewal failure cannot be lost between read and cancel.
	cancelCause(jobExecutionComplete)
	<-leaseDone
	if firstCause := context.Cause(ctx); firstCause != nil && firstCause != jobExecutionComplete {
		recordJobFailure(job, firstCause, err)
	}
	finishCtx, finishCancel := context.WithTimeout(context.WithoutCancel(parent), 5*time.Second)
	defer finishCancel()
	finish := store.EmailJobFinish{EmailJobLease: lease(job, s.now())}
	if err != nil {
		finish.ErrorCode = safeCode(err)
		delay := time.Duration(min(job.Attempt, 6)*min(job.Attempt, 6)) * 10 * time.Second
		if finish.ErrorCode == string(app.ToolErrorEmailBrowserBusy) {
			delay = 2 * time.Second
		} else if _, pageMode := s.browser.(PageBrowser); pageMode && job.Kind == app.EmailJobDiscover {
			delay = max(delay, s.opts.ScanInterval)
		}
		finish.RetryAt = s.now().Add(delay)
	}
	_, finishErr := s.repository.FinishEmailJob(finishCtx, finish)
	if finishErr != nil && store.StoreErrorCodeOf(finishErr) != store.StoreErrorConflict {
		slog.Warn("email job completion unavailable", "job_id", job.ID, "code", safeCode(finishErr))
	}
	if err == nil && finishErr == nil {
		s.afterAnalysis(finishCtx, job)
	}
	s.signal()
}

func (s *Service) dispatch(ctx context.Context, job app.EmailJob) error {
	switch job.Kind {
	case app.EmailJobDiscover:
		return s.discover(ctx, job)
	case app.EmailJobParse:
		return s.parse(ctx, job)
	case app.EmailJobPresentation:
		return s.present(ctx, job)
	case app.EmailJobMessageSummary, app.EmailJobClassification, app.EmailJobAssignment, app.EmailJobRelationshipCheck, app.EmailJobConversationSummary:
		return s.analyze(ctx, job)
	default:
		return errors.New("email_job_kind_invalid")
	}
}

func command(owner, key string) store.EmailCommand {
	return store.EmailCommand{OwnerID: owner, CommandKey: key}
}
func lease(job app.EmailJob, now time.Time) store.EmailJobLease {
	return store.EmailJobLease{OwnerID: job.OwnerID, JobID: job.ID, LeaseToken: job.LeaseToken, Now: now}
}
func jobCommand(job app.EmailJob, operation string) store.EmailCommand {
	return command(job.OwnerID, fmt.Sprintf("%s:%s:%d:%s", job.ID, operation, job.Generation, job.InputFingerprint))
}

func safeCode(err error) string {
	if err == nil {
		return ""
	}
	if err.Error() == "email_retry_target_too_large" {
		return "email_retry_target_too_large"
	}
	if errors.Is(err, store.ErrEmailBacklogFull) {
		return "email_backlog_full"
	}
	if code := store.StoreErrorCodeOf(err); code != "" {
		return "store_" + string(code)
	}
	if errors.Is(err, context.Canceled) {
		return "canceled"
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "timeout"
	}
	if code := emailautomation.ErrorCode(err); code != "" {
		return string(code)
	}
	for _, code := range []string{"email_login_required", "email_model_unavailable", "email_model_mock_unqualified", "email_model_output_invalid", "email_model_evidence_invalid", "email_model_input_limit", "email_representation_missing", "email_mail_not_found"} {
		if err.Error() == code {
			return code
		}
	}
	// Internal diagnostics are deliberately not copied into durable/UI error text.
	return "email_processing_failed"
}
