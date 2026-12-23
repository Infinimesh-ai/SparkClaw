package mailzone

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
)

const (
	reconcileEvery = time.Hour
	retryEvery     = 30 * time.Second
	// intentDir holds conversation deletes whose tombstones may not be written
	// yet. It lives in the workspace, not in the zone.
	intentDir = "email/.mail-zone-deletes"
)

// Registration says which mailboxes are copied and where to. JingSi's
// deployment writes it; "*" matches every address without an entry of its own.
type Registration struct {
	SchemaVersion int                 `json:"schema_version"`
	Mailboxes     []RegisteredMailbox `json:"mailboxes"`
}

type RegisteredMailbox struct {
	Address   string `json:"address"`
	Directory string `json:"directory"`
}

// LoadRegistration reads and checks the registration file.
func LoadRegistration(name string) (Registration, error) {
	var value Registration
	raw, err := os.ReadFile(name)
	if err != nil {
		return value, errors.New("mail zone registration is not readable")
	}
	if json.Unmarshal(raw, &value) != nil || value.SchemaVersion != schemaVersion {
		return value, errors.New("mail zone registration is not valid")
	}
	for i, box := range value.Mailboxes {
		value.Mailboxes[i].Address = strings.ToLower(strings.TrimSpace(box.Address))
		if value.Mailboxes[i].Address == "" || !filepath.IsAbs(box.Directory) || filepath.Clean(box.Directory) != box.Directory || filepath.Base(box.Directory) != "mail" {
			return value, errors.New("mail zone registration needs an address and an absolute mail directory")
		}
	}
	return value, nil
}

func (r Registration) directory(box app.EmailMailbox) string {
	any := ""
	for _, entry := range r.Mailboxes {
		switch entry.Address {
		case strings.ToLower(box.Address), box.NormalizedAddress:
			return entry.Directory
		case "*":
			any = entry.Directory
		}
	}
	return any
}

// Repository is what email management needs from the store.
type Repository interface {
	GetEmailProviderSetting(context.Context, string, string) (app.EmailProviderSetting, bool, error)
	store.EmailRepository
	store.EmailPresentationRepository
	store.OwnerRepository
	store.RunRepository
}

type mailKey struct{ owner, id string }

// Mirror passes every call to the store and copies what changed into the zone
// afterwards, on its own goroutine. A zone that cannot be written never fails
// or delays a store call; reconcile catches up later.
type Mirror struct {
	Repository
	registrationFile string
	workspace        string
	now              func() time.Time

	// zoneRoot is empty unless JingSi may register mailboxes at run time.
	zoneRoot string

	mu       sync.Mutex
	dirty    map[mailKey]bool
	assigned *Assignment
	// full asks for a pass over everything, not only what is dirty.
	full bool
	wake chan struct{}

	// Used only by the Run goroutine.
	zones map[string]*zone
}

// NewMirror wraps repository. Run has to be started for anything to be copied.
// Without a registration file nothing is copied until JingSi registers a
// mailbox (AcceptAssignments).
func NewMirror(repository Repository, registrationFile, workspaceRoot string) (*Mirror, error) {
	if registrationFile != "" {
		if _, err := LoadRegistration(registrationFile); err != nil {
			return nil, err
		}
	}
	return &Mirror{Repository: repository, registrationFile: registrationFile, workspace: workspaceRoot, now: time.Now,
		dirty: map[mailKey]bool{}, wake: make(chan struct{}, 1), zones: map[string]*zone{}}, nil
}

func (m *Mirror) mark(owner string, ids ...string) {
	m.mu.Lock()
	for _, id := range ids {
		if id != "" {
			m.dirty[mailKey{owner, id}] = true
		}
	}
	m.mu.Unlock()
	m.signal()
}

