package goals

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/goal"
)

// List returns the owner's live goals.
func (s *Service) List(ctx context.Context, ownerID string) ([]goal.Doc, error) {
	return s.store.ListGoals(ctx, ownerID)
}

// Updates returns the goals that have something new for the owner: an
// unread record or digest, a question, a decision or exhausted quota.
func (s *Service) Updates(ctx context.Context, ownerID string) ([]goal.Doc, error) {
	docs, err := s.store.ListGoals(ctx, ownerID)
	if err != nil {
		return nil, err
	}
	out := []goal.Doc{}
	for _, d := range docs {
		g := d.Goal
		if g.UnreadRecordID != "" || g.UnreadDigestID != "" || d.NeedsInput() || d.Awaiting() || g.Flags.QuotaExhausted {
			out = append(out, d)
		}
	}
	return out, nil
}

// RecordPage is one page of a goal's records, newest first.
type RecordPage struct {
	Doc     goal.Doc
	Records []goal.Record
	// NextBeforeSeq is the cursor of the next page; 0 when there is none.
	NextBeforeSeq int64
}

// Records pages a goal's records, newest first; beforeSeq is the cursor
// (design 5.7).
func (s *Service) Records(ctx context.Context, ownerID, id string, beforeSeq int64, pageLimit int) (RecordPage, error) {
	doc, err := s.Get(ctx, ownerID, id)
	if err != nil {
		return RecordPage{}, err
	}
	n := limit(pageLimit, 20, 50)
	records, err := s.store.ListGoalRecords(ctx, ownerID, doc.Goal.ID, beforeSeq, n+1)
	if err != nil {
		return RecordPage{}, err
	}
	var next int64
	if len(records) > n {
		records = records[:n]
		next = records[n-1].Seq
	}
	return RecordPage{Doc: doc, Records: records, NextBeforeSeq: next}, nil
}

// DigestPage is one page of a goal's digests, newest first.
type DigestPage struct {
	Digests []goal.Digest
	// NextBefore is the cursor of the next page; 0 when there is none.
	NextBefore int64
}

// Digests pages a goal's digests, newest first; before is the to_seq of
// the last digest seen.
func (s *Service) Digests(ctx context.Context, ownerID, id string, before int64, pageLimit int) (DigestPage, error) {
	doc, err := s.Get(ctx, ownerID, id)
	if err != nil {
		return DigestPage{}, err
	}
	n := limit(pageLimit, 10, 50)
	digests, err := s.store.ListGoalDigests(ctx, ownerID, doc.Goal.ID, before, n+1)
	if err != nil {
		return DigestPage{}, err
	}
	var next int64
	if len(digests) > n {
		digests = digests[:n]
		next = digests[n-1].ToSeq
	}
	return DigestPage{Digests: digests, NextBefore: next}, nil
}

// AnswerResult is the result of answering a goal question: a proposal is
// answered at once and Doc is the goal after it; any other question starts
// an answer run.
type AnswerResult struct {
	Doc *goal.Doc
	Run Run
}

// Answer answers one open question of the goal with text, or with option
// when text is empty.
func (s *Service) Answer(ctx context.Context, caller Caller, id, questionID, option, text string) (AnswerResult, error) {
	doc, err := s.Get(ctx, caller.OwnerID, id)
	if err != nil {
		return AnswerResult{}, err
	}
	q, ok := doc.Question(strings.TrimSpace(questionID))
	if !ok {
		return AnswerResult{}, goal.ErrNotFound
	}
	if q.State != goal.QuestionOpen {
		return AnswerResult{}, goal.ErrStateConflict
	}
	answer := strings.TrimSpace(text)
	if answer == "" {
		answer = strings.TrimSpace(option)
	}
	if answer == "" || len([]rune(answer)) > 500 {
		return AnswerResult{}, goal.ErrInvalid
	}
	if doc.Goal.Flags.Moved {
		return AnswerResult{}, goal.ErrStateConflict
	}
	if q.Proposal != nil {
		// A proposal is answered without the model (design 4.13).
		if _, err := agent.AnswerGoalProposal(ctx, s.store, s.reviewQueue(s.store), caller.OwnerID, doc.Goal.ID, q.ID, answer, ""); err != nil {
			return AnswerResult{}, err
		}
		if doc, err = s.Get(ctx, caller.OwnerID, doc.Goal.ID); err != nil {
			return AnswerResult{}, err
		}
		if doc, err = s.syncReminder(ctx, s.store, caller.OwnerID, doc); err != nil {
			return AnswerResult{}, err
		}
		return AnswerResult{Doc: &doc}, nil
	}
	action := agent.GoalAction{Operation: goal.OperationAnswer, Trigger: goal.TriggerAnswer, QuestionID: q.ID, Answer: answer}
	run, err := s.actionRun(ctx, caller, s.store, doc, action, answer)
	if err != nil {
		return AnswerResult{}, err
	}
	return AnswerResult{Run: run}, nil
}

