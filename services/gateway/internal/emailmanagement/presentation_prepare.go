package emailmanagement

import (
	"context"
	"log/slog"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
)

// Presentations are prepared by the backend once a mail's analysis settles, in
// the owner's current language. Clients only read them; they never trigger
// semantic work by viewing mail.

const (
	presentationSweepInterval = 10 * time.Minute
	presentationSweepLimit    = 100
)

// presentationSettled reports whether the analysis inputs of a mail
// presentation are final: classification and (when requested) event
// assignment are current. Pattern-classified verification mail skips
// assignment, which leaves that target current as well.
func (s *Service) presentationSettled(ctx context.Context, owner string, m app.EmailMail) (bool, error) {
	if m.RepresentationID == "" || m.Classification == nil {
		return false, nil
	}
	for _, kind := range []string{app.EmailJobClassification, app.EmailJobAssignment} {
		target, found, err := s.repository.GetEmailAnalysisTarget(ctx, owner, kind, m.ID)
		if err != nil {
			return false, err
		}
		if found && target.State != app.EmailSummaryCurrent {
			return false, nil
		}
	}
	return true, nil
}

// prepareMailPresentations queues missing presentations for settled mail in
// the owner's language. Ensure is idempotent: ready, queued and running
// presentations are left alone, and failed ones are not retried here.
func (s *Service) prepareMailPresentations(ctx context.Context, owner string, mails []app.EmailMail) error {
	language, err := s.summaryLanguage(ctx, owner)
	if err != nil {
		return err
	}
	ids := make([]string, 0, len(mails))
	for _, m := range mails {
		settled, err := s.presentationSettled(ctx, owner, m)
		if err != nil {
			return err
		}
		if settled {
			ids = append(ids, m.ID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	_, err = s.repository.EnsureEmailPresentations(ctx, store.EmailPresentationCommand{EmailCommand: command(owner, app.NewID("presentation_prepare")), Query: store.EmailPresentationQuery{OwnerID: owner, TargetKind: "mail", TargetIDs: ids, Language: language}})
	if err == nil {
		s.signal()
	}
	return err
}

// afterAnalysis runs once an analysis job finished successfully.
func (s *Service) afterAnalysis(ctx context.Context, job app.EmailJob) {
	if job.Kind != app.EmailJobClassification && job.Kind != app.EmailJobAssignment {
		return
	}
	m, found, err := s.repository.GetEmailMail(ctx, job.OwnerID, job.TargetID)
	if err == nil && found {
		err = s.prepareMailPresentations(ctx, job.OwnerID, []app.EmailMail{m})
	}
	if err != nil && ctx.Err() == nil {
		slog.Warn("email presentation preparation failed", "job_id", job.ID, "code", safeCode(err))
	}
}

// sweepPresentations covers what the completion hook cannot see: a changed UI
// language, manual reassignment or reclassification, and lost hook calls.
func (s *Service) sweepPresentations(ctx context.Context, owner string) error {
	s.mu.Lock()
	last := s.presentationSwept[owner]
	due := last.IsZero() || s.now().Sub(last) >= presentationSweepInterval
	if due {
		if s.presentationSwept == nil {
			s.presentationSwept = map[string]time.Time{}
		}
		s.presentationSwept[owner] = s.now()
	}
	s.mu.Unlock()
	if !due {
		return nil
	}
	page, err := s.repository.ListEmailMails(ctx, store.EmailQuery{OwnerID: owner, Limit: presentationSweepLimit})
	if err != nil {
		return err
	}
	return s.prepareMailPresentations(ctx, owner, page.Items)
}
