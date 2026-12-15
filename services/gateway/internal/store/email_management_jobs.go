package store

import (
	"crypto/rand"
	"encoding/hex"
	"slices"
	"strings"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

// emailBrowserKind reports whether a job occupies its mailbox's browser lane.
// Discovery is the only one: sources are captured inside its page batches.
func emailBrowserKind(kind string) bool {
	return kind == app.EmailJobDiscover
}
func emailAnalysisKind(kind string) bool {
	return slices.Contains([]string{app.EmailJobClassification, app.EmailJobMessageSummary, app.EmailJobAssignment, app.EmailJobRelationshipCheck, app.EmailJobConversationSummary}, kind)
}

// emailKnownJob is the fail-closed allowlist: any other kind, including the
// retired per-mail browser kinds, is never requested, claimed or finished.
func emailKnownJob(kind string) bool {
	return emailBrowserKind(kind) || emailAnalysisKind(kind) || kind == app.EmailJobParse || kind == app.EmailJobPresentation
}
func emailToken() string {
	var b [24]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b[:])
}
func emailSaveJob(e *emailEngine, j app.EmailJob) {
	emailPut(e, "job", j.ID, j.MailboxID, j.Kind, j.State, j.Priority, emailOrder(j.NextAttemptAt, j.ID), j)
}

