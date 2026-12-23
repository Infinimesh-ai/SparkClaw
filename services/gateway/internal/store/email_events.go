package store

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

const EmailEventPolicyVersion = "email-management-v4-source-events"
const emailEventSuspended = "email_event_policy_suspended"

type EmailEventPolicy struct {
	Version     string    `json:"version"`
	ActivatedAt time.Time `json:"activated_at"`
}
type EmailManualAssignment struct {
	EmailCommand
	MailID, ConversationID, Title string
	ExpectedVersion               int64
}
type EmailConversationRename struct {
	EmailCommand
	ConversationID, Title string
	ExpectedVersion       int64
}
type EmailConversationDelete struct {
	EmailCommand
	ConversationID  string `json:"conversation_id"`
	ExpectedVersion int64  `json:"expected_version"`
}

// EmailMailsDelete removes single mails, whatever conversation they are in.
type EmailMailsDelete struct {
	EmailCommand
	MailIDs []string `json:"mail_ids"`
}
type EmailMailsDeleteResult struct {
	DeletedMails  int      `json:"deleted_mails"`
	ArtifactPaths []string `json:"artifact_paths,omitempty"`
}
type EmailConversationDeleteResult struct {
	ConversationID string   `json:"conversation_id"`
	DeletedMails   int      `json:"deleted_mails"`
	ArtifactPaths  []string `json:"artifact_paths,omitempty"`
}

func emailEvents(e *emailEngine) bool {
	p, ok := emailGet[EmailEventPolicy](e, "counter", "event_policy")
	if ok && p.Version != EmailEventPolicyVersion {
		e.err = errEmailConflict
	}
	return ok
}
func emailActivateEvents(e *emailEngine, c EmailCommand) (EmailEventPolicy, error) {
	p, ok := emailGet[EmailEventPolicy](e, "counter", "event_policy")
	if ok {
		if p.Version != EmailEventPolicyVersion {
			return p, errEmailConflict
		}
		return p, e.err
	}
	p = EmailEventPolicy{Version: EmailEventPolicyVersion, ActivatedAt: e.now}
	emailPut(e, "counter", "event_policy", "", "", "", "", "event_policy", p)
	return p, e.err
}
func emailDisabledAnalysis(kind string) bool {
	return kind == app.EmailJobRelationshipCheck
}

// Event conversations no longer have a generated overview. Language-specific
// presentations remain valid for individual mails so the conversation can
// render a summary in the owner's current UI language, including for mail that
// predates that language selection.
func emailEventDisablesJob(e *emailEngine, kind, targetID string) bool {
	if emailDisabledAnalysis(kind) {
		return true
	}
	if kind != app.EmailJobPresentation {
		return false
	}
	presentation, ok := emailGet[app.EmailLocalizedPresentation](e, "presentation", targetID)
	return !ok || presentation.TargetKind != "mail"
}