// Dismiss closes one open question without an answer.
func (s *Service) Dismiss(ctx context.Context, ownerID, id, questionID string) (goal.Doc, error) {
	return s.apply(ctx, ownerID, id, func(d goal.Doc) (goal.Change, error) {
		return goal.Dismiss(d, strings.TrimSpace(questionID), time.Now())
	})
}

// Review queues a manual review of the goal.
func (s *Service) Review(ctx context.Context, ownerID, id string) error {
	doc, err := s.Get(ctx, ownerID, id)
	if err != nil {
		return err
	}
	if doc.Goal.State == goal.StateSettingUp {
		return goal.ErrStateConflict
	}
	return s.queueReview(ctx, s.store, ownerID, doc.Goal.ID, goal.ReviewManual)
}

// Export is the goal with its newest 1000 records as Markdown.
func (s *Service) Export(ctx context.Context, ownerID, id string) (string, error) {
	doc, err := s.Get(ctx, ownerID, id)
	if err != nil {
		return "", err
	}
	records, err := s.store.ListGoalRecords(ctx, ownerID, doc.Goal.ID, 0, 1000)
	if err != nil {
		return "", err
	}
	return goal.ExportMarkdown(doc, records, Location(doc.Goal)), nil
}

// Templates are the goal templates of a category; the language defaults
// to Chinese.
func Templates(category, language string) []goal.Template {
	if language == "" {
		language = "zh"
	}
	return goal.Templates(category, language)
}

// Metrics is the metric series of the goal's newest records.
func (s *Service) Metrics(ctx context.Context, ownerID, id string, recordLimit int) ([]goal.Series, error) {
	doc, err := s.Get(ctx, ownerID, id)
	if err != nil {
		return nil, err
	}
	records, err := s.store.ListGoalRecords(ctx, ownerID, doc.Goal.ID, 0, limit(recordLimit, 30, 365))
	if err != nil {
		return nil, err
	}
	return goal.MetricSeries(records), nil
}

// CreateInput is a new goal asked for by the owner.
type CreateInput struct {
	Category string
	// CategoryAuto: the owner did not choose the category; setup does.
	CategoryAuto bool
	Request      string
	ParentID     string
}

// Create creates a goal in setup on the caller's device. Setup starts at
// once: the owner's request is the first message of the goal conversation
// (design 4.2).
func (s *Service) Create(ctx context.Context, caller Caller, input CreateInput) (goal.Doc, Run, error) {
	if input.ParentID != "" {
		if _, err := s.Get(ctx, caller.OwnerID, input.ParentID); err != nil {
			return goal.Doc{}, Run{}, err
		}
	}
	workspace := s.Workspace(ctx, caller.OwnerID)
	g, err := goal.NewGoal(goal.NewGoalInput{OwnerID: caller.OwnerID, Workspace: workspace, DeviceID: caller.DeviceID, Category: input.Category, CategoryAuto: input.CategoryAuto, Request: input.Request, ParentID: input.ParentID}, time.Now())
	if err != nil {
		return goal.Doc{}, Run{}, err
	}
	doc, err := s.store.ApplyGoalChange(ctx, caller.OwnerID, goal.Change{Create: true, Goal: g})
	if err != nil {
		return goal.Doc{}, Run{}, err
	}
	run, err := s.triggerRun(ctx, caller, s.store, doc, goal.OperationCreate, goal.TriggerSetup, input.Request)
	if err != nil {
		return goal.Doc{}, Run{}, err
	}
	if fresh, found, err := s.store.GetGoal(ctx, caller.OwnerID, doc.Goal.ID, 10); err == nil && found {
		doc = fresh
	}
	return doc, run, nil
}

