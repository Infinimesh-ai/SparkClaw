package emailmanagement

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/jingsiruntime"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/mailzone"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
)

// enableTimeout bounds one check of the signed-in account in the browser.
const enableTimeout = 2 * time.Minute

// JingSiMail is the mail service as JingSi uses it: JingSi keeps which
// mailboxes are received, this keeps receiving in step with that. Run has to be
// started: receiving is switched on in the background, because the browser has
// to confirm the account first.
type JingSiMail struct {
	service *Service
	mirror  *mailzone.Mirror
	owner   string
	kick    chan struct{}

	mu       sync.Mutex
	pending  bool
	failures map[string]string // provider -> reason code of the last attempt
}

var _ jingsiruntime.MailControl = (*JingSiMail)(nil)

func NewJingSiMail(service *Service, mirror *mailzone.Mirror, owner string) *JingSiMail {
	return &JingSiMail{service: service, mirror: mirror, owner: owner, kick: make(chan struct{}, 1), pending: true, failures: map[string]string{}}
}

// Run settles the registration once, and again after each one that arrives.
func (j *JingSiMail) Run(ctx context.Context) {
	for {
		j.settle(ctx)
		j.mu.Lock()
		// A registration that came meanwhile left a kick behind.
		j.pending = len(j.kick) > 0
		j.mu.Unlock()
		select {
		case <-ctx.Done():
			return
		case <-j.kick:
		}
	}
}

func (j *JingSiMail) settle(ctx context.Context) {
	value, ok := j.mirror.Assigned()
	if !ok {
		return
	}
	for _, entry := range value.Mailboxes {
		if ctx.Err() != nil {
			return
		}
		code := safeCode(j.settleOne(ctx, entry))
		j.mu.Lock()
		if code == "" {
			delete(j.failures, entry.Provider)
		} else {
			j.failures[entry.Provider] = code
		}
		j.mu.Unlock()
		if code != "" {
			slog.Warn("mailbox registration not applied", "provider", entry.Provider, "enabled", entry.Enabled, "code", code)
		}
	}
}

func (j *JingSiMail) settleOne(ctx context.Context, entry mailzone.AssignedMailbox) error {
	receiving, err := j.receiving(ctx)
	if err != nil || receiving[entry.Provider] == entry.Enabled {
		return err
	}
	versions, err := j.service.repository.GetEmailProviderVersions(ctx, j.owner)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, enableTimeout)
	defer cancel()
	_, err = j.service.Configure(ctx, j.owner, entry.Provider, entry.Enabled, versions[entry.Provider])
	return err
}

// receiving tells for each provider whether one of its mailboxes is received.
func (j *JingSiMail) receiving(ctx context.Context) (map[string]bool, error) {
	boxes, err := j.service.repository.ListEmailMailboxes(ctx, j.owner)
	out := map[string]bool{}
	for _, box := range boxes {
		out[box.Provider] = out[box.Provider] || box.Active && box.IntakeEnabled
	}
	return out, err
}

func (j *JingSiMail) ApplyMailRegistration(ctx context.Context, value jingsiruntime.MailRegistration) (jingsiruntime.MailRegistrationResult, error) {
	assignment := mailzone.Assignment{Version: value.Version}
	for _, box := range value.Mailboxes {
		assignment.Mailboxes = append(assignment.Mailboxes, mailzone.AssignedMailbox(box))
	}
	applied, current, err := j.mirror.Assign(assignment)
	if errors.Is(err, mailzone.ErrInvalidAssignment) {
		return jingsiruntime.MailRegistrationResult{}, jingsiruntime.ErrMailInvalid
	}
	if err != nil {
		return jingsiruntime.MailRegistrationResult{}, err
	}
	if applied {
		for _, entry := range assignment.Mailboxes {
			// Switching off needs no browser. What fails here is tried again
			// in the background.
			if !entry.Enabled {
				_ = j.settleOne(ctx, entry)
			}
		}
		j.mu.Lock()
		j.pending = true
		select {
		case j.kick <- struct{}{}:
		default:
		}
		j.mu.Unlock()
	}
	return jingsiruntime.MailRegistrationResult{Applied: applied, Version: current}, nil
}