func emailRecountEvent(e *emailEngine, c *app.EmailConversation) {
	q := emailRowsQuery{Kind: "mail", Related: c.ID, Limit: 100}
	c.MemberCount = 0
	c.UnseenCount = 0
	c.Participants = nil
	c.MailboxIDs = nil
	for {
		rows := emailList[app.EmailMail](e, q)
		for _, m := range rows {
			c.MemberCount++
			if _, ok := emailGet[app.EmailViewReceipt](e, "view", m.ID); !ok {
				c.UnseenCount++
			}
			c.Participants = append(c.Participants, m.Participants...)
			c.MailboxIDs = append(c.MailboxIDs, m.MailboxID)
		}
		if len(rows) < q.Limit || e.err != nil {
			break
		}
		q.After = emailOrder(rows[len(rows)-1].SourceTime, rows[len(rows)-1].ID)
	}
	c.Participants = emailUnique(c.Participants)
	c.MailboxIDs = emailUnique(c.MailboxIDs)
}
func emailManualAssignment(e *emailEngine, c EmailManualAssignment) (app.EmailMail, error) {
	m, err := emailMail(e, c.MailID)
	if err != nil {
		return m, err
	}
	if !emailEvents(e) || m.InputVersion != c.ExpectedVersion {
		return m, errEmailConflict
	}
	if m.RepresentationID == "" && m.LocalSendID == "" {
		return m, errEmailInvalid
	}
	old := m.ConversationID
	var target app.EmailConversation
	if c.ConversationID == "" {
		title := strings.TrimSpace(c.Title)
		if title == "" || len(title) > 512 {
			return m, errEmailInvalid
		}
		target = app.EmailConversation{ID: emailID(e.owner, "event", c.CommandKey), OwnerID: e.owner, Title: title, TitleState: "ready", CreatedAt: e.now}
	} else {
		var ok bool
		target, ok = emailGet[app.EmailConversation](e, "conversation", c.ConversationID)
		if !ok {
			return m, errEmailNotFound
		}
	}
	if m.Verification != nil && m.Verification.Code != "" && strings.Contains(target.Title, m.Verification.Code) {
		return m, errEmailInvalid
	}
	m.ConversationID = target.ID
	m.AssignmentSource = "manual"
	m.AssignmentRevision++
	m.InputVersion++
	m.AssignmentState = app.EmailAssignmentAssigned
	emailSaveMail(e, m)
	for _, id := range emailUnique([]string{old, target.ID}) {
		var conv app.EmailConversation
		if id == target.ID {
			conv = target
		} else {
			conv, _ = emailGet[app.EmailConversation](e, "conversation", id)
		}
		emailRecountEvent(e, &conv)
		conv.MembershipVersion++
		conv.InputVersion++
		conv.UpdatedAt = e.now
		emailSaveConversation(e, conv)
		emailTouch(e, "members:"+id)
	}
	auditID := emailID("manual_assignment", c.CommandKey)
	emailPut(e, "decision", auditID, m.ID, m.ConversationID, "manual", "", emailOrder(e.now, auditID), struct {
		ID, MailID, PreviousConversationID, ConversationID, Source string
		Revision                                                   int64
		CreatedAt                                                  time.Time
	}{auditID, m.ID, old, m.ConversationID, "manual", m.AssignmentRevision, e.now})
	emailCounter(e, "assignment_epoch", true)
	emailTouch(e, "mapping:"+m.ID)
	emailTouch(e, "search")
	if m.MessageID != "" {
		emailTouch(e, "reply:"+m.MessageID)
	}
	return m, e.err
}
func emailRenameConversation(e *emailEngine, c EmailConversationRename) (app.EmailConversation, error) {
	conv, ok := emailGet[app.EmailConversation](e, "conversation", c.ConversationID)
	if !ok {
		return conv, errEmailNotFound
	}
	title := strings.TrimSpace(c.Title)
	if title == "" || len(title) > 512 {
		return conv, errEmailInvalid
	}
	if conv.InputVersion != c.ExpectedVersion {
		return conv, errEmailConflict
	}
	if title == conv.Title {
		return conv, e.err
	}
	q := emailRowsQuery{Kind: "mail", Related: conv.ID, Limit: 100}
	for {
		members := emailList[app.EmailMail](e, q)
		for _, m := range members {
			if m.Verification != nil && m.Verification.Code != "" && strings.Contains(title, m.Verification.Code) {
				return conv, errEmailInvalid
			}
		}
		if len(members) < q.Limit || e.err != nil {
			break
		}
		last := members[len(members)-1]
		q.After = emailOrder(last.SourceTime, last.ID)
	}
	if e.err != nil {
		return conv, e.err
	}
	before := conv.Title
	conv.Title = title
	conv.TitleState = "ready"
	conv.InputVersion++
	emailSaveConversation(e, conv)
	id := emailID("rename", c.CommandKey)
	emailPut(e, "decision", id, conv.ID, conv.ID, "manual", "", emailOrder(e.now, id), struct {
		ID, Before, After string
		CreatedAt         time.Time
	}{id, before, title, e.now})
	return conv, e.err
}

