package goal

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/textlang"
)

// NewID returns a random identifier with the given prefix.
func NewID(prefix string) string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return prefix + "_" + hex.EncodeToString(b[:])
}

var dailyTimePattern = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)

// ValidDailyTime reports whether s is a 24-hour HH:MM time.
func ValidDailyTime(s string) bool { return dailyTimePattern.MatchString(s) }

// RecommendedTime is the default daily check time of a category (4.6).
func RecommendedTime(category string) string {
	switch category {
	case CategoryFinance:
		return "17:40"
	case CategoryNews:
		return "08:00"
	case CategorySport, CategoryHealth:
		return "21:00"
	case CategoryStudy:
		return "20:00"
	default:
		return "09:00"
	}
}

// RecommendedCadence is the default cadence of a category (4.6): stocks on
// working days at 17:40, news daily at 08:00, sport and health at 21:00.
func RecommendedCadence(category string) Cadence {
	if category == CategoryFinance {
		return Cadence{Kind: CadenceWeekdays, Weekdays: []int{1, 2, 3, 4, 5}, Time: RecommendedTime(category)}
	}
	return DailyCadence(RecommendedTime(category))
}

// Truncate cuts s to at most n runes, adding an ellipsis when cut.
func Truncate(s string, n int) string {
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return strings.TrimSpace(string(r[:n-1])) + "…"
}

// CutTitle reports whether a title is a cut-off sentence rather than a name.
func CutTitle(title string) bool {
	title = strings.TrimSpace(title)
	return strings.HasSuffix(title, "…") || strings.HasSuffix(title, "...")
}

// placeholderTitle is the title a goal carries until setup names it: the
// first line of the request, cut at a word boundary when it has to be cut.
func placeholderTitle(request string) string {
	line := strings.TrimSpace(strings.SplitN(request, "\n", 2)[0])
	const n = 20
	if utf8.RuneCountInString(line) <= n || textlang.IsChinese(line) {
		return Truncate(line, n)
	}
	r := []rune(line)[:n-1]
	if i := strings.LastIndexAny(string(r), " ,;:"); i > 0 {
		return strings.TrimRight(string(r)[:i], " ,;:") + "…"
	}
	return Truncate(line, n)
}

// NewGoalInput is what goals.create receives.
type NewGoalInput struct {
	ID        string
	OwnerID   string
	Workspace string
	DeviceID  string
	// Kind is ignored: version 4 has no kinds (old phones still send it).
	Kind     string
	Category string
	// CategoryAuto marks a category the owner did not choose: setup
	// classifies the goal, starting from a guess by its words.
	CategoryAuto bool
	Request      string
	ParentID     string
	Language     string
	Timezone     string
}

// NewGoal builds a goal in setup. The setup questionnaire fills the summary.
func NewGoal(in NewGoalInput, now time.Time) (Goal, error) {
	request := strings.TrimSpace(in.Request)
	if in.CategoryAuto && (in.Category == "" || in.Category == CategoryOther) {
		in.Category = GuessCategory(request)
	}
	if in.Category == "" {
		in.Category = CategoryOther
	}
	if !ValidCategory(in.Category) || request == "" || utf8.RuneCountInString(request) > MaxBrief {
		return Goal{}, ErrInvalid
	}
	if in.ID == "" {
		in.ID = NewID("goal")
	}
	lang := in.Language
	if lang == "" {
		lang = "en"
		if textlang.IsChinese(request) {
			lang = "zh"
		}
	}
	tz := strings.TrimSpace(in.Timezone)
	if tz == "" {
		tz = "Asia/Shanghai"
	}
	title := placeholderTitle(request)
	now = now.UTC()
	return Goal{
		ID: in.ID, OwnerID: in.OwnerID, Workspace: in.Workspace, CreatedDeviceID: in.DeviceID, DeviceID: in.DeviceID,
		Category: in.Category, Title: title, Brief: request, State: StateSettingUp,
		DailyTime: RecommendedTime(in.Category), Cadence: RecommendedCadence(in.Category), Timezone: tz, Language: lang, FocusRules: []FocusRule{},
		Boundaries: []string{}, Plan: Plan{Stages: []Stage{}, CurrentActions: []PlanAction{}},
		Status:   Status{Metrics: []Metric{}, NextSteps: []string{}, Actions: []Action{}, FocusHits: []string{}},
		Flags:    Flags{CategoryAuto: in.CategoryAuto},
		ParentID: strings.TrimSpace(in.ParentID), CreatedAt: now, UpdatedAt: now,
	}, nil
}

