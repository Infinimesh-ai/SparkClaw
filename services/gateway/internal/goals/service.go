// Package goals runs the goals domain (docs/goals-design.md, JingSi
// repository, sections 4 and 5) for every entry point: long-running goals
// whose goal document is the source of truth. Conversations are only a
// channel: each goal owns its conversations, which desktops do not list.
//
// Entry points map their protocol onto the Service and its errors back. The
// typed failures are the goal package's errors (goal.ErrNotFound,
// goal.ErrRunning, goal.ErrStateConflict, goal.ErrInvalid); store failures
// and the host's own run admission errors are passed through unchanged.
package goals

import (
	"context"
	"strings"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/goal"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/messagecontrol"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
)

// Store is the store surface the goals domain reads and writes.
type Store interface {
	store.GoalRepository
	GetSession(ctx context.Context, id string) (app.Session, bool, error)
	SessionHeader(ctx context.Context, id string) (app.Session, bool, error)
	CreateDeviceSession(ctx context.Context, title, ownerID, workspaceRoot, deviceID string) (app.Session, error)
	SetSessionArchived(ctx context.Context, id string, archived bool) (app.Session, error)
	GetOwnerProfileByID(ctx context.Context, id string) (app.OwnerProfile, bool, error)
}

// Caller is who asks for a goal operation.
type Caller struct {
	OwnerID  string
	DeviceID string
	// Entry is the entry point's own identity of the caller, handed back to
	// Host.Send unchanged. It is nil for runs the Gateway starts itself
	// (scheduled checks and reviews, goals created from the main chat),
	// which run as the goal's phone.
	Entry any
}

// Host runs goal conversations: it owns run admission, streaming and the
// conversations' files.
type Host interface {
	// Running reports whether a run is in progress in the conversation.
	Running(sessionID string) bool
	// Send sends content into a goal conversation as the caller's message,
	// bound to a typed goal action: the same admission, streaming and run
	// status as an ordinary message (design 5.3). It returns the run id.
	Send(ctx context.Context, caller Caller, sessionID, clientMessageID, content string, action agent.GoalAction) (string, error)
	// DeleteConversation removes a conversation and its uploads.
	DeleteConversation(ctx context.Context, sessionID string) error
	// RunGoalNote takes the notes of a goal conversation before it leaves.
	RunGoalNote(ctx context.Context, ownerID, goalID, sessionID string) error
	// Go runs work after the request that started it has ended, on the
	// host's lifecycle.
	Go(work func(ctx context.Context))
	// DefaultWorkspace is the workspace of owners who have none.
	DefaultWorkspace() string
}

// Run is a goal run that was started.
type Run struct {
	RunID     string
	SessionID string
}

// Service applies the goal rules. One Service is shared by every entry.
type Service struct {
	store     Store
	schedules *messagecontrol.ScheduleRegistry
	host      Host
}

// New returns the goals service over st, keeping goal reminders in
// schedules and running goal conversations through host.
func New(st Store, schedules *messagecontrol.ScheduleRegistry, host Host) *Service {
	return &Service{store: st, schedules: schedules, host: host}
}

// Get returns one goal with its newest 10 records, or goal.ErrNotFound.
func (s *Service) Get(ctx context.Context, ownerID, id string) (goal.Doc, error) {
	doc, found, err := s.store.GetGoal(ctx, ownerID, strings.TrimSpace(id), 10)
	if err != nil {
		return goal.Doc{}, err
	}
	if !found {
		return goal.Doc{}, goal.ErrNotFound
	}
	return doc, nil
}

// Find reads one goal with its newest recordLimit records.
func (s *Service) Find(ctx context.Context, ownerID, id string, recordLimit int) (goal.Doc, bool, error) {
	return s.store.GetGoal(ctx, ownerID, id, recordLimit)
}

func (s *Service) apply(ctx context.Context, ownerID, id string, compute func(goal.Doc) (goal.Change, error)) (goal.Doc, error) {
	return agent.UpdateGoalDoc(ctx, s.store, ownerID, strings.TrimSpace(id), func(doc goal.Doc) (goal.Change, error) {
		if doc.Goal.Flags.Moved {
			return goal.Change{}, goal.ErrStateConflict
		}
		return compute(doc)
	})
}

// Running reports whether a run is in progress in one of the goal's
// conversations.
func (s *Service) Running(doc goal.Doc) bool {
	for _, l := range doc.Sessions {
		if l.State != goal.SessionDeleted && s.host.Running(l.SessionID) {
			return true
		}
	}
	return false
}

// SessionIndex maps each goal conversation of the owner to its goal.
func (s *Service) SessionIndex(ctx context.Context, ownerID string) map[string]string {
	links, err := s.store.ListGoalSessions(ctx, ownerID)
	if err != nil {
		return nil
	}
	out := make(map[string]string, len(links))
	for _, l := range links {
		out[l.SessionID] = l.GoalID
	}
	return out
}

// Cards are the goal cards of one goal conversation.
func (s *Service) Cards(ctx context.Context, ownerID, goalID, sessionID string) goal.SessionLink {
	if goalID == "" {
		return goal.SessionLink{}
	}
	doc, found, err := s.store.GetGoal(ctx, ownerID, goalID, 1)
	if err != nil || !found {
		return goal.SessionLink{}
	}
	link, _ := doc.Session(sessionID)
	return link
}

// RunTrigger is the trigger of the goal's record written by runID; runs
// without a record are discussions.
func RunTrigger(doc goal.Doc, runID string) string {
	for _, r := range doc.Records {
		if runID != "" && r.RunID == runID {
			return r.Trigger
		}
	}
	return goal.TriggerDiscuss
}

// Workspace is the owner's workspace, where goal objects are kept.
func (s *Service) Workspace(ctx context.Context, ownerID string) string {
	if profile, found, err := s.store.GetOwnerProfileByID(ctx, ownerID); err == nil && found && strings.TrimSpace(profile.WorkspaceRoot) != "" {
		return strings.TrimSpace(profile.WorkspaceRoot)
	}
	return strings.TrimSpace(s.host.DefaultWorkspace())
}

// Cadence is the goal's check cadence; goals from before cadences check
// daily at their daily time.
func Cadence(g goal.Goal) goal.Cadence {
	if g.Cadence.Valid() {
		return g.Cadence
	}
	return goal.DailyCadence(g.DailyTime)
}

// Location is the goal's time zone, UTC when it is unknown.
func Location(g goal.Goal) *time.Location {
	loc, err := time.LoadLocation(g.Timezone)
	if err != nil {
		return time.UTC
	}
	return loc
}

func localNow(g goal.Goal) time.Time {
	loc, err := time.LoadLocation(g.Timezone)
	if err != nil {
		loc = time.UTC
	}
	return time.Now().In(loc)
}

func limit(limit, fallback, max int) int {
	if limit <= 0 {
		return fallback
	}
	if limit > max {
		return max
	}
	return limit
}
