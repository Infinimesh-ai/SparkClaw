package goals

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/goal"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
)

// purgeSweepLimit bounds the deleted goals one retention sweep purges.
const purgeSweepLimit = 50

// ApplyRetention purges goals deleted more than goal.DeletedRetention ago:
// their files under <workspace>/goals/<id>, any pending daily reminder,
// their conversations when the owner chose to delete them, and the goal
// with its records, notes and objects. A goal whose files or conversations
// cannot be removed is left for the next sweep.
func (s *Service) ApplyRetention(ctx context.Context, now time.Time) {
	docs, err := s.store.ListExpiredGoals(ctx, now.Add(-goal.DeletedRetention), purgeSweepLimit)
	if err != nil {
		slog.Warn("goal retention sweep unavailable", "code", store.StoreErrorCodeOf(err))
		return
	}
	for _, doc := range docs {
		if err := s.purge(ctx, doc); err != nil {
			slog.Warn("goal purge incomplete", "goal_id", doc.Goal.ID, "code", store.StoreErrorCodeOf(err), "error", err)
		}
	}
}

func (s *Service) purge(ctx context.Context, doc goal.Doc) error {
	g := doc.Goal
	if dir := ObjectsDir(g.Workspace, g.ID); dir != "" {
		if err := os.RemoveAll(dir); err != nil {
			return err
		}
	}
	if g.ReminderID != "" {
		existing, ok, err := s.schedules.Get(ctx, app.ScheduleID(g.ReminderID))
		if err != nil {
			return err
		}
		if ok && existing.Status == "pending" {
			if _, err := s.schedules.CancelPending(ctx, existing.ID, g.OwnerID, g.OwnerID, existing.UpdatedAt); err != nil {
				return err
			}
		}
	}
	if g.Flags.DeleteSessions {
		for _, l := range doc.Sessions {
			if l.State == goal.SessionDeleted {
				continue
			}
			if err := s.host.DeleteConversation(ctx, l.SessionID); err != nil {
				return err
			}
		}
	}
	return s.store.PurgeGoal(ctx, g.OwnerID, g.ID)
}

// ObjectsDir is <workspace>/goals/<id>, or "" when either part is unusable.
func ObjectsDir(workspace, goalID string) string {
	if workspace == "" || goalID == "" || strings.ContainsAny(goalID, `/\`) || goalID == "." || goalID == ".." {
		return ""
	}
	return filepath.Join(workspace, filepath.FromSlash(goal.ObjectDir(goalID)))
}