func emailDeleteConversation(e *emailEngine, c EmailConversationDelete) (EmailConversationDeleteResult, error) {
	out := EmailConversationDeleteResult{ConversationID: c.ConversationID}
	conv, ok := emailGet[app.EmailConversation](e, "conversation", c.ConversationID)
	if !ok {
		return out, errEmailNotFound
	}
	if conv.InputVersion != c.ExpectedVersion {
		return out, errEmailConflict
	}

	members := []app.EmailMail{}
	q := emailRowsQuery{Kind: "mail", Related: conv.ID, Limit: 100, IncludeSuperseded: true}
	for {
		page := emailList[app.EmailMail](e, q)
		members = append(members, page...)
		if e.err != nil || len(page) < q.Limit {
			break
		}
		last := page[len(page)-1]
		q.After = emailOrder(last.SourceTime, last.ID)
	}
	if e.err != nil {
		return out, e.err
	}

	drafts := []EmailDraft{}
	draftQuery := emailRowsQuery{Kind: "draft", Related: conv.ID, Limit: 100}
	for {
		rows, err := e.db.list(draftQuery)
		if err != nil {
			return out, err
		}
		for _, row := range rows {
			var draft EmailDraft
			if err := json.Unmarshal(row.Data, &draft); err != nil {
				return out, errors.Join(errEmailCorrupt, err)
			}
			if draft.State == "sending" || draft.State == "unknown" {
				return out, errEmailConflict
			}
			drafts = append(drafts, draft)
		}
		if len(rows) < draftQuery.Limit {
			break
		}
		draftQuery.After = rows[len(rows)-1].Sort
	}

	paths, err := emailRemoveMembers(e, members, drafts, []string{conv.ID})
	if err != nil {
		return EmailConversationDeleteResult{}, err
	}
	out.DeletedMails, out.ArtifactPaths = len(members), paths
	return out, nil
}

// emailDeleteMails removes the given mails and what was superseded by them. A
// conversation that loses all its members goes with them; another one is
// counted again. Ids the store does not know are not an error.
func emailDeleteMails(e *emailEngine, c EmailMailsDelete) (EmailMailsDeleteResult, error) {
	out := EmailMailsDeleteResult{}
	members, ids, boxes := []app.EmailMail{}, map[string]bool{}, map[string]bool{}
	for _, id := range emailUnique(c.MailIDs) {
		if mail, ok := emailGet[app.EmailMail](e, "mail", id); ok {
			members, ids[id], boxes[mail.MailboxID] = append(members, mail), true, true
		}
	}
	if e.err != nil || len(members) == 0 {
		return out, e.err
	}
	for box := range boxes {
		mails, err := emailCollect[app.EmailMail](e, emailRowsQuery{Kind: "mail", Parent: box, IncludeSuperseded: true, Limit: 100})
		if err != nil {
			return out, err
		}
		for _, mail := range mails {
			if !ids[mail.ID] && ids[mail.SupersededByMailID] {
				members, ids[mail.ID] = append(members, mail), true
			}
		}
	}
	touched := map[string]bool{}
	for _, mail := range members {
		if mail.ConversationID != "" {
			touched[mail.ConversationID] = true
		}
	}
	emptied, kept := map[string]bool{}, []string{}
	for id := range touched {
		mails, err := emailCollect[app.EmailMail](e, emailRowsQuery{Kind: "mail", Related: id, IncludeSuperseded: true, Limit: 100})
		if err != nil {
			return out, err
		}
		emptied[id] = true
		for _, mail := range mails {
			emptied[id] = emptied[id] && ids[mail.ID]
		}
		if !emptied[id] {
			delete(emptied, id)
			kept = append(kept, id)
		}
	}
	all, err := emailCollect[EmailDraft](e, emailRowsQuery{Kind: "draft", Limit: 100})
	if err != nil {
		return out, err
	}
	drafts := []EmailDraft{}
	for _, draft := range all {
		if !ids[draft.ReplyMailID] && !emptied[draft.ConversationID] {
			continue
		}
		if draft.State == "sending" || draft.State == "unknown" {
			return out, errEmailConflict
		}
		drafts = append(drafts, draft)
	}
	gone := []string{}
	for id := range emptied {
		gone = append(gone, id)
	}
	if out.ArtifactPaths, err = emailRemoveMembers(e, members, drafts, gone); err != nil {
		return EmailMailsDeleteResult{}, err
	}
	for _, id := range kept {
		conv, ok := emailGet[app.EmailConversation](e, "conversation", id)
		if !ok {
			continue
		}
		emailRecountEvent(e, &conv)
		conv.MembershipVersion++
		conv.InputVersion++
		conv.UpdatedAt = e.now
		emailSaveConversation(e, conv)
		emailTouch(e, "members:"+id)
	}
	out.DeletedMails = len(members)
	return out, e.err
}

func emailCollect[T any](e *emailEngine, q emailRowsQuery) ([]T, error) {
	rows, err := emailCollectRows(e, q)
	if err != nil {
		return nil, err
	}
	out := make([]T, 0, len(rows))
	for _, row := range rows {
		var value T
		if err := json.Unmarshal(row.Data, &value); err != nil {
			return nil, errors.Join(errEmailCorrupt, err)
		}
		out = append(out, value)
	}
	return out, nil
}