func (m *Mirror) signal() {
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

func (m *Mirror) CommitEmailSync(ctx context.Context, c store.EmailSyncCommitCommand) (store.EmailSyncCommitResult, error) {
	out, err := m.Repository.CommitEmailSync(ctx, c)
	if err == nil {
		ids := make([]string, 0, len(c.Members))
		for _, member := range c.Members {
			ids = append(ids, store.EmailMailID(c.OwnerID, c.MailboxID, member.ProviderMessageID))
		}
		m.mark(c.OwnerID, ids...)
	}
	return out, err
}

func (m *Mirror) PublishEmailCapture(ctx context.Context, c store.EmailCaptureCommand) (app.EmailMail, error) {
	return m.marked(c.OwnerID)(m.Repository.PublishEmailCapture(ctx, c))
}

func (m *Mirror) PublishEmailRepresentation(ctx context.Context, c store.EmailRepresentationCommand) (app.EmailMail, error) {
	return m.marked(c.OwnerID)(m.Repository.PublishEmailRepresentation(ctx, c))
}

func (m *Mirror) CommitEmailAssignment(ctx context.Context, c store.EmailAssignmentCommand) (app.EmailMail, error) {
	return m.marked(c.OwnerID)(m.Repository.CommitEmailAssignment(ctx, c))
}

func (m *Mirror) ChangeEmailAssignment(ctx context.Context, c store.EmailManualAssignment) (app.EmailMail, error) {
	return m.marked(c.OwnerID)(m.Repository.ChangeEmailAssignment(ctx, c))
}

func (m *Mirror) ReportEmailSourceFailure(ctx context.Context, c store.EmailSourceFailureCommand) (app.EmailMail, error) {
	return m.marked(c.OwnerID)(m.Repository.ReportEmailSourceFailure(ctx, c))
}

func (m *Mirror) marked(owner string) func(app.EmailMail, error) (app.EmailMail, error) {
	return func(mail app.EmailMail, err error) (app.EmailMail, error) {
		if err == nil {
			m.mark(owner, mail.ID)
		}
		return mail, err
	}
}

func (m *Mirror) PurgeEmailCaptures(ctx context.Context, c store.EmailCapturePurgeCommand) (store.EmailCapturePurgeResult, error) {
	out, err := m.Repository.PurgeEmailCaptures(ctx, c)
	if err == nil {
		for _, capture := range out.Captures {
			m.mark(c.OwnerID, capture.MailID)
		}
	}
	return out, err
}

type deleteIntent struct {
	Owner string   `json:"owner"`
	Mails []string `json:"mails"`
}

// DeleteEmailConversation notes which mails go away before the store forgets
// them. The note survives a crash, so the tombstones are written either way.
func (m *Mirror) DeleteEmailConversation(ctx context.Context, c store.EmailConversationDelete) (store.EmailConversationDeleteResult, error) {
	intent := deleteIntent{Owner: c.OwnerID}
	query := store.EmailQuery{OwnerID: c.OwnerID, ConversationID: c.ConversationID, Limit: 100}
	for {
		page, err := m.Repository.ListEmailMails(ctx, query)
		if err != nil {
			return store.EmailConversationDeleteResult{}, err
		}
		for _, mail := range page.Items {
			intent.Mails = append(intent.Mails, mail.ID)
		}
		if page.NextCursor == "" {
			break
		}
		query.After = page.NextCursor
	}
	if err := m.noteDelete(intent); err != nil {
		return store.EmailConversationDeleteResult{}, err
	}
	out, err := m.Repository.DeleteEmailConversation(ctx, c)
	m.mark(c.OwnerID)
	return out, err
}

// DeleteEmailMails does the same for single mails. A mail the store does not
// know is noted too: the zone may still have it.
func (m *Mirror) DeleteEmailMails(ctx context.Context, c store.EmailMailsDelete) (store.EmailMailsDeleteResult, error) {
	if err := m.noteDelete(deleteIntent{Owner: c.OwnerID, Mails: c.MailIDs}); err != nil {
		return store.EmailMailsDeleteResult{}, err
	}
	out, err := m.Repository.DeleteEmailMails(ctx, c)
	m.mark(c.OwnerID)
	return out, err
}

func (m *Mirror) noteDelete(intent deleteIntent) error {
	if len(intent.Mails) == 0 {
		return nil
	}
	if err := writeJSON(filepath.Join(m.workspace, intentDir, app.NewID("delete")+".json"), intent); err != nil {
		return errors.New("email delete could not be recorded")
	}
	return nil
}

// Run copies until ctx ends. It logs counts and causes, never mail content,
// addresses or paths.
func (m *Mirror) Run(ctx context.Context) {
	next := time.Duration(0)
	timer := time.NewTimer(next)
	defer timer.Stop()
	failing := false
	for {
		full := false
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			full = true
		case <-m.wake:
			m.mu.Lock()
			full, m.full = m.full, false
			m.mu.Unlock()
		}
		err := m.pass(ctx, full)
		if ctx.Err() != nil {
			return
		}
		switch {
		case err != nil:
			if !failing {
				slog.Warn("mail zone copy failed; it will be retried", "code", errorCode(err))
			}
			// The files are read again, and a full pass covers what was dropped.
			failing, m.zones = true, map[string]*zone{}
			timer.Reset(retryEvery)
		case full:
			if failing {
				slog.Info("mail zone copy recovered")
			}
			failing = false
			timer.Reset(reconcileEvery)
		}
	}
}

