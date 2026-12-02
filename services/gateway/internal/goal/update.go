package goal

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

// RecordDraft is the record part of a GoalDocUpdate.
type RecordDraft struct {
	Outcome  string      `json:"outcome"`
	Headline string      `json:"headline"`
	Summary  string      `json:"summary"`
	Body     string      `json:"body"`
	Metrics  []Metric    `json:"metrics"`
	Files    []FileDraft `json:"files,omitempty"`
}

// FileDraft is a 产出物 a check produced: a text file the goal keeps as
// its own object under goals/<goal_id>/ in the owner's workspace.
type FileDraft struct {
	Title     string `json:"title"`
	MediaType string `json:"media_type"`
	Content   string `json:"content"`
}

// File limits: text only, a few small files per record.
const (
	MaxFiles      = 3
	MaxFileBytes  = 256 << 10
	MaxFileTitle  = 80
	objectsFolder = "goals"
)

var fileExtensions = map[string]string{"text/markdown": ".md", "text/csv": ".csv", "text/plain": ".txt"}

// ValidFileMediaType reports a media type a record file may have.
func ValidFileMediaType(mediaType string) bool {
	_, ok := fileExtensions[mediaType]
	return ok
}

// ObjectDir is the workspace-relative folder of a goal's objects.
func ObjectDir(goalID string) string { return objectsFolder + "/" + goalID }

// Update is GoalDocUpdate, the goal workflow's structured output. Every
// part may be empty (design 5.3).
type Update struct {
	Status   *Status      `json:"status,omitempty"`
	Record   *RecordDraft `json:"record,omitempty"`
	NotesAdd []string     `json:"notes_add,omitempty"`
	Settings *Settings    `json:"settings,omitempty"`
}

// Empty reports whether the update writes nothing.
func (u Update) Empty() bool {
	return u.Status == nil && u.Record == nil && len(nonEmpty(u.NotesAdd)) == 0 && (u.Settings == nil || u.Settings.empty())
}

// UpdateContext is where an update was produced.
type UpdateContext struct {
	Operation string
	Trigger   string
	SessionID string
	RunID     string
	StartedAt time.Time
	// Objects are files of this run already copied into the goal.
	Objects []Object
}

func nonEmpty(values []string) []string {
	out := []string{}
	for _, v := range values {
		if v = strings.TrimSpace(v); v != "" {
			out = append(out, v)
		}
	}
	return out
}

func tooLong(s string, n int) bool { return utf8.RuneCountInString(s) > n }

var workflowOutcomes = []string{OutcomeChanged, OutcomeUnchanged, OutcomeFocus, OutcomeNeedsInput, OutcomeDone}

// ValidateUpdate checks an update against what its operation may write:
// view writes nothing; discuss writes notes, or settings with an adjusted
// record when the owner asked for a change; edit writes settings with an
// adjusted record; update must carry a record; note writes notes only;
// create (setup) writes settings and notes.
func ValidateUpdate(operation string, u Update) error {
	hasSettings := u.Settings != nil && !u.Settings.empty()
	hasNotes := len(nonEmpty(u.NotesAdd)) > 0
	adjusted := u.Record != nil && u.Record.Outcome == OutcomeAdjusted
	switch operation {
	case OperationView:
		if !u.Empty() {
			return invalid("view must not write the goal")
		}
	case OperationDiscuss:
		if u.Status != nil {
			return invalid("discuss must not overwrite the status")
		}
		if hasSettings != adjusted || (u.Record != nil && !adjusted) {
			return invalid("discuss writes settings only with an adjusted record")
		}
	case OperationEdit:
		if !hasSettings || !adjusted || u.Status != nil {
			return invalid("edit must carry settings and an adjusted record")
		}
	case OperationUpdate:
		if u.Record == nil || hasSettings {
			return invalid("update must carry a record and no settings")
		}
		if !contains(workflowOutcomes, u.Record.Outcome) {
			return invalid("update record outcome is not allowed")
		}
	case OperationNote:
		if u.Status != nil || u.Record != nil || hasSettings {
			return invalid("note writes notes only")
		}
	case OperationCreate:
		if u.Status != nil || u.Record != nil {
			return invalid("setup writes the summary only")
		}
	default:
		return invalid("unknown operation")
	}
	_ = hasNotes
	if u.Status != nil {
		if err := validateStatus(*u.Status); err != nil {
			return err
		}
	}
	if r := u.Record; r != nil {
		if !ValidOutcome(r.Outcome) || strings.TrimSpace(r.Headline) == "" || tooLong(r.Headline, MaxHeadline) || tooLong(r.Summary, MaxSummary) || tooLong(r.Body, MaxBody) {
			return invalid("record is incomplete or too long")
		}
		if err := validateMetrics(r.Metrics); err != nil {
			return err
		}
		if len(r.Files) > 0 && operation != OperationUpdate {
			return invalid("only a check produces files")
		}
		if len(r.Files) > MaxFiles {
			return invalid("too many files")
		}
		for _, f := range r.Files {
			if strings.TrimSpace(f.Title) == "" || tooLong(f.Title, MaxFileTitle) || !ValidFileMediaType(f.MediaType) || f.Content == "" || len(f.Content) > MaxFileBytes || !utf8.ValidString(f.Content) {
				return invalid("file is empty, too large or not text")
			}
		}
	}
	for _, n := range u.NotesAdd {
		if tooLong(n, MaxNoteText) {
			return invalid("note is too long")
		}
	}
	if len(u.NotesAdd) > 20 {
		return invalid("too many notes")
	}
	return nil
}

