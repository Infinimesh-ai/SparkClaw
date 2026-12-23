package goals

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/goal"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
)

// ---------- conversations and runs ----------

// session returns the goal's current conversation, creating one on the
// goal's device when there is none or fresh is asked.
func (s *Service) session(ctx context.Context, repo store.GoalRepository, ownerID, deviceID string, doc goal.Doc, fresh bool) (string, goal.Doc, error) {
	if deviceID == "" {
		deviceID = doc.Goal.DeviceID
	}
	if !fresh && doc.Goal.CurrentSessionID != "" {
		if sess, ok, err := s.store.GetSession(ctx, doc.Goal.CurrentSessionID); err == nil && ok && !sess.Hidden {
			// A conversation is seen only by the device it was created on;
			// after the phone is bound again the goal moves to the new one.
			if header, found, err := s.store.SessionHeader(ctx, sess.ID); err != nil || !found || header.OriginDeviceID == deviceID || deviceID == "" {
				return sess.ID, doc, nil
			}
		}
	}
	workspace := doc.Goal.Workspace
	if workspace == "" {
		if profile, found, err := s.store.GetOwnerProfileByID(ctx, ownerID); err == nil && found {
			workspace = profile.WorkspaceRoot
		}
	}
	sess, err := s.store.CreateDeviceSession(ctx, goal.Truncate(doc.Goal.Title, 40), ownerID, workspace, deviceID)
	if err != nil {
		return "", doc, err
	}
	doc, err = agent.UpdateGoalDoc(ctx, repo, ownerID, doc.Goal.ID, func(d goal.Doc) (goal.Change, error) {
		change := goal.LinkSession(d, sess.ID, time.Now())
		change.Goal.DeviceID = deviceID
		return change, nil
	})
	return sess.ID, doc, err
}

// triggerRun starts a check or setup turn that has no owner text: its
// trigger label is written as the owner's message (5.2).
func (s *Service) triggerRun(ctx context.Context, caller Caller, repo store.GoalRepository, doc goal.Doc, operation, trigger, content string) (Run, error) {
	if doc.Goal.Flags.Moved {
		return Run{}, goal.ErrStateConflict
	}
	if s.Running(doc) {
		return Run{}, goal.ErrRunning
	}
	sessionID, doc, err := s.session(ctx, repo, caller.OwnerID, caller.DeviceID, doc, false)
	if err != nil {
		return Run{}, err
	}
	if content == "" {
		content = goal.TriggerLabel(trigger, doc.Goal.Language, localNow(doc.Goal))
	}
	runID, err := s.host.Send(ctx, caller, sessionID, goal.NewID("goalmsg"), content, agent.GoalAction{GoalID: doc.Goal.ID, Operation: operation, Trigger: trigger})
	return Run{RunID: runID, SessionID: sessionID}, err
}

// actionRun starts a goal action with content as the owner's message.
func (s *Service) actionRun(ctx context.Context, caller Caller, repo store.GoalRepository, doc goal.Doc, action agent.GoalAction, content string) (Run, error) {
	if doc.Goal.Flags.Moved {
		return Run{}, goal.ErrStateConflict
	}
	if s.Running(doc) {
		return Run{}, goal.ErrRunning
	}
	sessionID, doc, err := s.session(ctx, repo, caller.OwnerID, caller.DeviceID, doc, false)
	if err != nil {
		return Run{}, err
	}
	action.GoalID = doc.Goal.ID
	runID, err := s.host.Send(ctx, caller, sessionID, goal.NewID("goalmsg"), content, action)
	return Run{RunID: runID, SessionID: sessionID}, err
}

// RunScheduledCheck runs a goal's daily check for the reminder scheduler:
// GoalAction{update, schedule} in the goal's current conversation, on the
// goal's device. Paused, finished and deleted goals are skipped.
func (s *Service) RunScheduledCheck(ctx context.Context, ownerID, goalID string) error {
	doc, found, err := s.store.GetGoal(ctx, ownerID, goalID, 1)
	if err != nil {
		return err
	}
	if !found || doc.Goal.State != goal.StateActive || doc.Goal.Flags.Moved {
		return nil
	}
	caller := Caller{OwnerID: ownerID, DeviceID: doc.Goal.DeviceID}
	_, err = s.triggerRun(ctx, caller, s.store, doc, goal.OperationUpdate, goal.TriggerSchedule, "")
	if errors.Is(err, goal.ErrRunning) {
		return nil
	}
	return err
}

