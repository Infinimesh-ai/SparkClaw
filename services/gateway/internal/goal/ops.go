package goal

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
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
	if utf8.RuneCountInString(line) <= n || IsChinese(line) {
		return Truncate(line, n)
	}
	r := []rune(line)[:n-1]
	if i := strings.LastIndexAny(string(r), " ,;:"); i > 0 {
		return strings.TrimRight(string(r)[:i], " ,;:") + "…"
	}
	return Truncate(line, n)
}

// IsChinese reports whether the text contains Han characters.
func IsChinese(s string) bool {
	return strings.IndexFunc(s, func(r rune) bool { return unicode.Is(unicode.Han, r) }) >= 0
}

// NewGoalInput is what goals.create receives.
type NewGoalInput struct {
	ID        string
	OwnerID   string
	Workspace string
	DeviceID  string
	Kind      string
	Category  string
	Request   string
	ParentID  string
	Language  string
	Timezone  string
}

// NewGoal builds a goal in setup. The setup questionnaire fills the summary.
func NewGoal(in NewGoalInput, now time.Time) (Goal, error) {
	request := strings.TrimSpace(in.Request)
	if !ValidKind(in.Kind) || !ValidCategory(in.Category) || request == "" || utf8.RuneCountInString(request) > MaxBrief {
		return Goal{}, ErrInvalid
	}
	if in.ID == "" {
		in.ID = NewID("goal")
	}
	lang := in.Language
	if lang == "" {
		lang = "en"
		if IsChinese(request) {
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
		Kind: in.Kind, Category: in.Category, Title: title, Brief: request, State: StateSettingUp,
		DailyTime: RecommendedTime(in.Category), Timezone: tz, Language: lang, FocusRules: []FocusRule{},
		Status:   Status{Metrics: []Metric{}, NextSteps: []string{}, Actions: []Action{}, FocusHits: []string{}},
		ParentID: strings.TrimSpace(in.ParentID), CreatedAt: now, UpdatedAt: now,
	}, nil
}

// Base starts a change against the current document.
func Base(doc Doc, now time.Time) Change {
	g := CloneGoal(doc.Goal)
	g.UpdatedAt = now.UTC()
	return Change{ExpectedRevision: doc.Goal.Revision, Goal: g}
}

// PatchInput is goals.patch: direct edits from the summary page.
type PatchInput struct {
	Title      *string      `json:"title,omitempty"`
	Brief      *string      `json:"brief,omitempty"`
	DailyTime  *string      `json:"daily_time,omitempty"`
	FocusRules *[]FocusRule `json:"focus_rules,omitempty"`
}

// Settings is the summary part of a GoalDocUpdate.
type Settings = PatchInput

func (p PatchInput) empty() bool {
	return p.Title == nil && p.Brief == nil && p.DailyTime == nil && p.FocusRules == nil
}

// applySettings writes summary edits into g and describes them.
func applySettings(g *Goal, p PatchInput) ([]string, error) {
	zh := g.Language == "zh"
	var changes []string
	if p.Title != nil {
		title := strings.TrimSpace(*p.Title)
		if title == "" || utf8.RuneCountInString(title) > MaxTitle {
			return nil, ErrInvalid
		}
		if title != g.Title {
			g.Title = title
			changes = append(changes, pick(zh, "名称改为「"+title+"」", "renamed to “"+title+"”"))
		}
	}
	if p.Brief != nil {
		brief := strings.TrimSpace(*p.Brief)
		if brief == "" || utf8.RuneCountInString(brief) > MaxBrief {
			return nil, ErrInvalid
		}
		if brief != g.Brief {
			g.Brief = brief
			changes = append(changes, pick(zh, "更新了委托", "brief updated"))
		}
	}
	if p.DailyTime != nil {
		t := strings.TrimSpace(*p.DailyTime)
		if !ValidDailyTime(t) {
			return nil, ErrInvalid
		}
		if t != g.DailyTime {
			g.DailyTime = t
			changes = append(changes, pick(zh, "跟进时间改为 "+t, "daily check moved to "+t))
		}
	}
	if p.FocusRules != nil {
		rules := make([]FocusRule, 0, len(*p.FocusRules))
		for _, r := range *p.FocusRules {
			text := strings.TrimSpace(r.Text)
			if text == "" {
				continue
			}
			if utf8.RuneCountInString(text) > 200 {
				return nil, ErrInvalid
			}
			rules = append(rules, FocusRule{Text: text})
		}
		if len(rules) > MaxRules {
			return nil, ErrInvalid
		}
		if !sameRules(rules, g.FocusRules) {
			g.FocusRules = rules
			changes = append(changes, pick(zh, "更新了重点关注条件", "focus conditions updated"))
		}
	}
	return changes, nil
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

// Patch applies goals.patch and appends one adjusted record.
func Patch(doc Doc, in PatchInput, sessionID string, now time.Time) (Change, error) {
	if !doc.Goal.Live() {
		return Change{}, ErrNotFound
	}
	if in.empty() {
		return Change{}, ErrInvalid
	}
	change := Base(doc, now)
	changes, err := applySettings(&change.Goal, in)
	if err != nil {
		return Change{}, err
	}
	if len(changes) == 0 {
		return change, nil
	}
	zh := change.Goal.Language == "zh"
	headline := strings.Join(changes, pick(zh, "；", "; "))
	change.AppendRecords = append(change.AppendRecords, Record{
		ID: NewID("grec"), GoalID: doc.Goal.ID, Trigger: TriggerEdit, Outcome: OutcomeAdjusted,
		Headline: Truncate(headline, MaxHeadline), Summary: headline, Body: headline, Metrics: []Metric{}, ObjectIDs: []string{},
		SessionID: sessionID, StartedAt: now.UTC(), FinishedAt: now.UTC(),
	})
	return change, nil
}

// Transition moves the goal between lifecycle states (4.8).
func Transition(doc Doc, to string, now time.Time) (Change, error) {
	g := doc.Goal
	if !g.Live() {
		return Change{}, ErrNotFound
	}
	change := Base(doc, now)
	zh := g.Language == "zh"
	switch to {
	case StateActive:
		switch g.State {
		case StateSettingUp, StatePaused:
		case StateDone:
			change.Goal.CompletedAt = nil
		default:
			return Change{}, ErrStateConflict
		}
	case StatePaused:
		if g.State != StateActive {
			return Change{}, ErrStateConflict
		}
	case StateDone:
		if g.Kind != KindPlan || (g.State != StateActive && g.State != StatePaused) {
			return Change{}, ErrStateConflict
		}
		t := now.UTC()
		change.Goal.CompletedAt = &t
		headline := pick(zh, "目标已完成", "Goal completed")
		change.AppendRecords = append(change.AppendRecords, Record{
			ID: NewID("grec"), GoalID: g.ID, Trigger: TriggerEdit, Outcome: OutcomeDone, Headline: headline, Summary: headline, Body: headline,
			Metrics: []Metric{}, ObjectIDs: []string{}, StartedAt: t, FinishedAt: t,
		})
	default:
		return Change{}, ErrInvalid
	}
	change.Goal.State = to
	return change, nil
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
// recordID is empty).
func MarkRead(doc Doc, recordID string, now time.Time) (Change, bool) {
	if doc.Goal.UnreadRecordID == "" || (recordID != "" && recordID != doc.Goal.UnreadRecordID) {
		return Change{}, false
	}
	change := Base(doc, now)
	change.Goal.UnreadRecordID = ""
	return change, true
}

// PutNote creates or edits a user note.
func PutNote(doc Doc, noteID, text string, now time.Time) (Change, Note, error) {
	if !doc.Goal.Live() {
		return Change{}, Note{}, ErrNotFound
	}
	text = strings.TrimSpace(text)
	if text == "" || utf8.RuneCountInString(text) > MaxNoteText {
		return Change{}, Note{}, ErrInvalid
	}
	change := Base(doc, now)
	t := now.UTC()
	if noteID == "" {
		if len(doc.LiveNotes()) >= MaxNotes {
			return Change{}, Note{}, ErrInvalid
		}
		note := Note{ID: NewID("gnote"), GoalID: doc.Goal.ID, Text: text, Source: NoteSourceUser, CreatedAt: t, UpdatedAt: t}
		change.PutNotes = []Note{note}
		return change, note, nil
	}
	for _, n := range doc.Notes {
		if n.ID == noteID && n.DeletedAt == nil {
			n.Text, n.UpdatedAt = text, t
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
		return pick(zh, "每日跟进 · ", "Daily check · ") + stamp
	case TriggerManual:
		return pick(zh, "立即跟进 · ", "Check now · ") + stamp
	case TriggerSetup:
		return pick(zh, "开始跟进 · ", "First check · ") + stamp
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

// IsCheckReminder reports a goal's daily-check reminder. These belong to
// their goal: schedule lists and schedule tools never show or change them.
func IsCheckReminder(text string) bool {
	_, ok := ScheduleGoalID(text)
	return ok
}

// NextDailyDue is the next time hh:mm comes in the goal's timezone.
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