type validationError struct{ reason string }

func (e validationError) Error() string { return "goal_invalid: " + e.reason }
func (e validationError) Unwrap() error { return ErrInvalid }

func invalid(reason string) error { return validationError{reason} }

func validateMetrics(metrics []Metric) error {
	if len(metrics) > MaxMetrics {
		return invalid("at most 6 metrics")
	}
	for _, m := range metrics {
		if strings.TrimSpace(m.Label) == "" || tooLong(m.Label, 40) || tooLong(m.Value, 40) {
			return invalid("metric label and value are required and short")
		}
		if m.Trend != "" && m.Trend != "up" && m.Trend != "down" {
			return invalid("metric trend must be up, down or empty")
		}
	}
	return nil
}

func validateStatus(s Status) error {
	if strings.TrimSpace(s.Headline) == "" || tooLong(s.Headline, MaxHeadline) || tooLong(s.Summary, MaxSummary) {
		return invalid("status headline is required and short")
	}
	if err := validateMetrics(s.Metrics); err != nil {
		return err
	}
	if len(s.NextSteps) > MaxNextSteps || len(s.Actions) > MaxActions || len(s.FocusHits) > MaxFocusHits {
		return invalid("too many next steps, actions or focus hits")
	}
	for _, a := range s.Actions {
		if strings.TrimSpace(a.Label) == "" || strings.TrimSpace(a.Send) == "" || tooLong(a.Label, 30) || tooLong(a.Send, 500) {
			return invalid("action needs a short label and text to send")
		}
	}
	if p := s.Progress; p != nil && (p.Target < 0 || p.Current < 0 || tooLong(p.Unit, 20) || tooLong(p.Label, 60)) {
		return invalid("progress is invalid")
	}
	return nil
}

func cleanStatus(s Status) Status {
	s.Headline, s.Summary = strings.TrimSpace(s.Headline), strings.TrimSpace(s.Summary)
	s.NextSteps = nonEmpty(s.NextSteps)
	s.FocusHits = nonEmpty(s.FocusHits)
	if s.Metrics == nil {
		s.Metrics = []Metric{}
	}
	if s.Actions == nil {
		s.Actions = []Action{}
	}
	return s
}

// ApplyUpdate validates an update and turns it into one change. The
// disclaimer of the goal's category is appended to the record body here,
// never by the model. It returns the appended record, if any.
func ApplyUpdate(doc Doc, uc UpdateContext, u Update, now time.Time) (Change, *Record, error) {
	if !doc.Goal.Live() {
		return Change{}, nil, ErrNotFound
	}
	if err := ValidateUpdate(uc.Operation, u); err != nil {
		return Change{}, nil, err
	}
	change := Base(doc, now)
	t := now.UTC()
	started := uc.StartedAt
	if started.IsZero() {
		started = t
	}
	if u.Settings != nil && !u.Settings.empty() {
		if _, err := applySettings(&change.Goal, *u.Settings); err != nil {
			return Change{}, nil, err
		}
	}
	var record *Record
	if r := u.Record; r != nil {
		objectIDs := []string{}
		for _, o := range uc.Objects {
			objectIDs = append(objectIDs, o.ID)
		}
		metrics := r.Metrics
		if metrics == nil {
			metrics = []Metric{}
		}
		body := strings.TrimSpace(r.Body)
		if body == "" {
			body = strings.TrimSpace(r.Summary)
		}
		if body == "" {
			body = strings.TrimSpace(r.Headline)
		}
		recordID := NewID("grec")
		for i, f := range r.Files {
			object := Object{ID: NewID("gobj"), GoalID: doc.Goal.ID, Title: strings.TrimSpace(f.Title), Kind: f.MediaType,
				Path: fmt.Sprintf("%s/%s-%d%s", ObjectDir(doc.Goal.ID), recordID, i+1, fileExtensions[f.MediaType]), CreatedAt: t, UpdatedAt: t}
			objectIDs = append(objectIDs, object.ID)
			change.PutObjects = append(change.PutObjects, object)
			change.Files = append(change.Files, FileWrite{Path: object.Path, Content: []byte(f.Content)})
		}
		rec := Record{
			ID: recordID, GoalID: doc.Goal.ID, Trigger: uc.Trigger, Outcome: r.Outcome,
			Headline: strings.TrimSpace(r.Headline), Summary: strings.TrimSpace(r.Summary),
			Body: WithDisclaimer(body, change.Goal.Category, change.Goal.Language), Metrics: metrics, ObjectIDs: objectIDs,
			SessionID: uc.SessionID, RunID: uc.RunID, StartedAt: started.UTC(), FinishedAt: t,
		}
		record = &rec
		change.AppendRecords = []Record{rec}
		change.PutObjects = append(change.PutObjects, uc.Objects...)
		if marksUnread(uc.Trigger) {
			change.Goal.UnreadRecordID = rec.ID
		}
	}
	if u.Status != nil {
		s := cleanStatus(*u.Status)
		s.AsOf = t.Format(time.RFC3339)
		if record != nil {
			s.RecordID = record.ID
		}
		change.Goal.Status = s
	}
	if uc.Operation == OperationUpdate {
		// A successful check clears the quota and timeout flags (5.4).
		change.Goal.Flags = Flags{}
	}
	existing := map[string]bool{}
	for _, n := range doc.LiveNotes() {
		existing[strings.TrimSpace(n.Text)] = true
	}
	for _, text := range nonEmpty(u.NotesAdd) {
		if existing[text] || len(doc.LiveNotes())+len(change.PutNotes) >= MaxNotes {
			continue
		}
		existing[text] = true
		change.PutNotes = append(change.PutNotes, Note{ID: NewID("gnote"), GoalID: doc.Goal.ID, Text: text, Source: NoteSourceWorkflow, SessionID: uc.SessionID, CreatedAt: t, UpdatedAt: t})
	}
	return change, record, nil
}