// RunScheduledReview runs a goal's review for its one-off review reminder
// (design 5.6): GoalAction{review} in the goal's current conversation. A
// review that finds the goal busy is put off two minutes.
func (s *Service) RunScheduledReview(ctx context.Context, ownerID, goalID, trigger string) error {
	doc, found, err := s.store.GetGoal(ctx, ownerID, goalID, 1)
	if err != nil {
		return err
	}
	if !found || !doc.Goal.Live() || doc.Goal.State == goal.StateSettingUp || doc.Goal.Flags.Moved {
		return nil
	}
	caller := Caller{OwnerID: ownerID, DeviceID: doc.Goal.DeviceID}
	content := goal.TriggerLabel(goal.TriggerReview, doc.Goal.Language, localNow(doc.Goal))
	_, err = s.actionRun(ctx, caller, s.store, doc, agent.GoalAction{Operation: goal.OperationReview, Trigger: goal.TriggerReview, Review: trigger}, content)
	if errors.Is(err, goal.ErrRunning) {
		return s.saveReviewReminder(ctx, s.store, ownerID, doc, trigger, time.Now().UTC().Add(2*time.Minute))
	}
	return err
}

// queueReview queues one review of the goal: the review flag and a hidden
// one-off reminder due now. A review already queued is not queued again,
// except a closing review.
func (s *Service) queueReview(ctx context.Context, repo store.GoalRepository, ownerID, goalID, trigger string) error {
	already := false
	doc, err := agent.UpdateGoalDoc(ctx, repo, ownerID, goalID, func(d goal.Doc) (goal.Change, error) {
		if d.Goal.Flags.Moved {
			return goal.Change{}, goal.ErrStateConflict
		}
		change := goal.Base(d, time.Now())
		already = d.Goal.Flags.ReviewQueued
		change.Goal.Flags.ReviewQueued = true
		return change, nil
	})
	if err != nil {
		return err
	}
	if already && trigger != goal.ReviewClose {
		return nil
	}
	if err := s.saveReviewReminder(ctx, repo, ownerID, doc, trigger, time.Now().UTC()); err != nil {
		_ = agent.UpdateGoal(context.WithoutCancel(ctx), repo, ownerID, goalID, func(d goal.Doc) (goal.Change, error) {
			change := goal.Base(d, time.Now())
			change.Goal.Flags.ReviewQueued = false
			return change, nil
		})
		return err
	}
	return nil
}

func (s *Service) saveReviewReminder(ctx context.Context, repo store.GoalRepository, ownerID string, doc goal.Doc, trigger string, due time.Time) error {
	sessionID, doc, err := s.session(ctx, repo, ownerID, "", doc, false)
	if err != nil {
		return err
	}
	g := doc.Goal
	now := time.Now().UTC()
	_, err = s.schedules.Save(ctx, app.MessageSchedule{
		ID: app.ScheduleID(goal.NewID("goalrev")), SessionID: sessionID,
		Spec: app.ScheduleSpec{SchemaVersion: app.ScheduleSpecSchemaVersion, OwnerID: ownerID, ActorID: ownerID,
			Payload:       app.SchedulePayload{Content: app.MessageContent{Parts: []app.MessagePart{{ID: "goal_review", Kind: app.MessagePartText, Disposition: app.MessageDispositionInline, Text: goal.ReviewText(g.ID, trigger)}}}},
			ReturnRoute:   app.ReturnRoute{Mode: app.ReturnNowhere},
			Authorization: app.MessageAuthorization{PrincipalID: ownerID}},
		DueTime: due, Timezone: g.Timezone,
		DedupeKey: "goal-review:" + g.ID + ":" + now.Format("20060102150405.000"), Status: "pending", CreatedAt: now, UpdatedAt: now,
	})
	return err
}

// reviewQueue is the review queue of repo.
func (s *Service) reviewQueue(repo store.GoalRepository) func(context.Context, string, string, string) error {
	return func(ctx context.Context, ownerID, goalID, trigger string) error {
		return s.queueReview(ctx, repo, ownerID, goalID, trigger)
	}
}

// ---------- check reminder ----------

