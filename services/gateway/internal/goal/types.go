// Package goal holds the 目标 (Goals) document: the long-running things the
// owner hands to SparkClaw, their daily check records, notes, owned objects
// and the conversations used to discuss them (JingSi docs/goals-design.md).
//
// The goal document is the source of truth; conversations are only a
// channel. Everything here is pure: the store persists a Change, the agent
// and the link domain compute Changes with these functions.
package goal

import (
	"encoding/json"
	"errors"
	"time"
)

const (
	KindTrack = "track"
	KindPlan  = "plan"

	CategoryHealth  = "health"
	CategorySport   = "sport"
	CategoryFinance = "finance"
	CategoryNews    = "news"
	CategoryStudy   = "study"
	CategoryLife    = "life"
	CategoryOther   = "other"

	StateSettingUp = "setting_up"
	StateActive    = "active"
	StatePaused    = "paused"
	StateDone      = "done"
	StateDeleted   = "deleted"

	TriggerSchedule = "schedule"
	TriggerManual   = "manual"
	TriggerDiscuss  = "discuss"
	TriggerEdit     = "edit"
	TriggerSetup    = "setup"
	TriggerMainChat = "main_chat"
	TriggerReview   = "review"
	TriggerAnswer   = "answer"

	OutcomeChanged    = "changed"
	OutcomeUnchanged  = "unchanged"
	OutcomeFocus      = "focus"
	OutcomeNeedsInput = "needs_input"
	OutcomeAdjusted   = "adjusted"
	OutcomeQuota      = "quota"
	OutcomeFailed     = "failed"
	OutcomeDone       = "done"
	OutcomeDigest     = "digest"
	OutcomeAwaiting   = "awaiting"
	OutcomeMissed     = "missed"

	OperationCreate  = "create"
	OperationView    = "view"
	OperationEdit    = "edit"
	OperationUpdate  = "update"
	OperationDiscuss = "discuss"
	OperationNote    = "note"
	OperationReview  = "review"
	OperationAnswer  = "answer"

	// Review triggers of GoalAction{review} (design 5.6).
	ReviewAuto   = "auto"
	ReviewManual = "manual"
	ReviewClose  = "close"

	SessionCurrent  = "current"
	SessionNoting   = "noting"
	SessionArchived = "archived"
	SessionDeleted  = "deleted"

	NoteSourceUser     = "user"
	NoteSourceWorkflow = "workflow"

	NoteFact       = "fact"
	NotePreference = "preference"
	NoteDecision   = "decision"
	NoteUnverified = "unverified"

	// DeletedRetention is how long a deleted goal is kept before purging.
	DeletedRetention = 30 * 24 * time.Hour
	// TimeoutStreakSuggestion is the number of timeouts in a row after which
	// the next steps suggest narrowing the brief (design 5.4).
	TimeoutStreakSuggestion = 3

	MaxMetrics   = 6
	MaxNextSteps = 6
	MaxActions   = 4
	MaxFocusHits = 6
	MaxRules     = 8
	MaxNotes     = 200
	MaxTitle     = 60
	MaxBrief     = 2000
	MaxNoteText  = 2000
	MaxHeadline  = 200
	MaxSummary   = 1000
	MaxBody      = 40000
)

var (
	ErrNotFound      = errors.New("goal_not_found")
	ErrStateConflict = errors.New("goal_state_conflict")
	ErrRunning       = errors.New("goal_running")
	ErrInvalid       = errors.New("goal_invalid")
	ErrConflict      = errors.New("goal_revision_conflict")
)

