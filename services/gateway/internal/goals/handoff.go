package goals

import (
	"context"
	"math"
	"os"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/goal"
)

// The handoff gives the owner's goals to JingSi once. A goal that moved stays
// readable here and can be taken back until it is purged.

// Move marks a goal as moved to JingSi, or takes it back, and returns it whole
// with all its records and digests. Repeating a call changes nothing more.
func (s *Service) Move(ctx context.Context, ownerID, id string, moved bool) (goal.Doc, error) {
	doc, err := s.Get(ctx, ownerID, id)
	if err != nil {
		return goal.Doc{}, err
	}
	if doc.Goal.Flags.Moved != moved {
		if s.Running(doc) {
			return goal.Doc{}, goal.ErrRunning
		}
		if doc, err = agent.UpdateGoalDoc(ctx, s.store, ownerID, doc.Goal.ID, func(d goal.Doc) (goal.Change, error) {
			change := goal.Base(d, time.Now())
			change.Goal.Flags.Moved = moved
			return change, nil
		}); err != nil {
			return goal.Doc{}, err
		}
	}
	// Also after a repeated call: the first one may have stopped here.
	if doc, err = s.syncReminder(ctx, s.store, ownerID, doc); err != nil {
		return goal.Doc{}, err
	}
	if doc.Records, err = s.store.ListGoalRecords(ctx, ownerID, doc.Goal.ID, 0, math.MaxInt32); err != nil {
		return goal.Doc{}, err
	}
	if doc.Digests, err = s.store.ListGoalDigests(ctx, ownerID, doc.Goal.ID, 0, math.MaxInt32); err != nil {
		return goal.Doc{}, err
	}
	doc.RecordCount = len(doc.Records)
	return doc, nil
}

// PurgeMoved deletes a goal that moved, with its files here. The files of a
// goal this store never held, one JingSi created, go the same way.
func (s *Service) PurgeMoved(ctx context.Context, ownerID, id string) error {
	doc, found, err := s.store.GetGoal(ctx, ownerID, id, 1)
	if err != nil {
		return err
	}
	if !found {
		if dir := ObjectsDir(s.Workspace(ctx, ownerID), id); dir != "" {
			return os.RemoveAll(dir)
		}
		return goal.ErrInvalid
	}
	if !doc.Goal.Flags.Moved {
		return goal.ErrStateConflict
	}
	if doc, err = agent.UpdateGoalDoc(ctx, s.store, ownerID, id, func(d goal.Doc) (goal.Change, error) {
		return goal.Delete(d, false, time.Now())
	}); err != nil {
		return err
	}
	return s.purge(ctx, doc)
}