// Base starts a change against the current document.
func Base(doc Doc, now time.Time) Change {
	g := CloneGoal(doc.Goal)
	g.UpdatedAt = now.UTC()
	return Change{ExpectedRevision: doc.Goal.Revision, Goal: g}
}

func sameRules(a, b []FocusRule) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Text != b[i].Text {
			return false
		}
	}
	return true
}

func pick(zh bool, chinese, english string) string {
	if zh {
		return chinese
	}
	return english
}

// Patch applies goals.patch: requirements change directly, without the
// model or a confirmation, and one adjusted record says what changed and
// what it was (design 4.12).
func Patch(doc Doc, in PatchInput, sessionID string, now time.Time) (Change, error) {
	if !doc.Goal.Live() {
		return Change{}, ErrNotFound
	}
	if in.empty() {
		return Change{}, ErrInvalid
	}
	b := newBuilder(doc, now)
	changes, err := applyRequirements(&b.change.Goal, in)
	if err != nil {
		return Change{}, err
	}
	if in.Category != nil {
		b.change.Goal.Flags.CategoryAuto = false
	}
	if len(changes) == 0 {
		return b.change, nil
	}
	b.change.AppendRecords = append(b.change.AppendRecords, b.adjustedRecord(UpdateContext{Trigger: TriggerEdit, SessionID: sessionID}, "", changes))
	return b.change, nil
}

// Transition moves the goal between lifecycle states (4.8). Ending a goal
// goes through BeginClose and its closing review.
func Transition(doc Doc, to string, now time.Time) (Change, error) {
	g := doc.Goal
	if !g.Live() {
		return Change{}, ErrNotFound
	}
	change := Base(doc, now)
	switch to {
	case StateActive:
		switch g.State {
		case StateSettingUp, StatePaused:
		case StateDone:
			change.Goal.CompletedAt = nil
			change.Goal.Flags.Closing = false
		default:
			return Change{}, ErrStateConflict
		}
	case StatePaused:
		if g.State != StateActive {
			return Change{}, ErrStateConflict
		}
	case StateDone:
		c, err := BeginClose(doc, now)
		if err != nil {
			return Change{}, err
		}
		return FinishCloseOn(c, doc, true, now), nil
	default:
		return Change{}, ErrInvalid
	}
	change.Goal.State = to
	return change, nil
}

// FinishCloseOn adds FinishClose's record to a change in progress.
func FinishCloseOn(change Change, doc Doc, reviewed bool, now time.Time) Change {
	d := doc
	d.Goal = change.Goal
	finish := FinishClose(d, reviewed, now)
	change.Goal = finish.Goal
	change.AppendRecords = append(change.AppendRecords, finish.AppendRecords...)
	return change
}

// Delete soft-deletes the goal.
func Delete(doc Doc, deleteSessions bool, now time.Time) (Change, error) {
	if !doc.Goal.Live() {
		return Change{}, ErrNotFound
	}
	change := Base(doc, now)
	t := now.UTC()
	change.Goal.State, change.Goal.DeletedAt = StateDeleted, &t
	change.Goal.Flags.DeleteSessions = deleteSessions
	return change, nil
}

// MarkRead clears the unread marker when it is recordID (or any record when
// recordID is empty). The unread digest is cleared the same way: by its
// record, its own id, or with an empty recordID.
func MarkRead(doc Doc, recordID string, now time.Time) (Change, bool) {
	g := doc.Goal
	clearRecord := g.UnreadRecordID != "" && (recordID == "" || recordID == g.UnreadRecordID)
	clearDigest := false
	if g.UnreadDigestID != "" {
		clearDigest = recordID == "" || recordID == g.UnreadDigestID
		if dg, ok := doc.LatestDigest(); ok && dg.ID == g.UnreadDigestID && dg.RecordID == recordID {
			clearDigest = true
		}
	}
	if !clearRecord && !clearDigest {
		return Change{}, false
	}
	change := Base(doc, now)
	if clearRecord {
		change.Goal.UnreadRecordID = ""
	}
	if clearDigest {
		change.Goal.UnreadDigestID = ""
	}
	return change, true
}