// Confirm ends the setup of a goal: it becomes active, gets its check
// reminder, and the first check runs now (design 4.2). The run id is empty
// when a run was already in progress.
func (s *Service) Confirm(ctx context.Context, caller Caller, id string) (goal.Doc, Run, error) {
	doc, err := s.Get(ctx, caller.OwnerID, id)
	if err != nil {
		return goal.Doc{}, Run{}, err
	}
	if doc.Goal.State != goal.StateSettingUp {
		return goal.Doc{}, Run{}, goal.ErrStateConflict
	}
	sessionID, doc, err := s.session(ctx, s.store, caller.OwnerID, caller.DeviceID, doc, false)
	if err != nil {
		return goal.Doc{}, Run{}, err
	}
	if doc, err = s.apply(ctx, caller.OwnerID, doc.Goal.ID, func(d goal.Doc) (goal.Change, error) { return goal.Transition(d, goal.StateActive, time.Now()) }); err != nil {
		return goal.Doc{}, Run{}, err
	}
	if doc, err = s.syncReminder(ctx, s.store, caller.OwnerID, doc); err != nil {
		return goal.Doc{}, Run{}, err
	}
	run, err := s.triggerRun(ctx, caller, s.store, doc, goal.OperationUpdate, goal.TriggerSetup, "")
	if err != nil && !errors.Is(err, goal.ErrRunning) {
		return goal.Doc{}, Run{}, err
	}
	return doc, Run{RunID: run.RunID, SessionID: sessionID}, nil
}

// Patch writes the owner's edit directly with an adjusted record (design
// 4.12); a new time or cadence moves the check reminder.
func (s *Service) Patch(ctx context.Context, ownerID, id string, input goal.PatchInput) (goal.Doc, error) {
	doc, err := s.apply(ctx, ownerID, id, func(d goal.Doc) (goal.Change, error) { return goal.Patch(d, input, "", time.Now()) })
	if err != nil {
		return goal.Doc{}, err
	}
	if input.DailyTime != nil || input.Cadence != nil {
		return s.syncReminder(ctx, s.store, ownerID, doc)
	}
	return doc, nil
}

// PutNote adds or edits one note of the goal.
func (s *Service) PutNote(ctx context.Context, ownerID, id, noteID, text, kind string) (goal.Doc, goal.Note, error) {
	var note goal.Note
	doc, err := s.apply(ctx, ownerID, id, func(d goal.Doc) (goal.Change, error) {
		change, n, err := goal.PutNote(d, noteID, text, kind, time.Now())
		note = n
		return change, err
	})
	return doc, note, err
}

// DeleteNote deletes one note of the goal.
func (s *Service) DeleteNote(ctx context.Context, ownerID, id, noteID string) (goal.Doc, error) {
	return s.apply(ctx, ownerID, id, func(d goal.Doc) (goal.Change, error) { return goal.DeleteNote(d, noteID, time.Now()) })
}

// DeleteRecord deletes one record of the goal.
func (s *Service) DeleteRecord(ctx context.Context, ownerID, id, recordID string) (goal.Doc, error) {
	records, err := s.store.ListGoalRecords(ctx, ownerID, strings.TrimSpace(id), 0, 1000)
	if err != nil {
		return goal.Doc{}, err
	}
	exists := false
	for _, r := range records {
		exists = exists || r.ID == recordID
	}
	return s.apply(ctx, ownerID, id, func(d goal.Doc) (goal.Change, error) { return goal.DeleteRecord(d, recordID, exists, time.Now()) })
}

// Discuss sends the owner's message into the goal's conversation; during
// setup it continues the setup.
func (s *Service) Discuss(ctx context.Context, caller Caller, id, clientMessageID, content string) (Run, error) {
	doc, err := s.Get(ctx, caller.OwnerID, id)
	if err != nil {
		return Run{}, err
	}
	if strings.TrimSpace(content) == "" || strings.TrimSpace(clientMessageID) == "" {
		return Run{}, goal.ErrInvalid
	}
	if doc.Goal.Flags.Moved {
		return Run{}, goal.ErrStateConflict
	}
	sessionID, doc, err := s.session(ctx, s.store, caller.OwnerID, caller.DeviceID, doc, false)
	if err != nil {
		return Run{}, err
	}
	operation := goal.OperationDiscuss
	if doc.Goal.State == goal.StateSettingUp {
		operation = goal.OperationCreate
	}
	runID, err := s.host.Send(ctx, caller, sessionID, clientMessageID, content, agent.GoalAction{GoalID: doc.Goal.ID, Operation: operation, Trigger: goal.TriggerDiscuss})
	if err != nil {
		return Run{}, err
	}
	return Run{RunID: runID, SessionID: sessionID}, nil
}