// emailRemoveMembers deletes mails with everything derived from them, the given
// drafts and the given conversations, and returns the artifacts left on disk.
func emailRemoveMembers(e *emailEngine, members []app.EmailMail, drafts []EmailDraft, conversations []string) ([]string, error) {
	ids := map[string]bool{}
	for _, id := range conversations {
		ids[id] = true
	}
	artifactPaths := map[string]bool{}
	collectArtifacts := func(data []byte) error {
		var artifact struct {
			InputPath  string `json:"input_path"`
			OutputPath string `json:"output_path"`
		}
		if err := json.Unmarshal(data, &artifact); err != nil {
			return errors.Join(errEmailCorrupt, err)
		}
		for _, artifactPath := range []string{artifact.InputPath, artifact.OutputPath} {
			if artifactPath != "" {
				artifactPaths[artifactPath] = true
			}
		}
		return nil
	}
	for _, mail := range members {
		ids[mail.ID] = true
		if mail.RepresentationID != "" {
			rows, err := emailCollectRows(e, emailRowsQuery{Kind: "render_preview", Parent: mail.RepresentationID, Limit: 100})
			if err != nil {
				return nil, err
			}
			for _, row := range rows {
				var preview app.EmailRenderPreview
				if err := json.Unmarshal(row.Data, &preview); err != nil {
					return nil, errors.Join(errEmailCorrupt, err)
				}
				if preview.ArtifactPath != "" {
					artifactPaths[preview.ArtifactPath] = true
				}
			}
		}
		if mail.Classification != nil {
			for _, artifactPath := range []string{mail.Classification.InputPath, mail.Classification.OutputPath} {
				if artifactPath != "" {
					artifactPaths[artifactPath] = true
				}
			}
		}
	}
	presentationIDs := map[string]bool{}
	concernIDs := map[string]bool{}
	analysisTargetIDs := map[string]bool{}
	for targetID := range ids {
		rows, err := emailCollectRows(e, emailRowsQuery{Kind: "presentation", Related: targetID, Limit: 100})
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			presentationIDs[row.ID] = true
		}
		for _, kind := range []string{"decision", "concern", "summary"} {
			for _, query := range []emailRowsQuery{{Kind: kind, Parent: targetID, Limit: 100}, {Kind: kind, Related: targetID, Limit: 100}} {
				rows, err := emailCollectRows(e, query)
				if err != nil {
					return nil, err
				}
				for _, row := range rows {
					if err := collectArtifacts(row.Data); err != nil {
						return nil, err
					}
				}
			}
		}
		for _, query := range []emailRowsQuery{{Kind: "concern", Parent: targetID, Limit: 100}, {Kind: "target", Related: targetID, Limit: 100}} {
			rows, err := emailCollectRows(e, query)
			if err != nil {
				return nil, err
			}
			for _, row := range rows {
				if row.Kind == "concern" {
					concernIDs[row.ID] = true
				} else {
					analysisTargetIDs[row.ID] = true
				}
			}
		}
	}
	for concernID := range concernIDs {
		emailDeleteRows(e, emailRowsQuery{Kind: "concern_link", Related: concernID, Limit: 100})
	}
	for targetID := range analysisTargetIDs {
		emailDeleteRows(e, emailRowsQuery{Kind: "dependency", Related: targetID, Limit: 100})
	}

	// Drafts contain reply bodies and recipients, so they are part of the
	// conversation rather than durable global history.
	for _, draft := range drafts {
		emailDeleteRows(e, emailRowsQuery{Kind: "send_snapshot", Parent: draft.ID, Limit: 100})
		emailDelete(e, "draft", draft.ID)
	}

	for _, mail := range members {
		for _, pair := range [][2]string{{"capture", mail.CaptureID}, {"representation", mail.RepresentationID}, {"context", mail.ContextID}, {"view", mail.ID}} {
			if pair[1] != "" {
				emailDelete(e, pair[0], pair[1])
			}
		}
		for _, kind := range []string{"capture", "representation", "render_preview", "context", "sync_failure", "decision", "concern", "summary", "presentation", "target"} {
			emailDeleteRows(e, emailRowsQuery{Kind: kind, Parent: mail.ID, Limit: 100})
			emailDeleteRows(e, emailRowsQuery{Kind: kind, Related: mail.ID, Limit: 100})
		}
		emailDelete(e, "mail", mail.ID)
	}

	// Conversation projections and audit/analysis rows must not retain message
	// bodies or generated summaries after the user removes the conversation.
	for _, id := range conversations {
		for _, kind := range []string{"decision", "concern", "concern_link", "summary", "presentation", "target"} {
			emailDeleteRows(e, emailRowsQuery{Kind: kind, Parent: id, Limit: 100})
			emailDeleteRows(e, emailRowsQuery{Kind: kind, Related: id, Limit: 100})
		}
	}

	// Jobs address source targets through their JSON payload instead of a row
	// index. Scan the owner-bounded job set and remove only jobs for this scope.
	jobQuery := emailRowsQuery{Kind: "job", Limit: 100}
	for {
		rows, err := e.db.list(jobQuery)
		if err != nil {
			return nil, err
		}
		if len(rows) == 0 {
			break
		}
		for _, row := range rows {
			var job app.EmailJob
			if err := json.Unmarshal(row.Data, &job); err != nil {
				return nil, errors.Join(errEmailCorrupt, err)
			}
			if ids[job.TargetID] || presentationIDs[job.TargetID] {
				emailDelete(e, "job", row.ID)
			}
		}
		if len(rows) < jobQuery.Limit {
			break
		}
		jobQuery.After = rows[len(rows)-1].Sort
	}

	// Delete analysis dependencies that point at removed target records, plus
	// pending refresh intents and version references for the removed sources.
	for targetID := range ids {
		for _, ref := range []string{"mail:" + targetID, "source:" + targetID, "mapping:" + targetID, "conversation:" + targetID, "members:" + targetID, "summary:" + app.EmailJobMessageSummary + ":" + targetID, "summary:" + app.EmailJobConversationSummary + ":" + targetID} {
			emailDeleteRows(e, emailRowsQuery{Kind: "dependency", Parent: ref, Limit: 100})
			emailDeleteRows(e, emailRowsQuery{Kind: "refresh", Parent: ref, Limit: 100})
			emailDelete(e, "reference", ref)
		}
	}
	for presentationID := range presentationIDs {
		emailDelete(e, "presentation", presentationID)
	}
	// Catch dependencies indexed by analysis target ID after the targets above
	// have been removed.
	for _, kind := range []string{app.EmailJobClassification, app.EmailJobMessageSummary, app.EmailJobConversationSummary, app.EmailJobAssignment, app.EmailJobRelationshipCheck} {
		for targetID := range ids {
			emailDeleteRows(e, emailRowsQuery{Kind: "dependency", Related: kind + ":" + targetID, Limit: 100})
		}
	}

	for _, id := range conversations {
		emailDelete(e, "conversation", id)
	}
	if e.err != nil {
		return nil, e.err
	}
	var paths []string
	for artifactPath := range artifactPaths {
		paths = append(paths, artifactPath)
	}
	sort.Strings(paths)
	return paths, nil
}