// PutNote creates or edits a user note.
func PutNote(doc Doc, noteID, text, kind string, now time.Time) (Change, Note, error) {
	if !doc.Goal.Live() {
		return Change{}, Note{}, ErrNotFound
	}
	text = strings.TrimSpace(text)
	if text == "" || utf8.RuneCountInString(text) > MaxNoteText {
		return Change{}, Note{}, ErrInvalid
	}
	if kind != "" && !ValidNoteKind(kind) {
		return Change{}, Note{}, ErrInvalid
	}
	change := Base(doc, now)
	t := now.UTC()
	if noteID == "" {
		if kind == "" {
			kind = NoteFact
		}
		if len(doc.LiveNotes()) >= MaxNotes {
			return Change{}, Note{}, ErrInvalid
		}
		note := Note{ID: NewID("gnote"), GoalID: doc.Goal.ID, Text: text, Source: NoteSourceUser, Kind: kind, CreatedAt: t, UpdatedAt: t}
		change.PutNotes = []Note{note}
		return change, note, nil
	}
	for _, n := range doc.Notes {
		if n.ID == noteID && n.DeletedAt == nil {
			n.Text, n.UpdatedAt = text, t
			if kind != "" {
				n.Kind = kind
			}
			change.PutNotes = []Note{n}
			return change, n, nil
		}
	}
	return Change{}, Note{}, ErrNotFound
}

// DeleteNote removes a note.
func DeleteNote(doc Doc, noteID string, now time.Time) (Change, error) {
	for _, n := range doc.Notes {
		if n.ID == noteID && n.DeletedAt == nil {
			change := Base(doc, now)
			change.DeleteNoteIDs = []string{noteID}
			return change, nil
		}
	}
	return Change{}, ErrNotFound
}

// DeleteRecord removes one record; only the owner can (4.1).
func DeleteRecord(doc Doc, recordID string, exists bool, now time.Time) (Change, error) {
	if !doc.Goal.Live() {
		return Change{}, ErrNotFound
	}
	if !exists {
		return Change{}, ErrNotFound
	}
	change := Base(doc, now)
	change.DeleteRecordIDs = []string{recordID}
	if change.Goal.UnreadRecordID == recordID {
		change.Goal.UnreadRecordID = ""
	}
	return change, nil
}

// LinkSession makes sessionID the goal's current conversation, archiving the
// previous current link.
func LinkSession(doc Doc, sessionID string, now time.Time) Change {
	change := Base(doc, now)
	t := now.UTC()
	for _, s := range doc.Sessions {
		if s.State == SessionCurrent && s.SessionID != sessionID {
			s.State, s.UpdatedAt = SessionArchived, t
			change.PutSessions = append(change.PutSessions, s)
		}
	}
	link, ok := doc.Session(sessionID)
	if !ok {
		link = SessionLink{GoalID: doc.Goal.ID, SessionID: sessionID, CreatedAt: t}
	}
	link.State, link.UpdatedAt = SessionCurrent, t
	change.PutSessions = append(change.PutSessions, link)
	change.Goal.CurrentSessionID = sessionID
	return change
}

// SetSessionState moves one link (noting, archived, deleted, back to current).
func SetSessionState(doc Doc, sessionID, state string, notedSeq int64, now time.Time) (Change, error) {
	link, ok := doc.Session(sessionID)
	if !ok {
		return Change{}, ErrNotFound
	}
	change := Base(doc, now)
	link.State, link.UpdatedAt = state, now.UTC()
	if notedSeq > link.NotedSeq {
		link.NotedSeq = notedSeq
	}
	change.PutSessions = []SessionLink{link}
	if state != SessionCurrent && change.Goal.CurrentSessionID == sessionID {
		change.Goal.CurrentSessionID = ""
	}
	if state == SessionCurrent {
		change.Goal.CurrentSessionID = sessionID
	}
	return change, nil
}