// syncReminder keeps one reminder for an active goal on its cadence and
// none otherwise (design 5.4); the recurrence is derived from the cadence.
// The reminder only names the goal; the check reads the goal document when
// it fires.
func (s *Service) syncReminder(ctx context.Context, repo store.GoalRepository, ownerID string, doc goal.Doc) (goal.Doc, error) {
	registry := s.schedules
	g := doc.Goal
	cadence := Cadence(g)
	if g.ReminderID != "" {
		if existing, ok, err := registry.Get(ctx, app.ScheduleID(g.ReminderID)); err == nil && ok && existing.Status == "pending" {
			same := g.State == goal.StateActive && !g.Flags.Moved && existing.Recurrence == cadence.Recurrence() && existing.Timezone == g.Timezone &&
				existing.DueTime.In(Location(g)).Format("15:04") == cadence.Time && existing.SessionID != ""
			if same {
				return doc, nil
			}
			if _, err := registry.CancelPending(ctx, existing.ID, ownerID, ownerID, existing.UpdatedAt); err != nil {
				return doc, err
			}
		}
	}
	reminderID := ""
	if g.State == goal.StateActive && !g.Flags.Moved {
		sessionID, current, err := s.session(ctx, repo, ownerID, "", doc, false)
		if err != nil {
			return doc, err
		}
		doc, g = current, current.Goal
		cadence = Cadence(g)
		now := time.Now().UTC()
		saved, err := registry.Save(ctx, app.MessageSchedule{
			ID: app.ScheduleID(goal.NewID("goalrem")), SessionID: sessionID,
			Spec: app.ScheduleSpec{SchemaVersion: app.ScheduleSpecSchemaVersion, OwnerID: ownerID, ActorID: ownerID,
				Payload:       app.SchedulePayload{Content: app.MessageContent{Parts: []app.MessagePart{{ID: "goal_check", Kind: app.MessagePartText, Disposition: app.MessageDispositionInline, Text: goal.ScheduleText(g.ID)}}}},
				ReturnRoute:   app.ReturnRoute{Mode: app.ReturnNowhere},
				Authorization: app.MessageAuthorization{PrincipalID: ownerID}},
			DueTime: cadence.NextDue(g.Timezone, now), Timezone: g.Timezone, Recurrence: cadence.Recurrence(),
			DedupeKey: "goal:" + g.ID + ":" + now.Format("20060102150405.000"), Status: "pending", CreatedAt: now, UpdatedAt: now,
		})
		if err != nil {
			return doc, err
		}
		reminderID = string(saved.ID)
	}
	if reminderID == g.ReminderID {
		return doc, nil
	}
	return agent.UpdateGoalDoc(ctx, repo, ownerID, g.ID, func(d goal.Doc) (goal.Change, error) {
		change := goal.Base(d, time.Now())
		change.Goal.ReminderID = reminderID
		return change, nil
	})
}

// cancelReminder cancels the goal's pending check reminder, if any.
func (s *Service) cancelReminder(ctx context.Context, ownerID, reminderID string) {
	if reminderID == "" {
		return
	}
	if existing, ok, err := s.schedules.Get(ctx, app.ScheduleID(reminderID)); err == nil && ok && existing.Status == "pending" {
		_, _ = s.schedules.CancelPending(ctx, existing.ID, ownerID, ownerID, existing.UpdatedAt)
	}
}

// ---------- notes before a conversation leaves (5.5) ----------

// noteTimeout bounds the background model call that takes a goal
// conversation's notes; on timeout the conversation is archived instead of
// deleted, so nothing is lost.
const noteTimeout = 5 * time.Minute

func noteContext(parent context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(parent, noteTimeout)
}

// noteThen takes the notes of a goal conversation in the background, then
// archives or deletes it. When the notes cannot be taken, deletion becomes
// archiving so nothing is lost.
func (s *Service) noteThen(ownerID, goalID, sessionID string, deleteAfter bool) {
	repo := s.store
	s.host.Go(func(ctx context.Context) {
		noteCtx, cancel := noteContext(ctx)
		noteErr := s.host.RunGoalNote(noteCtx, ownerID, goalID, sessionID)
		cancel()
		state := goal.SessionArchived
		if noteErr == nil && deleteAfter {
			state = goal.SessionDeleted
		}
		_ = agent.UpdateGoal(ctx, repo, ownerID, goalID, func(d goal.Doc) (goal.Change, error) {
			return goal.SetSessionState(d, sessionID, state, 0, time.Now())
		})
		if state == goal.SessionDeleted {
			_ = s.host.DeleteConversation(ctx, sessionID)
			// The daily reminder lived on that conversation; an active goal
			// gets it back on a new one.
			if doc, found, err := repo.GetGoal(ctx, ownerID, goalID, 1); err == nil && found && doc.Goal.State == goal.StateActive {
				if _, err := s.syncReminder(ctx, repo, ownerID, doc); err != nil {
					slog.Warn("goal reminder was not restored", "goal_id", goalID, "error", err)
				}
			}
		} else if _, err := s.store.SetSessionArchived(ctx, sessionID, true); err != nil {
			slog.Warn("goal conversation was not archived", "goal_id", goalID, "error", err)
		}
	})
}

// SessionLeaving starts note taking for a goal conversation that is
// archived or deleted. handled is false for ordinary conversations.
func (s *Service) SessionLeaving(ctx context.Context, ownerID, sessionID string, deleteAfter bool) (bool, error) {
	goalID := s.SessionIndex(ctx, ownerID)[sessionID]
	if goalID == "" {
		return false, nil
	}
	doc, found, err := s.store.GetGoal(ctx, ownerID, goalID, 1)
	if err != nil {
		return true, err
	}
	if !found || doc.Goal.Flags.Moved {
		// The goal is gone; the conversation is an ordinary one now.
		return false, nil
	}
	link, _ := doc.Session(sessionID)
	if link.State == goal.SessionNoting {
		return true, nil
	}
	if err := agent.UpdateGoal(ctx, s.store, ownerID, goalID, func(d goal.Doc) (goal.Change, error) {
		return goal.SetSessionState(d, sessionID, goal.SessionNoting, 0, time.Now())
	}); err != nil {
		return true, err
	}
	s.noteThen(ownerID, goalID, sessionID, deleteAfter)
	return true, nil
}