func marksUnread(trigger string) bool {
	return trigger == TriggerSchedule || trigger == TriggerManual || trigger == TriggerSetup || trigger == TriggerMainChat
}

// QuotaRecord is a check that could not search: no data is made up and the
// status is kept; the goal is flagged until the next success (5.4).
func QuotaRecord(doc Doc, uc UpdateContext, now time.Time) Change {
	change := Base(doc, now)
	zh := doc.Goal.Language == "zh"
	headline := pick(zh, "Info 搜索额度用完，今天没能更新", "Info search quota ran out, so today's check could not update")
	t := now.UTC()
	rec := Record{ID: NewID("grec"), GoalID: doc.Goal.ID, Trigger: uc.Trigger, Outcome: OutcomeQuota, Headline: headline, Summary: headline,
		Body: headline, Metrics: []Metric{}, ObjectIDs: []string{}, SessionID: uc.SessionID, RunID: uc.RunID, StartedAt: orNow(uc.StartedAt, t), FinishedAt: t}
	change.AppendRecords = []Record{rec}
	change.Goal.Flags.QuotaExhausted = true
	if marksUnread(uc.Trigger) {
		change.Goal.UnreadRecordID = rec.ID
	}
	return change
}

// FailedRecord records a failed check. A timeout counts toward the streak
// after which the next steps suggest narrowing the brief.
func FailedRecord(doc Doc, uc UpdateContext, timeout bool, detail string, now time.Time) Change {
	change := Base(doc, now)
	zh := doc.Goal.Language == "zh"
	headline := pick(zh, "这次跟进没有完成，可以稍后重试", "This check did not finish. Try again later")
	if timeout {
		headline = pick(zh, "这次跟进超时了，明天按时再试", "This check timed out. It will run again at the usual time tomorrow")
		change.Goal.Flags.ConsecutiveTimeouts++
	}
	t := now.UTC()
	rec := Record{ID: NewID("grec"), GoalID: doc.Goal.ID, Trigger: uc.Trigger, Outcome: OutcomeFailed, Headline: headline, Summary: headline,
		Body: headline, Metrics: []Metric{}, ObjectIDs: []string{}, SessionID: uc.SessionID, RunID: uc.RunID, Error: Truncate(detail, 500),
		StartedAt: orNow(uc.StartedAt, t), FinishedAt: t}
	change.AppendRecords = []Record{rec}
	if change.Goal.Flags.ConsecutiveTimeouts >= TimeoutStreakSuggestion {
		hint := pick(zh, "最近几次跟进都超时了，建议把委托范围缩小一些", "The last few checks timed out. Consider narrowing the brief")
		if !contains(change.Goal.Status.NextSteps, hint) {
			steps := append([]string{hint}, change.Goal.Status.NextSteps...)
			if len(steps) > MaxNextSteps {
				steps = steps[:MaxNextSteps]
			}
			change.Goal.Status.NextSteps = steps
		}
	}
	return change
}

func orNow(t, now time.Time) time.Time {
	if t.IsZero() {
		return now
	}
	return t.UTC()
}