func emailDeleteRows(e *emailEngine, q emailRowsQuery) {
	if e.err != nil {
		return
	}
	if q.Limit <= 0 {
		q.Limit = 100
	}
	for {
		rows, err := e.db.list(q)
		if err != nil {
			e.err = err
			return
		}
		for _, row := range rows {
			emailDelete(e, row.Kind, row.ID)
		}
		if e.err != nil || len(rows) < q.Limit {
			return
		}
	}
}

func emailCollectRows(e *emailEngine, q emailRowsQuery) ([]EmailRecord, error) {
	if q.Limit <= 0 {
		q.Limit = 100
	}
	out := []EmailRecord{}
	for {
		rows, err := e.db.list(q)
		if err != nil {
			return nil, err
		}
		out = append(out, rows...)
		if len(rows) < q.Limit {
			return out, nil
		}
		q.After = rows[len(rows)-1].Sort
	}
}

func EmailProviderThreadID(mailboxID, providerThreadID string) string {
	return emailID(mailboxID, providerThreadID)
}

// EmailMailID is the Store identity of a provider message in one mailbox, the
// same identity discovery admission and page captures use.
func EmailMailID(ownerID, mailboxID, providerMessageID string) string {
	return emailID(normalizeConnectorOwner(ownerID), mailboxID, providerMessageID)
}