func errorCode(err error) string {
	switch {
	case errors.Is(err, errUnavailable):
		return "zone_unavailable"
	case errors.Is(err, errCorrupt):
		return "zone_corrupt"
	case errors.Is(err, errSource):
		return "source_unreadable"
	case errors.Is(err, os.ErrPermission):
		return "permission_denied"
	default:
		return "copy_failed"
	}
}

type target struct {
	owner  string
	box    app.EmailMailbox
	zone   *zone
	frozen bool
}

func (m *Mirror) pass(ctx context.Context, full bool) error {
	m.mu.Lock()
	dirty := m.dirty
	m.dirty = map[mailKey]bool{}
	m.mu.Unlock()

	places, err := m.placement()
	if err != nil {
		return err
	}
	targets, err := m.targets(ctx, places)
	if err != nil {
		return err
	}
	if err := m.applyDeletes(ctx); err != nil {
		return err
	}
	if !full {
		for key := range dirty {
			mail, found, err := m.Repository.GetEmailMail(ctx, key.owner, key.id)
			if err != nil {
				return err
			}
			if !found {
				continue // applyDeletes or nothing to say about it
			}
			if at, ok := targets[mail.MailboxID]; ok {
				if err := m.copyMail(ctx, at, mail); err != nil {
					return err
				}
			}
		}
		return nil
	}
	for _, at := range targets {
		seen := map[string]bool{}
		query := store.EmailQuery{OwnerID: at.owner, MailboxID: at.box.ID, Limit: 100}
		for {
			page, err := m.Repository.ListEmailMails(ctx, query)
			if err != nil {
				return err
			}
			for _, mail := range page.Items {
				seen["mail_"+mail.ID] = true
				if err := m.copyMail(ctx, at, mail); err != nil {
					return err
				}
			}
			if page.NextCursor == "" {
				break
			}
			query.After = page.NextCursor
		}
		// A superseded mail is not listed. A mail the store does not know at all
		// is left alone: only a delete by the user removes it, and that is on
		// record. Otherwise a new, empty store would erase the zone.
		for recordID, last := range at.zone.records {
			if last.mailboxID != at.box.ID || seen[recordID] || at.zone.deleted[recordID] {
				continue
			}
			mail, found, err := m.Repository.GetEmailMail(ctx, at.owner, strings.TrimPrefix(recordID, "mail_"))
			if err != nil {
				return err
			}
			if found {
				if err := m.copyMail(ctx, at, mail); err != nil {
					return err
				}
			}
		}
	}
	for _, z := range m.zones {
		if err := z.sweepDeleted(); err != nil {
			return err
		}
	}
	return nil
}

