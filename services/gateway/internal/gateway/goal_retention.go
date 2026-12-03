package gateway

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/goal"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/messagecontrol"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
)

// goalPurgeSweepLimit bounds the deleted goals one retention sweep purges.
const goalPurgeSweepLimit = 50

// applyGoalRetention purges goals deleted more than goal.DeletedRetention
// ago: their files under <workspace>/goals/<id>, any pending daily reminder,
// their conversations when the owner chose to delete them, and the goal with
// its records, notes and objects. A goal whose files or conversations cannot
// be removed is left for the next sweep.
func (s *Server) applyGoalRetention(ctx context.Context, now time.Time) {
	repo := s.goalRepo()
	if repo == nil {
		return
	}
	docs, err := repo.ListExpiredGoals(ctx, now.Add(-goal.DeletedRetention), goalPurgeSweepLimit)
	if err != nil {
		slog.Warn("goal retention sweep unavailable", "code", store.StoreErrorCodeOf(err))
		return
	}
	for _, doc := range docs {
		if err := s.purgeGoal(ctx, repo, doc); err != nil {
			slog.Warn("goal purge incomplete", "goal_id", doc.Goal.ID, "code", store.StoreErrorCodeOf(err), "error", err)
		}
	}
}

func (s *Server) purgeGoal(ctx context.Context, repo store.GoalRepository, doc goal.Doc) error {
	g := doc.Goal
	if dir := goalObjectsDir(g.Workspace, g.ID); dir != "" {
		if err := os.RemoveAll(dir); err != nil {
			return err
		}
	}
	if g.ReminderID != "" {
		registry := messagecontrol.NewScheduleRegistry(s.store)
		existing, ok, err := registry.Get(ctx, app.ScheduleID(g.ReminderID))
		if err != nil {
			return err
		}
		if ok && existing.Status == "pending" {
			if _, err := registry.CancelPending(ctx, existing.ID, g.OwnerID, g.OwnerID, existing.UpdatedAt); err != nil {
				return err
			}
		}
	}
	if g.Flags.DeleteSessions {
		for _, l := range doc.Sessions {
			if l.State == goal.SessionDeleted {
				continue
			}
			if err := s.deleteConversation(ctx, l.SessionID); err != nil {
				return err
			}
		}
	}
	return repo.PurgeGoal(ctx, g.OwnerID, g.ID)
}

// goalObjectsDir is <workspace>/goals/<id>, or "" when either part is unusable.
func goalObjectsDir(workspace, goalID string) string {
	if workspace == "" || goalID == "" || strings.ContainsAny(goalID, `/\`) || goalID == "." || goalID == ".." {
		return ""
	}
	return filepath.Join(workspace, filepath.FromSlash(goal.ObjectDir(goalID)))
}