var (
	Kinds      = []string{KindTrack, KindPlan}
	Categories = []string{CategoryHealth, CategorySport, CategoryFinance, CategoryNews, CategoryStudy, CategoryLife, CategoryOther}
	Triggers   = []string{TriggerSchedule, TriggerManual, TriggerDiscuss, TriggerEdit, TriggerSetup, TriggerMainChat, TriggerReview, TriggerAnswer}
	Outcomes   = []string{OutcomeChanged, OutcomeUnchanged, OutcomeFocus, OutcomeNeedsInput, OutcomeAdjusted, OutcomeQuota, OutcomeFailed, OutcomeDone, OutcomeDigest, OutcomeAwaiting, OutcomeMissed}
	Operations = []string{OperationCreate, OperationView, OperationEdit, OperationUpdate, OperationDiscuss, OperationNote, OperationReview, OperationAnswer}
	NoteKinds  = []string{NoteFact, NotePreference, NoteDecision, NoteUnverified}
)

type FocusRule struct {
	Text string `json:"text"`
}

type Metric struct {
	Label string `json:"label"`
	Value string `json:"value"`
	Trend string `json:"trend"`
}

type Progress struct {
	Current float64 `json:"current"`
	Target  float64 `json:"target"`
	Unit    string  `json:"unit"`
	Label   string  `json:"label"`
}

type Action struct {
	Label string `json:"label"`
	Send  string `json:"send"`
}

// Status is the 现状 card: overwritten by every check. NextSteps, Actions
// and NeedsInput are no longer written by the model (version 4): the link
// layer derives them from the plan, the asks and the decisions for phones
// that still read them.
type Status struct {
	Headline   string    `json:"headline"`
	Summary    string    `json:"summary"`
	Metrics    []Metric  `json:"metrics"`
	Progress   *Progress `json:"progress,omitempty"`
	NextSteps  []string  `json:"next_steps"`
	Actions    []Action  `json:"actions"`
	NeedsInput bool      `json:"needs_input"`
	FocusHits  []string  `json:"focus_hits"`
	AsOf       string    `json:"as_of,omitempty"`
	RecordID   string    `json:"record_id,omitempty"`
}

type Flags struct {
	QuotaExhausted      bool `json:"quota_exhausted"`
	ConsecutiveTimeouts int  `json:"consecutive_timeouts"`
	// DeleteSessions records the delete choice so the purge, 30 days later,
	// knows whether the goal's conversations go with it.
	DeleteSessions bool `json:"delete_sessions,omitempty"`
	// ReviewQueued is set while a review reminder is pending (design 5.6:
	// at most one per goal).
	ReviewQueued bool `json:"review_queued,omitempty"`
	// Closing is set between goals.complete and the closing review's
	// 已结束 record.
	Closing bool `json:"closing,omitempty"`
	// DigestMissing is set when the closing review failed; goals.review
	// regenerates it.
	DigestMissing bool `json:"digest_missing,omitempty"`
	// CategoryAuto: the owner did not pick the category (no capsule chosen,
	// or created from a chat), so setup classifies the goal. It ends when
	// the owner sets the category.
	CategoryAuto bool `json:"category_auto,omitempty"`
	// Moved: JingSi keeps this goal now. It stays readable here, but nothing
	// changes or runs it.
	Moved bool `json:"moved,omitempty"`
}

// Goal is the goals row: the summary (概要) and the current status.
type Goal struct {
	ID               string      `json:"id"`
	OwnerID          string      `json:"owner_id"`
	Workspace        string      `json:"workspace,omitempty"`
	CreatedDeviceID  string      `json:"created_device_id,omitempty"`
	DeviceID         string      `json:"device_id,omitempty"`
	Kind             string      `json:"kind"`
	Category         string      `json:"category"`
	Title            string      `json:"title"`
	Brief            string      `json:"brief"`
	State            string      `json:"state"`
	DailyTime        string      `json:"daily_time"`
	Timezone         string      `json:"timezone,omitempty"`
	Language         string      `json:"language,omitempty"`
	ReminderID       string      `json:"reminder_id,omitempty"`
	FocusRules       []FocusRule `json:"focus_rules"`
	DoneCriteria     string      `json:"done_criteria"`
	Boundaries       []string    `json:"boundaries"`
	Cadence          Cadence     `json:"cadence"`
	ReportStyle      string      `json:"report_style"`
	Plan             Plan        `json:"plan"`
	Status           Status      `json:"status"`
	Flags            Flags       `json:"flags"`
	CurrentSessionID string      `json:"current_session_id,omitempty"`
	UnreadRecordID   string      `json:"unread_record_id,omitempty"`
	UnreadDigestID   string      `json:"unread_digest_id,omitempty"`
	LastReviewSeq    int64       `json:"last_review_seq"`
	ParentID         string      `json:"parent_id,omitempty"`
	Revision         int64       `json:"revision"`
	CreatedAt        time.Time   `json:"created_at"`
	UpdatedAt        time.Time   `json:"updated_at"`
	CompletedAt      *time.Time  `json:"completed_at,omitempty"`
	DeletedAt        *time.Time  `json:"deleted_at,omitempty"`
}