func emailRequest(e *emailEngine, c EmailJobRequest) (app.EmailJob, error) {
	var zero app.EmailJob
	if (c.ForceAnalysis && (!c.Rearm || !emailAnalysisKind(c.Kind))) ||
		(c.SyncTrigger == "notification_hint" && (c.Kind != app.EmailJobDiscover || !c.Rearm || len(c.EventEpoch) == 0 || len(c.EventEpoch) > 128 || c.EventSequence < 1)) ||
		(c.SyncTrigger != "notification_hint" && (c.EventEpoch != "" || c.EventSequence != 0)) ||
		(c.AutomaticPoll && (c.Kind != app.EmailJobDiscover || !c.Rearm || c.RepeatInterval <= 0)) ||
		(c.RearmFailed && (!c.Rearm || c.Kind != app.EmailJobDiscover)) ||
		!emailKnownJob(c.Kind) || c.TargetID == "" || len(c.Dependencies) > 200 || c.RepeatInterval < 0 || c.RepeatInterval > 24*time.Hour {
		return zero, errEmailInvalid
	}
	if emailBrowserKind(c.Kind) {
		if _, err := emailBound(e, c.MailboxID, c.BindingGeneration); err != nil {
			return zero, err
		}
	}
	selected := append([]string{}, c.Dependencies...)
	if emailAnalysisKind(c.Kind) && c.Dependencies == nil {
		if existing, ok := emailGet[app.EmailAnalysisTarget](e, "target", c.Kind+":"+c.TargetID); ok {
			selected = append(selected, existing.SelectedDependencies...)
			if existing.SelectedDependencies == nil {
				// Older snapshots did not distinguish selected and automatic
				// edges. Preserve their known dependencies once on upgrade.
				for ref := range existing.Inputs {
					selected = append(selected, ref)
				}
			}
		}
	}
	if emailEvents(e) && (c.Kind == app.EmailJobClassification || c.Kind == app.EmailJobAssignment) {
		clean := []string{}
		if c.Kind == app.EmailJobAssignment {
			for _, ref := range selected {
				if strings.HasPrefix(ref, "source:") || strings.HasPrefix(ref, "mapping:") || strings.HasPrefix(ref, "members:") {
					clean = append(clean, ref)
				}
			}
		}
		selected = clean
	}
	selected = emailUnique(selected)
	refs := append([]string{}, selected...)
	if c.Kind == app.EmailJobConversationSummary {
		if _, ok := emailGet[app.EmailConversation](e, "conversation", c.TargetID); !ok {
			return zero, errEmailNotFound
		}
		refs = append(refs, "conversation:"+c.TargetID)
		for _, member := range emailList[app.EmailMail](e, emailRowsQuery{Kind: "mail", Related: c.TargetID, Limit: 20}) {
			if member.ReplyMailID != "" {
				refs = append(refs, "mail:"+member.ReplyMailID)
			}
		}
	} else if c.Kind != app.EmailJobDiscover {
		m, err := emailMail(e, c.TargetID)
		if err != nil {
			return zero, err
		}
		if c.MailboxID != "" && m.MailboxID != c.MailboxID {
			return zero, errEmailInvalid
		}
		refs = append(refs, "mail:"+m.ID)
		if c.Kind == app.EmailJobAssignment && (m.ConversationID != "" || (!emailEvents(e) && emailEffectiveEntry(m) == "notification")) {
			return zero, errEmailConflict
		}
		if c.Kind == app.EmailJobRelationshipCheck && m.ConversationID == "" {
			return zero, errEmailConflict
		}
		if emailAnalysisKind(c.Kind) && !(emailEvents(e) && c.Kind == app.EmailJobClassification) {
			if m.ReplyMailID != "" {
				refs = append(refs, "mail:"+m.ReplyMailID)
			}
			for _, ref := range app.EmailAnalysisReferences(m.ReplyReferences) {
				refs = append(refs, "reply:"+ref)
			}
			if m.ProviderThreadID != "" {
				refs = append(refs, "thread:"+m.MailboxID+":"+m.ProviderThreadID)
			}
			if m.ContextID != "" && !emailEvents(e) {
				v, _ := emailGet[app.EmailContextVersion](e, "context", m.ContextID)
				for _, id := range v.RelatedMailIDs {
					refs = append(refs, "mail:"+id)
				}
				for _, ref := range v.UnresolvedReferences {
					refs = append(refs, "reply:"+ref)
				}
			}
		}
		if c.Kind == app.EmailJobAssignment || c.Kind == app.EmailJobRelationshipCheck {
			refs = append(refs, "search")
		}
	}
	if emailEvents(e) && (c.Kind == app.EmailJobClassification || c.Kind == app.EmailJobAssignment) {
		clean := []string{"source:" + c.TargetID}
		if c.Kind == app.EmailJobAssignment {
			clean = append(clean, "mapping:"+c.TargetID)
			for _, ref := range refs {
				if strings.HasPrefix(ref, "source:") || strings.HasPrefix(ref, "mapping:") || strings.HasPrefix(ref, "members:") || strings.HasPrefix(ref, "reply:") || strings.HasPrefix(ref, "thread:") {
					clean = append(clean, ref)
				}
			}
		}
		refs = clean
	}
	if emailEvents(e) && emailSummaryKind(c.Kind) {
		selected = []string{}
		refs = emailSourceSummaryRefs(e, c.Kind, c.TargetID)
	}
	refs = emailUnique(refs)
	if len(refs) > 200 {
		return zero, errEmailInvalid
	}
	for _, ref := range refs {
		if err := emailValidateDependency(e, c.Kind, c.TargetID, ref); err != nil {
			return zero, err
		}
	}
	if emailEvents(e) && emailAnalysisKind(c.Kind) {
		refs = append(refs, "policy:"+EmailEventPolicyVersion)
	}
	inputs := map[string]int64{}
	for _, ref := range refs {
		inputs[ref] = emailRef(e, ref)
	}
	fingerprint := emailID(string(emailJSON(inputs)))
	generation := int64(1)
	if emailAnalysisKind(c.Kind) {
		id := c.Kind + ":" + c.TargetID
		t, exists := emailGet[app.EmailAnalysisTarget](e, "target", id)
		if exists {
			generation = t.Generation
			if t.InputFingerprint != fingerprint {
				generation++
			}
		}
		changed := !exists || t.InputFingerprint != fingerprint
		selectionChanged := t.SelectedDependencies == nil || !slices.Equal(t.SelectedDependencies, selected)
		t.SelectedDependencies = selected
		t.Kind = c.Kind
		t.TargetID = c.TargetID
		t.Generation = generation
		t.InputFingerprint = fingerprint
		t.Inputs = inputs
		if changed {
			t.State = app.EmailSummaryPending
		}
		if changed || selectionChanged {
			emailPut(e, "target", id, c.Kind, c.TargetID, t.State, "", id, t)
		}
		if changed {
			if changed && containsEmail([]string{app.EmailJobMessageSummary, app.EmailJobConversationSummary}, c.Kind) {
				emailTouch(e, "summary:"+c.Kind+":"+c.TargetID)
			}
			for _, ref := range refs {
				depID := emailID(ref, id)
				emailPut(e, "dependency", depID, ref, id, "", "", depID, struct {
					Target    string
					Reference string
				}{id, ref})
			}
		}
	}
	id := emailID(c.Kind, c.TargetID, fingerprint, strings.TrimSpace(c.MailboxID), string(emailJSON(c.BindingGeneration)))
	j, exists := emailGet[app.EmailJob](e, "job", id)
	if exists {
		if !emailPollRequest(e, &j, c) {
			return j, e.err
		}
		// An explicit sync bypasses only the idle polling delay. Preserve
		// active leases, retry backoff, and explicitly scheduled requests.
		if c.Rearm && c.RepeatInterval == 0 && c.NextAttemptAt.IsZero() &&
			c.Kind == app.EmailJobDiscover &&
			j.State == app.EmailJobQueued && j.ErrorCode == "" && j.NextAttemptAt.After(e.now) {
			j.NextAttemptAt = e.now
			j.UpdatedAt = e.now
			j.SyncTrigger, j.SyncActor = c.SyncTrigger, c.SyncActor
			emailSaveJob(e, j)
		}
		if emailAnalysisKind(c.Kind) && j.Generation != generation {
			j.Generation = generation
			j.State = app.EmailJobQueued
			j.Attempt = 0
			j.ErrorCode = ""
			j.LeaseToken = ""
			j.LeaseExpiresAt = time.Time{}
			j.NextAttemptAt = e.now
			j.UpdatedAt = e.now
			emailSaveJob(e, j)
		}
		if emailEvents(e) && emailDisabledAnalysis(j.Kind) {
			return j, e.err
		}
		if c.Rearm && (j.State == app.EmailJobFailed || j.State == app.EmailJobSucceeded || j.State == app.EmailJobPaused) {
			if c.RepeatInterval > 0 && j.State == app.EmailJobFailed && !c.RearmFailed {
				return j, e.err
			}
			var repeatAfter time.Time
			if c.RepeatInterval > 0 && (j.State == app.EmailJobSucceeded || c.Kind == app.EmailJobDiscover && j.State == app.EmailJobFailed) {
				// Round up to Store precision so even a fractional-microsecond
				// interval cannot make the next attempt eligible too early.
				repeatAfter = postgresTime(j.UpdatedAt.Add(c.RepeatInterval + time.Microsecond - time.Nanosecond))
			}
			if emailAnalysisKind(c.Kind) && !(emailEvents(e) && c.Kind == app.EmailJobClassification) {
				t, ok := emailGet[app.EmailAnalysisTarget](e, "target", c.Kind+":"+c.TargetID)
				if ok {
					if !c.ForceAnalysis && j.State == app.EmailJobSucceeded && t.State == app.EmailSummaryCurrent && emailFingerprint(e, t.Inputs) == t.InputFingerprint {
						return j, e.err
					}
					if j.State == app.EmailJobSucceeded {
						t.Generation++
						j.Generation = t.Generation
					}
					t.State = app.EmailSummaryPending
					emailPut(e, "target", t.Kind+":"+t.TargetID, t.Kind, t.TargetID, t.State, "", t.Kind+":"+t.TargetID, t)
				}
			}
			j.State = app.EmailJobQueued
			j.Attempt = 0
			j.ErrorCode = ""
			j.LeaseToken = ""
			j.LeaseExpiresAt = time.Time{}
			j.NextAttemptAt = c.NextAttemptAt
			j.SyncTrigger, j.SyncActor = c.SyncTrigger, c.SyncActor
			if j.NextAttemptAt.IsZero() {
				j.NextAttemptAt = e.now
			}
			if j.NextAttemptAt.Before(repeatAfter) {
				j.NextAttemptAt = repeatAfter
			}
			j.UpdatedAt = e.now
			emailSaveJob(e, j)
		}
		return j, e.err
	}
	at := c.NextAttemptAt
	if at.IsZero() {
		at = e.now
	}
	j = app.EmailJob{ID: id, OwnerID: e.owner, Kind: c.Kind, TargetID: c.TargetID, MailboxID: c.MailboxID, BindingGeneration: c.BindingGeneration, InputFingerprint: fingerprint, Generation: generation, State: app.EmailJobQueued, MaxAttempts: 5, NextAttemptAt: postgresTime(at), CreatedAt: e.now, UpdatedAt: e.now}
	j.SyncTrigger, j.SyncActor = c.SyncTrigger, c.SyncActor
	if !emailPollRequest(e, &j, c) {
		return zero, errEmailConflict
	}
	if emailEvents(e) && emailEventDisablesJob(e, j.Kind, j.TargetID) {
		j.State = app.EmailJobPaused
		j.ErrorCode = emailEventSuspended
	}
	if emailEvents(e) && emailAnalysisKind(j.Kind) {
		j.MaxAttempts = 2
	}
	emailSaveJob(e, j)
	return j, e.err
}
func emailLeaseCheck(e *emailEngine, l EmailJobLease, kind, target string) error {
	j, ok := emailGet[app.EmailJob](e, "job", l.JobID)
	if !ok {
		return errEmailNotFound
	}
	if !emailKnownJob(j.Kind) {
		return errEmailConflict
	}
	if emailEvents(e) && emailEventDisablesJob(e, j.Kind, j.TargetID) {
		return errEmailConflict
	}
	if emailEvents(e) && emailAnalysisKind(j.Kind) {
		t, _ := emailGet[app.EmailAnalysisTarget](e, "target", j.Kind+":"+j.TargetID)
		if _, ok := t.Inputs["policy:"+EmailEventPolicyVersion]; !ok || (emailSummaryKind(j.Kind) && !emailHasSourceSummaryPolicy(t)) {
			return errEmailConflict
		}
	}

	if l.OwnerID != "" && normalizeConnectorOwner(l.OwnerID) != e.owner {
		return errEmailInvalid
	}
	now := e.now
	if l.Now.After(now) {
		now = l.Now
	}
	if j.State != app.EmailJobRunning || j.LeaseToken == "" || j.LeaseToken != l.LeaseToken || !now.Before(j.LeaseExpiresAt) || j.Kind != kind || j.TargetID != target {
		return errEmailConflict
	}
	if emailBrowserKind(j.Kind) {
		_, err := emailBound(e, j.MailboxID, j.BindingGeneration)
		return err
	}
	return e.err
}
func emailClaim(e *emailEngine, c EmailJobClaim) (app.EmailJob, bool, error) {
	now := c.Now
	if now.IsZero() {
		now = e.now
	}
	duration := c.LeaseDuration
	if duration <= 0 {
		duration = time.Minute
	}
	if duration > 10*time.Minute {
		return app.EmailJob{}, false, errEmailInvalid
	}
	for _, kind := range c.Kinds {
		if !emailKnownJob(kind) {
			return app.EmailJob{}, false, errEmailInvalid
		}
	}
	// Filter kind and active mailbox before taking a bounded due window. Taking
	// one window per eligible kind avoids starvation behind browser backlog.
	kinds := c.Kinds
	if len(kinds) == 0 {
		kinds = []string{app.EmailJobDiscover, app.EmailJobParse, app.EmailJobClassification, app.EmailJobPresentation, app.EmailJobMessageSummary, app.EmailJobAssignment, app.EmailJobRelationshipCheck, app.EmailJobConversationSummary}
	}
	boxes := emailList[app.EmailMailbox](e, emailRowsQuery{Kind: "mailbox", State: "active", Limit: 3})
	busyMailboxes := map[string]bool{}
	for _, kind := range kinds {
		if !emailBrowserKind(kind) {
			continue
		}
		for _, box := range boxes {
			busyMailboxes[box.ID] = emailMailboxBrowserBusy(e, box.ID, now)
		}
		break
	}
	jobs := []app.EmailJob{}
	for _, kind := range kinds {
		if emailEvents(e) && emailDisabledAnalysis(kind) {
			continue
		}
		parents := []string{""}
		if emailBrowserKind(kind) {
			parents = nil
			for _, box := range boxes {
				if !busyMailboxes[box.ID] {
					parents = append(parents, box.ID)
				}
			}
		}
		for _, parent := range parents {
			query := emailRowsQuery{Kind: "job", Parent: parent, Related: kind, States: []string{app.EmailJobRunning, app.EmailJobRetryWait, app.EmailJobQueued, app.EmailJobPaused}, Asc: true, Limit: 100, Due: emailOrder(now, "~")}
			jobs = append(jobs, emailList[app.EmailJob](e, query)...)
		}
	}
	slices.SortFunc(jobs, func(a, b app.EmailJob) int {
		return strings.Compare(emailOrder(a.NextAttemptAt, a.ID), emailOrder(b.NextAttemptAt, b.ID))
	})
	{
		for _, j := range jobs {
			if emailEvents(e) && emailEventDisablesJob(e, j.Kind, j.TargetID) {
				continue
			}
			if len(c.Kinds) > 0 && !slices.Contains(c.Kinds, j.Kind) {
				continue
			}
			if j.State == app.EmailJobRunning && now.Before(j.LeaseExpiresAt) {
				continue
			}
			if emailBrowserKind(j.Kind) {
				// Discovery still runs while login is expired: it probes for recovery.
				if _, err := emailBound(e, j.MailboxID, j.BindingGeneration); err != nil {
					current, present := emailGet[app.EmailMailbox](e, "mailbox", j.MailboxID)
					if present && current.Active && current.IntakeEnabled && current.BindingGeneration > j.BindingGeneration {
						_, requestErr := emailRequest(e, EmailJobRequest{Kind: j.Kind, TargetID: j.TargetID, MailboxID: j.MailboxID, BindingGeneration: current.BindingGeneration})
						if requestErr != nil {
							return app.EmailJob{}, false, requestErr
						}
						j.State = app.EmailJobSucceeded
						j.ErrorCode = "binding_replaced"
					} else {
						j.State = app.EmailJobPaused
					}
					j.LeaseToken = ""
					emailPollStop(e, &j)
					emailSaveJob(e, j)
					continue
				}
			}
			if j.Kind == app.EmailJobAssignment || j.Kind == app.EmailJobMessageSummary {
				m, ok := emailGet[app.EmailMail](e, "mail", j.TargetID)
				if ok && emailPatternVerification(m) {
					j.State = app.EmailJobSucceeded
					j.ErrorCode = "verification_pattern"
					j.LeaseToken = ""
					j.LeaseExpiresAt = time.Time{}
					emailSaveJob(e, j)
					if j.Kind == app.EmailJobMessageSummary {
						emailSkipAnalysis(e, j.Kind, j.TargetID, "verification_pattern")
					}
					continue
				}
				if ok && m.RepresentationID != "" && m.Classification == nil {
					if _, err := emailRequest(e, EmailJobRequest{Kind: app.EmailJobClassification, TargetID: m.ID}); err != nil {
						return app.EmailJob{}, false, err
					}
					j.State = app.EmailJobSucceeded
					j.ErrorCode = "awaiting_classification"
					j.LeaseToken = ""
					emailSaveJob(e, j)
					continue
				}
			}
			if j.Kind == app.EmailJobAssignment {
				m, _ := emailGet[app.EmailMail](e, "mail", j.TargetID)
				if m.ConversationID != "" || (!emailEvents(e) && emailEffectiveEntry(m) == "notification") {
					j.State = app.EmailJobSucceeded
					j.ErrorCode = "notification_routed"
					j.LeaseToken = ""
					emailSaveJob(e, j)
					continue
				}
			}
			if emailEvents(e) && emailAnalysisKind(j.Kind) {
				t, _ := emailGet[app.EmailAnalysisTarget](e, "target", j.Kind+":"+j.TargetID)
				if _, ok := t.Inputs["policy:"+EmailEventPolicyVersion]; !ok || (emailSummaryKind(j.Kind) && !emailHasSourceSummaryPolicy(t)) {
					if _, err := emailRequest(e, EmailJobRequest{Kind: j.Kind, TargetID: j.TargetID, Dependencies: []string{}}); err != nil {
						return app.EmailJob{}, false, err
					}
					j.State = app.EmailJobSucceeded
					j.ErrorCode = "superseded"
					j.LeaseToken = ""
					emailSaveJob(e, j)
					continue
				}
			}

			if emailAnalysisKind(j.Kind) {
				t, _ := emailGet[app.EmailAnalysisTarget](e, "target", j.Kind+":"+j.TargetID)
				if t.Generation != j.Generation || t.InputFingerprint != j.InputFingerprint || emailFingerprint(e, t.Inputs) != j.InputFingerprint {
					j.State = app.EmailJobSucceeded
					j.ErrorCode = "superseded"
					j.LeaseToken = ""
					emailSaveJob(e, j)
					continue
				}
			}
			if j.Attempt >= j.MaxAttempts {
				j.State = app.EmailJobFailed
				j.ErrorCode = "attempts_exhausted"
				emailFailureProjection(e, j)
				j.LeaseToken = ""
				emailPollFinish(e, &j)
				emailSaveJob(e, j)
				continue
			}
			j.Attempt++
			emailPollClaim(&j)
			if j.Kind == app.EmailJobDiscover {
				if j.RoundStartedAt.IsZero() || !j.RoundFinishedAt.Before(j.RoundStartedAt) {
					j.RoundStartedAt = postgresTime(now)
				}
			}
			j.State = app.EmailJobRunning
			j.LeaseToken = emailToken()
			j.LeaseExpiresAt = postgresTime(now.Add(duration))
			j.NextAttemptAt = j.LeaseExpiresAt
			j.UpdatedAt = e.now
			emailSaveJob(e, j)
			return j, true, e.err
		}
	}
	return app.EmailJob{}, false, e.err
}