func (m *Mirror) open(dir string) (*zone, error) {
	if z := m.zones[dir]; z != nil {
		return z, nil
	}
	z, err := openZone(dir, m.now)
	if err == nil {
		m.zones[dir] = z
	}
	return z, err
}

func (m *Mirror) targets(ctx context.Context, places placement) (map[string]target, error) {
	if places.assigned != nil {
		// Also without a mailbox in the store: a delete may be for mail that
		// only the zone still has.
		for _, entry := range places.assigned.Mailboxes {
			if _, err := m.open(places.directory(entry)); err != nil {
				return nil, err
			}
		}
	}
	owners, err := m.Repository.ListOwnerProfiles(ctx)
	if err != nil {
		return nil, err
	}
	out := map[string]target{}
	for _, owner := range owners {
		boxes, err := m.Repository.ListEmailMailboxes(ctx, owner.ID)
		if err != nil {
			return nil, err
		}
		for _, box := range boxes {
			dir, frozen := places.of(box)
			if dir == "" {
				continue
			}
			z, err := m.open(dir)
			if err != nil {
				return nil, err
			}
			if err := z.putMeta(mailboxMeta{MailboxID: box.ID, Provider: box.Provider, Address: box.Address, Active: box.Active && box.IntakeEnabled && !frozen}); err != nil {
				return nil, err
			}
			out[box.ID] = target{owner: owner.ID, box: box, zone: z, frozen: frozen}
		}
	}
	return out, nil
}

// applyDeletes turns finished conversation deletes into tombstones. A mail that
// is still in the store means the delete did not happen.
func (m *Mirror) applyDeletes(ctx context.Context) error {
	names, err := filepath.Glob(filepath.Join(m.workspace, intentDir, "*.json"))
	if err != nil {
		return err
	}
	for _, name := range names {
		info, err := os.Stat(name)
		if err != nil {
			return err
		}
		raw, err := os.ReadFile(name)
		if err != nil {
			return err
		}
		var intent deleteIntent
		if json.Unmarshal(raw, &intent) != nil {
			return errCorrupt
		}
		pending := false
		for _, id := range intent.Mails {
			_, found, err := m.Repository.GetEmailMail(ctx, intent.Owner, id)
			if err != nil {
				return err
			}
			if found {
				pending = true
				continue
			}
			for _, z := range m.zones {
				if err := z.delete("mail_"+id, reasonUserDeleted); err != nil {
					return err
				}
			}
		}
		// The delete may still be running; give it time before dropping the note.
		if pending && m.now().Sub(info.ModTime()) < 10*time.Minute {
			continue
		}
		if err := os.Remove(name); err != nil {
			return err
		}
	}
	return nil
}