// Record is one append-only check record. It is self-contained: its body
// is a full report and never refers to conversation messages.
type Record struct {
	ID         string       `json:"id"`
	GoalID     string       `json:"goal_id"`
	Seq        int64        `json:"seq"`
	Trigger    string       `json:"trigger"`
	Outcome    string       `json:"outcome"`
	Headline   string       `json:"headline"`
	Summary    string       `json:"summary"`
	Body       string       `json:"body"`
	Metrics    []Metric     `json:"metrics"`
	ObjectIDs  []string     `json:"object_ids"`
	Provenance []Provenance `json:"provenance"`
	SessionID  string       `json:"session_id,omitempty"`
	RunID      string       `json:"run_id,omitempty"`
	Error      string       `json:"error,omitempty"`
	StartedAt  time.Time    `json:"started_at"`
	FinishedAt time.Time    `json:"finished_at"`
	// CompletedAt is when an answer completed an awaiting record.
	CompletedAt *time.Time `json:"completed_at,omitempty"`
}

type Note struct {
	ID     string `json:"id"`
	GoalID string `json:"goal_id"`
	Text   string `json:"text"`
	Source string `json:"source"`
	Kind   string `json:"kind"`
	// SupersededBy names the note that replaced this one; superseded notes
	// are kept but not read by the model or shown.
	SupersededBy string     `json:"superseded_by,omitempty"`
	SessionID    string     `json:"session_id,omitempty"`
	CreatedAt    time.Time  `json:"created_at"`
	UpdatedAt    time.Time  `json:"updated_at"`
	DeletedAt    *time.Time `json:"deleted_at,omitempty"`
}