// Claim runs under the owner's Store transaction/lock, making this check and
// the new lease atomic across workers (and across PostgreSQL clients). A live
// lease has a future NextAttemptAt, so it must not use the bounded due-job
// query or only inspect the requested kinds. Local jobs do not occupy a lane.
func emailMailboxBrowserBusy(e *emailEngine, mailboxID string, now time.Time) bool {
	query := emailRowsQuery{Kind: "job", Parent: mailboxID, State: app.EmailJobRunning, Limit: 100}
	for {
		jobs := emailList[app.EmailJob](e, query)
		for _, job := range jobs {
			if emailBrowserKind(job.Kind) && now.Before(job.LeaseExpiresAt) {
				return true
			}
		}
		if e.err != nil || len(jobs) < query.Limit {
			return false
		}
		last := jobs[len(jobs)-1]
		query.After = emailOrder(last.NextAttemptAt, last.ID)
	}
}

func emailRenew(e *emailEngine, c EmailJobRenew) (app.EmailJob, error) {
	j, ok := emailGet[app.EmailJob](e, "job", c.JobID)
	if !ok {
		return j, errEmailNotFound
	}
	if err := emailLeaseCheck(e, c.EmailJobLease, j.Kind, j.TargetID); err != nil {
		return j, err
	}
	duration := c.LeaseDuration
	if duration <= 0 || duration > 10*time.Minute {
		return j, errEmailInvalid
	}
	now := c.Now
	if now.IsZero() {
		now = e.now
	}
	j.LeaseExpiresAt = postgresTime(now.Add(duration))
	j.NextAttemptAt = j.LeaseExpiresAt
	j.UpdatedAt = e.now
	emailSaveJob(e, j)
	return j, e.err
}
func emailFinish(e *emailEngine, c EmailJobFinish) (app.EmailJob, error) {
	j, ok := emailGet[app.EmailJob](e, "job", c.JobID)
	if !ok {
		return j, errEmailNotFound
	}
	if err := emailLeaseCheck(e, c.EmailJobLease, j.Kind, j.TargetID); err != nil {
		return j, err
	}
	if c.ErrorCode == string(app.ToolErrorEmailBrowserBusy) {
		now := c.Now
		if now.IsZero() {
			now = e.now
		}
		if !emailBrowserKind(j.Kind) || !c.RetryAt.After(now) || c.RetryAt.After(now.Add(5*time.Second)) {
			return j, errEmailInvalid
		}
		// Resource contention is a scheduling yield, not a failed mailbox
		// attempt. Keep the round/refresh intent and frozen checkpoint, release
		// the lane, and preserve a bounded short deadline across restart.
		j.LeaseToken = ""
		j.LeaseExpiresAt = time.Time{}
		j.State = app.EmailJobRetryWait
		j.ErrorCode = ""
		j.Attempt = max(0, j.Attempt-1)
		j.NextAttemptAt = postgresTime(c.RetryAt)
		j.UpdatedAt = e.now
		emailSaveJob(e, j)
		return j, e.err
	}
	j.LeaseToken = ""
	j.LeaseExpiresAt = time.Time{}
	j.ErrorCode = c.ErrorCode
	j.UpdatedAt = e.now
	j.State = app.EmailJobSucceeded
	if c.ErrorCode != "" {
		j.State = app.EmailJobFailed
		if !c.RetryAt.IsZero() && j.Attempt < j.MaxAttempts {
			j.State = app.EmailJobRetryWait
			j.NextAttemptAt = postgresTime(c.RetryAt)
		}
	}
	emailFailureProjection(e, j)
	emailPollFinish(e, &j)
	if j.Kind == app.EmailJobDiscover && j.State != app.EmailJobRetryWait &&
		(j.ErrorCode != "" || j.State != app.EmailJobQueued || j.NextAttemptAt.After(e.now)) {
		j.RoundFinishedAt = e.now
	}
	emailSaveJob(e, j)
	return j, e.err
}