// AttachCard records a goal card on an assistant message.
func AttachCard(doc Doc, sessionID, messageID string, card []byte, now time.Time) (Change, error) {
	link, ok := doc.Session(sessionID)
	if !ok {
		return Change{}, ErrNotFound
	}
	change := Base(doc, now)
	link.Cards = append(append([]Card(nil), link.Cards...), Card{MessageID: messageID, Card: append([]byte(nil), card...)})
	if len(link.Cards) > 50 {
		link.Cards = link.Cards[len(link.Cards)-50:]
	}
	link.UpdatedAt = now.UTC()
	change.PutSessions = []SessionLink{link}
	return change, nil
}

// CardFor returns the card attached to messageID.
func (s SessionLink) CardFor(messageID string) ([]byte, bool) {
	for _, c := range s.Cards {
		if c.MessageID == messageID {
			return c.Card, true
		}
	}
	return nil, false
}

// TriggerLabel is the marker written into the goal conversation for a
// check that has no user input (5.2).
func TriggerLabel(trigger, language string, at time.Time) string {
	zh := language == "zh"
	stamp := at.Format("01/02 15:04")
	switch trigger {
	case TriggerSchedule:
		return pick(zh, "例行跟进 · ", "Scheduled check · ") + stamp
	case TriggerManual:
		return pick(zh, "立即跟进 · ", "Check now · ") + stamp
	case TriggerSetup:
		return pick(zh, "开始跟进 · ", "First check · ") + stamp
	case TriggerReview:
		return pick(zh, "复盘 · ", "Review · ") + stamp
	}
	return fmt.Sprintf("%s · %s", trigger, stamp)
}

const scheduleMarkerPrefix, scheduleMarkerSuffix = "⟦goal-check:", "⟧"

// ScheduleText is the payload text of a goal's daily reminder: it names
// the goal so the scheduler runs GoalAction{update, schedule} (design 5.4).
func ScheduleText(goalID string) string {
	return scheduleMarkerPrefix + goalID + scheduleMarkerSuffix
}

// ScheduleGoalID reads the goal a daily reminder's text names.
func ScheduleGoalID(text string) (string, bool) {
	text = strings.TrimSpace(text)
	if !strings.HasPrefix(text, scheduleMarkerPrefix) || !strings.HasSuffix(text, scheduleMarkerSuffix) {
		return "", false
	}
	id := strings.TrimSuffix(strings.TrimPrefix(text, scheduleMarkerPrefix), scheduleMarkerSuffix)
	return id, id != ""
}

const reviewMarkerPrefix = "⟦goal-review:"

// ReviewText is the payload text of a one-off hidden review reminder
// (design 5.6): GoalAction{review, trigger}.
func ReviewText(goalID, trigger string) string {
	return reviewMarkerPrefix + goalID + ":" + trigger + scheduleMarkerSuffix
}

// ReviewGoalID reads the goal and review trigger a review reminder names.
func ReviewGoalID(text string) (string, string, bool) {
	text = strings.TrimSpace(text)
	if !strings.HasPrefix(text, reviewMarkerPrefix) || !strings.HasSuffix(text, scheduleMarkerSuffix) {
		return "", "", false
	}
	body := strings.TrimSuffix(strings.TrimPrefix(text, reviewMarkerPrefix), scheduleMarkerSuffix)
	id, trigger, _ := strings.Cut(body, ":")
	if trigger != ReviewManual && trigger != ReviewClose {
		trigger = ReviewAuto
	}
	return id, trigger, id != ""
}

// IsCheckReminder reports a goal's check or review reminder. These belong
// to their goal: schedule lists and schedule tools never show or change
// them.
func IsCheckReminder(text string) bool {
	if _, ok := ScheduleGoalID(text); ok {
		return true
	}
	_, _, ok := ReviewGoalID(text)
	return ok
}

// NextDailyDue is the next time hh:mm comes in the goal's timezone. Goals
// use Cadence.NextDue.
func NextDailyDue(dailyTime, timezone string, now time.Time) time.Time {
	loc, err := time.LoadLocation(timezone)
	if err != nil {
		loc = time.UTC
	}
	var h, m int
	fmt.Sscanf(dailyTime, "%d:%d", &h, &m)
	local := now.In(loc)
	due := time.Date(local.Year(), local.Month(), local.Day(), h, m, 0, 0, loc)
	if !due.After(now) {
		due = due.AddDate(0, 0, 1)
	}
	return due.UTC()
}