func (j *JingSiMail) MailStatus(ctx context.Context) (jingsiruntime.MailStatus, error) {
	out := jingsiruntime.MailStatus{Registrations: []jingsiruntime.RegistrationState{}, OpenWarnings: map[string][]string{}}
	status, err := j.service.Status(ctx, j.owner)
	if err != nil {
		return out, err
	}
	out.Mailboxes = status.Mailboxes
	if status.Capacity != nil {
		out.Capacity = status.Capacity
	}
	for _, box := range status.Mailboxes {
		if box.UnacknowledgedWarningCount == 0 {
			continue
		}
		open, err := j.openWarnings(ctx, box.ID)
		if err != nil {
			return out, err
		}
		out.OpenWarnings[box.ID] = open
	}
	value, _ := j.mirror.Assigned()
	out.RegistrationVersion = value.Version
	receiving, err := j.receiving(ctx)
	if err != nil {
		return out, err
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	for _, entry := range value.Mailboxes {
		state := jingsiruntime.RegistrationState{Provider: entry.Provider, Enabled: entry.Enabled, State: "applied"}
		if receiving[entry.Provider] != entry.Enabled {
			state.State = "applying"
			if !j.pending {
				state.State, state.Code = "failed", j.failures[entry.Provider]
			}
		}
		out.Registrations = append(out.Registrations, state)
	}
	return out, nil
}

// openWarnings lists at most 100 warnings that nobody acknowledged.
func (j *JingSiMail) openWarnings(ctx context.Context, mailboxID string) ([]string, error) {
	open := []string{}
	q := store.EmailQuery{OwnerID: j.owner, MailboxID: mailboxID, Limit: 100}
	for range 10 {
		page, err := j.service.repository.ListEmailSyncWarnings(ctx, q)
		if err != nil {
			return nil, err
		}
		for _, warning := range page.Items {
			if warning.AcknowledgedAt == nil && len(open) < 100 {
				open = append(open, warning.ID)
			}
		}
		if page.NextCursor == "" {
			break
		}
		q.After = page.NextCursor
	}
	return open, nil
}

func (j *JingSiMail) SyncMail(ctx context.Context, mailboxID string) (any, error) {
	out, err := j.service.Sync(ctx, j.owner, mailboxID)
	return out, jingSiMailError(err)
}

func (j *JingSiMail) MailWarnings(ctx context.Context, mailboxID, cursor string, limit int) (any, error) {
	if limit == 0 {
		limit = 30
	}
	out, err := j.service.SyncWarnings(ctx, store.EmailQuery{OwnerID: j.owner, MailboxID: mailboxID, After: cursor, Limit: limit})
	return out, jingSiMailError(err)
}

func (j *JingSiMail) DeleteMails(ctx context.Context, operationID string, mailIDs []string) (jingsiruntime.MailRemoval, error) {
	deleted, freed, err := j.service.DeleteMails(ctx, j.owner, operationID, mailIDs)
	return jingsiruntime.MailRemoval{DeletedMails: deleted, FreedBytes: freed}, jingSiMailError(err)
}

func (j *JingSiMail) CleanupMails(ctx context.Context, operationID string, mailIDs []string) (jingsiruntime.MailCleanup, error) {
	purged, freed, err := j.service.cleanupMails(ctx, j.owner, "jingsi-cleanup:"+operationID, mailIDs)
	return jingsiruntime.MailCleanup{Purged: purged, FreedBytes: freed}, jingSiMailError(err)
}

func jingSiMailError(err error) error {
	code := store.StoreErrorCodeOf(err)
	switch {
	case err == nil:
		return nil
	case errors.Is(err, ErrInvalidInput), code == store.StoreErrorInvalid:
		return jingsiruntime.ErrMailInvalid
	case errors.Is(err, ErrNotFound), code == store.StoreErrorNotFound:
		return jingsiruntime.ErrMailNotFound
	case errors.Is(err, ErrConflict), code == store.StoreErrorConflict:
		return jingsiruntime.ErrMailConflict
	case errors.Is(err, ErrNotEnabled):
		return jingsiruntime.ErrMailPaused
	case errors.Is(err, ErrIncrementalUnqualified):
		return jingsiruntime.ErrMailUnqualified
	}
	return err
}

// DeleteMails removes single mails with their stored originals. Mails that are
// not here any more are no error, and the same key gives the same answer.
func (s *Service) DeleteMails(ctx context.Context, owner, key string, ids []string) (deleted int, freed int64, err error) {
	if owner == "" || key == "" || len(ids) == 0 || len(ids) > 100 {
		return 0, 0, ErrInvalidInput
	}
	// Nothing may be lost when a reply to one of them is being sent; the store
	// checks again inside its transaction.
	wanted := map[string]bool{}
	for _, id := range ids {
		wanted[id] = true
	}
	q := store.EmailQuery{OwnerID: owner, Limit: 100}
	for {
		page, err := s.repository.ListEmailDraftPage(ctx, q)
		if err != nil {
			return 0, 0, err
		}
		for _, draft := range page.Items {
			if wanted[draft.ReplyMailID] && (draft.State == "sending" || draft.State == "unknown") {
				return 0, 0, ErrConflict
			}
		}
		if page.NextCursor == "" {
			break
		}
		q.After = page.NextCursor
	}
	if _, freed, err = s.cleanupMails(ctx, owner, "delete-mails-source:"+key, ids); err != nil {
		return 0, 0, err
	}
	result, err := s.repository.DeleteEmailMails(ctx, store.EmailMailsDelete{EmailCommand: command(owner, "delete-mails:"+key), MailIDs: ids})
	if err != nil {
		return 0, 0, err
	}
	if err := s.removeConversationArtifacts(owner, result.ArtifactPaths); err != nil {
		return 0, 0, err
	}
	s.signal()
	return result.DeletedMails, freed, nil
}

func (s *Service) cleanupMails(ctx context.Context, owner, key string, ids []string) (purged int, freed int64, err error) {
	for _, id := range ids {
		if _, found, err := s.repository.GetEmailMail(ctx, owner, id); err != nil {
			return purged, freed, err
		} else if !found {
			continue
		}
		out, err := s.CleanupSource(ctx, owner, CleanupRequest{Scope: store.EmailPurgeScopeMail, MailID: id, CommandKey: key + ":" + id})
		if err != nil {
			return purged, freed, err
		}
		purged, freed = purged+out.Purged, freed+out.Freed
	}
	return purged, freed, nil
}