func emailLeaseInputs(e *emailEngine, l EmailJobLease, generation int64, fingerprint string) error {
	j, ok := emailGet[app.EmailJob](e, "job", l.JobID)
	if !ok {
		return errEmailNotFound
	}
	if j.Generation != generation || j.InputFingerprint != fingerprint {
		return errEmailConflict
	}
	return e.err
}

func emailFailureProjection(e *emailEngine, j app.EmailJob) {
	// Login expiry needs user action immediately, before retry exhaustion.
	if emailBrowserKind(j.Kind) && j.ErrorCode == string(app.ToolErrorEmailLoginRequired) {
		box, ok := emailGet[app.EmailMailbox](e, "mailbox", j.MailboxID)
		if ok && box.BindingGeneration == j.BindingGeneration {
			box.ErrorCode = j.ErrorCode
			box.UpdatedAt = e.now
			emailSaveMailbox(e, box)
		}
		return
	}
	if j.State != app.EmailJobFailed {
		return
	}
	if j.Kind == app.EmailJobDiscover {
		box, ok := emailGet[app.EmailMailbox](e, "mailbox", j.MailboxID)
		if ok && box.BindingGeneration == j.BindingGeneration {
			if box.ErrorCode != string(app.ToolErrorEmailLoginRequired) {
				box.ErrorCode = j.ErrorCode
			}
			box.UpdatedAt = e.now
			emailSaveMailbox(e, box)
		}
		return
	}

	if j.Kind == app.EmailJobClassification {
		m, ok := emailGet[app.EmailMail](e, "mail", j.TargetID)
		if ok && (m.Classification == nil || (m.Classification.Source != "manual" && m.Classification.Source != "rule")) {
			revision := int64(1)
			if m.Classification != nil {
				revision = m.Classification.Revision + 1
			}
			m.Classification = &app.EmailClassification{Category: "unknown", EffectiveEntry: "interaction", Source: "fallback", State: "failed", Revision: revision, ReasonCode: "classification_failed", Uncertainty: true, UpdatedAt: e.now}
			emailApplyRule(e, &m)
			if err := emailSaveClassification(e, m); err != nil {
				e.err = err
			}
		}
	}
	if emailAnalysisKind(j.Kind) {
		t, ok := emailGet[app.EmailAnalysisTarget](e, "target", j.Kind+":"+j.TargetID)
		if ok && t.Generation == j.Generation && t.InputFingerprint == j.InputFingerprint {
			t.State = app.EmailSummaryFailed
			emailPut(e, "target", t.Kind+":"+t.TargetID, t.Kind, t.TargetID, t.State, "", t.Kind+":"+t.TargetID, t)
			if containsEmail([]string{app.EmailJobMessageSummary, app.EmailJobConversationSummary}, t.Kind) {
				emailTouch(e, "summary:"+t.Kind+":"+t.TargetID)
			}
		}
		return
	}
	if j.Kind == app.EmailJobParse {
		m, err := emailMail(e, j.TargetID)
		if err != nil {
			e.err = err
			return
		}
		if m.RepresentationID == "" {
			m.ParseState = app.EmailParseFailed
		}
		emailSaveMail(e, m)
	}
}