func (m *Mirror) copyMail(ctx context.Context, at target, mail app.EmailMail) error {
	recordID := "mail_" + mail.ID
	if at.zone.deleted[recordID] {
		return nil
	}
	if at.frozen && at.zone.records[recordID].revision == 0 {
		return nil
	}
	if mail.SupersededByMailID != "" {
		return at.zone.delete(recordID, reasonSuperseded)
	}
	if mail.LocalSendID != "" && mail.CaptureID == "" {
		return nil // a local send receipt; the provider's copy follows
	}
	received := mail.SourceTime
	if received.IsZero() {
		received = mail.DiscoveredAt
	}
	record := indexRecord{RecordID: recordID, MailboxID: mail.MailboxID, Direction: direction(mail.Direction), Folder: mail.Folder,
		Subject: mail.Subject, From: []string{}, To: []string{}, CC: []string{}, ConversationID: mail.ConversationID,
		ProviderThreadID: mail.ProviderThreadID, MessageID: mail.MessageID, BodyState: bodyPending}
	last := at.zone.records[recordID]
	if mail.CaptureID != "" && mail.RepresentationID != "" {
		capture, found, err := m.Repository.GetEmailCapture(ctx, at.owner, mail.CaptureID)
		if err != nil {
			return err
		}
		parsed, parsedFound, err := m.Repository.GetEmailRepresentation(ctx, at.owner, mail.RepresentationID)
		if err != nil {
			return err
		}
		if found && parsedFound {
			if !parsed.SourceTime.IsZero() {
				received = parsed.SourceTime
			}
			record.Subject, record.From, record.To, record.CC = parsed.Subject, list(parsed.From), list(parsed.To), list(parsed.CC)
			record.HasAttachments = len(parsed.Attachments) > 0
			record.BodyState, record.BodyVersion = bodyReady, parsed.ID
			if parsed.MessageID != "" {
				record.MessageID = parsed.MessageID
			}
			record.Original = originalPresent
			switch {
			case capture.PurgedAt != nil:
				record.Original = originalPurged
			case mail.CaptureState == app.EmailCaptureSourceMissing:
				record.Original = originalMissing
			}
			if last.bodyState != bodyReady || last.bodyVersion != record.BodyVersion || last.original != record.Original {
				if record.Original, err = m.copyBody(at, recordID, record.Original, received, capture, parsed); err != nil {
					return err
				}
			}
		}
	}
	record.ReceivedAt = stamp(received)
	if record.BodyState == bodyPending && last.bodyState == bodyReady {
		return nil // keep the readable version until the next one is parsed
	}
	return at.zone.append(record, received)
}

// copyBody writes the files of one mail and reports what became of the
// original: an original that cannot be read is written as missing, and the
// hourly pass tries it again.
func (m *Mirror) copyBody(at target, recordID, original string, received time.Time, capture app.EmailCaptureVersion, parsed app.EmailRepresentation) (string, error) {
	text, truncated := bounded(parsed.BodyText, maxBodyText)
	body := bodyRecord{SchemaVersion: schemaVersion, RecordID: recordID, BodyVersion: parsed.ID, Subject: parsed.Subject,
		From: list(parsed.From), To: list(parsed.To), CC: list(parsed.CC), ReplyTo: list(parsed.ReplyTo), MessageID: parsed.MessageID,
		ReplyReferences: list(parsed.ReplyReferences), ReceivedAt: stamp(received), BodyText: text, BodyTruncated: truncated,
		Attachments: []bodyAttachment{}, Complete: capture.State == app.EmailCaptureComplete}
	paths := []string{}
	for _, item := range parsed.Attachments {
		body.Attachments = append(body.Attachments, bodyAttachment{Part: item.ID, Name: item.Name, MIMEType: item.MIMEType, Size: item.SizeBytes, SHA256: strings.TrimPrefix(item.SHA256, "sha256:")})
		source := item.Path
		if item.State == app.EmailAttachmentPurged {
			source = ""
		}
		paths = append(paths, source)
	}
	originalPath := ""
	if original == originalPresent {
		originalPath = capture.OriginalPath
	}
	root, err := os.OpenRoot(m.workspace)
	if err != nil {
		return "", err
	}
	defer root.Close()
	open := func(name string) (io.ReadCloser, error) { return root.Open(filepath.FromSlash(name)) }
	digest := strings.TrimPrefix(capture.OriginalSHA256, "sha256:")
	err = at.zone.putMessage(at.box.ID, body, originalPath, digest, paths, open)
	if errors.Is(err, errSource) {
		original = originalMissing
		err = at.zone.putMessage(at.box.ID, body, "", "", paths, open)
	}
	return original, err
}

func direction(value string) string {
	switch value {
	case "inbound", "sent":
		return value
	}
	return "unknown"
}

func list(values []string) []string {
	if values == nil {
		return []string{}
	}
	return slices.Clone(values)
}

func bounded(value string, limit int) (string, bool) {
	value = strings.ToValidUTF8(value, "\uFFFD")
	if len(value) <= limit {
		return value, false
	}
	for limit > 0 && !utf8.RuneStart(value[limit]) {
		limit--
	}
	return value[:limit], true
}