// Object is a goal-owned copy of a file a record produced.
type Object struct {
	ID             string `json:"id"`
	GoalID         string `json:"goal_id"`
	Title          string `json:"title"`
	Kind           string `json:"kind"`
	Path           string `json:"path"`
	SourceObjectID string `json:"source_object_id,omitempty"`
	// ObjectID is the link object of the file. It is derived from Path, never
	// stored, and only set in documents that leave this process.
	ObjectID  string    `json:"object_id,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Card is a goal card attached to one assistant message of a goal
// conversation (a questionnaire or the setup confirmation).
type Card struct {
	MessageID string          `json:"message_id"`
	Card      json.RawMessage `json:"card"`
}

// SessionLink ties one conversation to its goal. NotedSeq is the last
// message seq already taken into notes.
type SessionLink struct {
	GoalID    string    `json:"goal_id"`
	SessionID string    `json:"session_id"`
	State     string    `json:"state"`
	NotedSeq  int64     `json:"noted_seq"`
	Cards     []Card    `json:"cards,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Doc is one goal with its parts. Records holds the most recent records,
// newest first; RecordCount counts them all. WatchItems are the live watch
// items; Questions the open asks and decisions plus those closed in the
// last 30 days; Digests the newest digest (stores read only the latest).
// Unreviewed counts the records after LastReviewSeq that are not digests.
type Doc struct {
	Goal        Goal          `json:"goal"`
	Records     []Record      `json:"records"`
	RecordCount int           `json:"record_count"`
	Notes       []Note        `json:"notes"`
	Objects     []Object      `json:"objects"`
	Sessions    []SessionLink `json:"sessions"`
	WatchItems  []WatchItem   `json:"watch_items"`
	Questions   []Question    `json:"questions"`
	Digests     []Digest      `json:"digests"`
	Unreviewed  int           `json:"unreviewed"`
}

// Change is one atomic write of a goal document. The store checks
// ExpectedRevision (0 with Create), assigns record seqs, bumps the revision
// and writes everything in one transaction.
type Change struct {
	Create           bool
	ExpectedRevision int64
	Goal             Goal
	AppendRecords    []Record
	DeleteRecordIDs  []string
	PutNotes         []Note
	DeleteNoteIDs    []string
	PutObjects       []Object
	PutSessions      []SessionLink
	// PatchRecords changes existing records: an awaiting record completed
	// by an answer, or marked missed at the next check point (design 4.5).
	PatchRecords  []RecordPatch
	PutWatchItems []WatchItem
	PutQuestions  []Question
	// AppendDigests are new digests; a digest's RecordID names a record of
	// AppendRecords in the same change.
	AppendDigests []Digest
	// Files are the contents of new objects. The caller writes them into
	// the owner's workspace before the change is stored; stores ignore
	// them.
	Files []FileWrite
}

// FileWrite is one object file to write, relative to the workspace.
type FileWrite struct {
	Path    string
	Content []byte
}

// Empty reports whether the change writes nothing besides the goal row.
func (c Change) Empty() bool {
	return len(c.AppendRecords) == 0 && len(c.DeleteRecordIDs) == 0 && len(c.PutNotes) == 0 &&
		len(c.DeleteNoteIDs) == 0 && len(c.PutObjects) == 0 && len(c.PutSessions) == 0 &&
		len(c.PatchRecords) == 0 && len(c.PutWatchItems) == 0 && len(c.PutQuestions) == 0 && len(c.AppendDigests) == 0
}

func contains(values []string, value string) bool {
	for _, v := range values {
		if v == value {
			return true
		}
	}
	return false
}

func ValidKind(v string) bool      { return contains(Kinds, v) }
func ValidCategory(v string) bool  { return contains(Categories, v) }
func ValidTrigger(v string) bool   { return contains(Triggers, v) }
func ValidOutcome(v string) bool   { return contains(Outcomes, v) }
func ValidOperation(v string) bool { return contains(Operations, v) }
func ValidNoteKind(v string) bool  { return contains(NoteKinds, v) }

// Live reports whether the goal still exists for its owner.
func (g Goal) Live() bool { return g.State != StateDeleted && g.DeletedAt == nil }

// Session finds the link of one conversation.
func (d Doc) Session(id string) (SessionLink, bool) {
	for _, s := range d.Sessions {
		if s.SessionID == id {
			return s, true
		}
	}
	return SessionLink{}, false
}

func (d Doc) Record(id string) (Record, bool) {
	for _, r := range d.Records {
		if r.ID == id {
			return r, true
		}
	}
	return Record{}, false
}

// LiveNotes are the notes that are neither deleted nor superseded.
func (d Doc) LiveNotes() []Note {
	out := make([]Note, 0, len(d.Notes))
	for _, n := range d.Notes {
		if n.DeletedAt == nil && n.SupersededBy == "" {
			out = append(out, n)
		}
	}
	return out
}

// Clone deep-copies a document.
func (d Doc) Clone() Doc {
	raw, _ := json.Marshal(d)
	var out Doc
	_ = json.Unmarshal(raw, &out)
	return out
}

// CloneGoal deep-copies a goal row.
func CloneGoal(g Goal) Goal {
	raw, _ := json.Marshal(g)
	var out Goal
	_ = json.Unmarshal(raw, &out)
	return out
}