func emailValidateDependency(e *emailEngine, kind, targetID, ref string) error {
	if len(ref) > 2048 {
		return errEmailInvalid
	}
	switch {
	case ref == "policy:"+EmailEventPolicyVersion || ref == EmailSourceSummaryPolicy:
	case strings.HasPrefix(ref, "source:"), strings.HasPrefix(ref, "mapping:"):
		_, err := emailMail(e, strings.SplitN(ref, ":", 2)[1])
		return err
	case strings.HasPrefix(ref, "members:"):
		if _, ok := emailGet[app.EmailConversation](e, "conversation", strings.TrimPrefix(ref, "members:")); !ok {
			return errEmailNotFound
		}
	case ref == "search":
		if kind == app.EmailJobMessageSummary || kind == app.EmailJobConversationSummary {
			return errEmailInvalid
		}
	case strings.HasPrefix(ref, "mail:"):
		if _, err := emailMail(e, strings.TrimPrefix(ref, "mail:")); err != nil {
			return err
		}
	case strings.HasPrefix(ref, "conversation:"):
		if _, ok := emailGet[app.EmailConversation](e, "conversation", strings.TrimPrefix(ref, "conversation:")); !ok {
			return errEmailNotFound
		}
	case strings.HasPrefix(ref, "reply:"):
		if strings.TrimPrefix(ref, "reply:") == "" {
			return errEmailInvalid
		}
	case strings.HasPrefix(ref, "thread:"):
		parts := strings.SplitN(ref, ":", 3)
		if len(parts) != 3 {
			return errEmailInvalid
		}
		if _, err := emailMailbox(e, parts[1]); err != nil {
			return err
		}
	case strings.HasPrefix(ref, "summary:"):
		parts := strings.SplitN(ref, ":", 3)
		if len(parts) != 3 || !containsEmail([]string{app.EmailJobMessageSummary, app.EmailJobConversationSummary}, parts[1]) {
			return errEmailInvalid
		}
		if kind == app.EmailJobMessageSummary || (kind == app.EmailJobConversationSummary && parts[1] != app.EmailJobMessageSummary) {
			return errEmailInvalid
		}
		if parts[1] == app.EmailJobMessageSummary {
			if _, err := emailMail(e, parts[2]); err != nil {
				return err
			}
		} else {
			if _, ok := emailGet[app.EmailConversation](e, "conversation", parts[2]); !ok {
				return errEmailNotFound
			}
		}
	default:
		return errEmailInvalid
	}
	return e.err
}