// Session returns the goal's current conversation; fresh starts a new one,
// and the old conversation's points are kept in the notes.
func (s *Service) Session(ctx context.Context, caller Caller, id string, fresh bool) (string, error) {
	doc, err := s.Get(ctx, caller.OwnerID, id)
	if err != nil {
		return "", err
	}
	if doc.Goal.Flags.Moved {
		return "", goal.ErrStateConflict
	}
	previous := doc.Goal.CurrentSessionID
	if fresh && s.Running(doc) {
		return "", goal.ErrRunning
	}
	sessionID, _, err := s.session(ctx, s.store, caller.OwnerID, caller.DeviceID, doc, fresh)
	if err != nil {
		return "", err
	}
	if fresh && previous != "" && previous != sessionID {
		_, _ = s.SessionLeaving(ctx, caller.OwnerID, previous, false)
	}
	return sessionID, nil
}

// RunNow runs an active goal's check now.
func (s *Service) RunNow(ctx context.Context, caller Caller, id string) (Run, error) {
	doc, err := s.Get(ctx, caller.OwnerID, id)
	if err != nil {
		return Run{}, err
	}
	if doc.Goal.State != goal.StateActive {
		return Run{}, goal.ErrStateConflict
	}
	return s.triggerRun(ctx, caller, s.store, doc, goal.OperationUpdate, goal.TriggerManual, "")
}

// Transition moves the goal to state to and keeps its check reminder in
// step.
func (s *Service) Transition(ctx context.Context, ownerID, id, to string) (goal.Doc, error) {
	doc, err := s.apply(ctx, ownerID, id, func(d goal.Doc) (goal.Change, error) { return goal.Transition(d, to, time.Now()) })
	if err != nil {
		return goal.Doc{}, err
	}
	return s.syncReminder(ctx, s.store, ownerID, doc)
}

// Complete ends a goal. Every goal can end; the closing review writes the
// digest, then the 已结束 record (design 4.8).
func (s *Service) Complete(ctx context.Context, ownerID, id string) (goal.Doc, error) {
	doc, err := s.apply(ctx, ownerID, id, func(d goal.Doc) (goal.Change, error) {
		change, err := goal.BeginClose(d, time.Now())
		if err != nil || d.Unreviewed > 0 {
			return change, err
		}
		// Nothing to summarise: finish at once.
		return goal.FinishCloseOn(change, d, true, time.Now()), nil
	})
	if err != nil {
		return goal.Doc{}, err
	}
	if doc.Goal.Flags.Closing {
		if err := s.queueReview(ctx, s.store, ownerID, doc.Goal.ID, goal.ReviewClose); err != nil {
			if doc, err = s.apply(ctx, ownerID, doc.Goal.ID, func(d goal.Doc) (goal.Change, error) { return goal.FinishClose(d, false, time.Now()), nil }); err != nil {
				return goal.Doc{}, err
			}
		} else if fresh, err := s.Get(ctx, ownerID, doc.Goal.ID); err == nil {
			doc = fresh
		}
	}
	return s.syncReminder(ctx, s.store, ownerID, doc)
}

// MarkRead marks one record of the goal read.
func (s *Service) MarkRead(ctx context.Context, ownerID, id, recordID string) (goal.Doc, error) {
	return s.apply(ctx, ownerID, id, func(d goal.Doc) (goal.Change, error) {
		change, _ := goal.MarkRead(d, recordID, time.Now())
		return change, nil
	})
}

// Delete deletes a goal: its check reminder is cancelled and, when
// deleteSessions, its conversations are deleted. The goal is purged after
// goal.DeletedRetention.
func (s *Service) Delete(ctx context.Context, ownerID, id string, deleteSessions bool) (goal.Doc, error) {
	doc, err := s.Get(ctx, ownerID, id)
	if err != nil {
		return goal.Doc{}, err
	}
	if s.Running(doc) {
		return goal.Doc{}, goal.ErrRunning
	}
	sessions := doc.Sessions
	if doc, err = s.apply(ctx, ownerID, doc.Goal.ID, func(d goal.Doc) (goal.Change, error) { return goal.Delete(d, deleteSessions, time.Now()) }); err != nil {
		return goal.Doc{}, err
	}
	s.cancelReminder(ctx, ownerID, doc.Goal.ReminderID)
	if deleteSessions {
		for _, l := range sessions {
			if l.State != goal.SessionDeleted {
				_ = s.host.DeleteConversation(ctx, l.SessionID)
			}
		}
	}
	return doc, nil
}
