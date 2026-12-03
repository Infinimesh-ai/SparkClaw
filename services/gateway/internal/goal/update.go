package goal

import (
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
		headline = pick(zh, "这次跟进超时了，下个跟进点按时再试", "This check timed out. It will run again at the next check point")
		change.Goal.Flags.ConsecutiveTimeouts++
	}
	t := now.UTC()
	rec := Record{ID: NewID("grec"), GoalID: doc.Goal.ID, Trigger: uc.Trigger, Outcome: OutcomeFailed, Headline: headline, Summary: headline,
		Body: headline, Metrics: []Metric{}, ObjectIDs: []string{}, SessionID: uc.SessionID, RunID: uc.RunID, Error: Truncate(detail, 500),
		StartedAt: orNow(uc.StartedAt, t), FinishedAt: t}
	change.AppendRecords = []Record{rec}
	if change.Goal.Flags.ConsecutiveTimeouts >= TimeoutStreakSuggestion {
		// Suggest narrowing the scope as a decision (design 5.4 step 6).
		b := newBuilder(doc, now)
		b.change = change
		b.addDecision(DecisionDraft{Text: pick(zh, "最近几次跟进都超时了，要不要缩小关注范围？", "The last few checks timed out. Narrow what this goal watches?"),
			Options: []string{pick(zh, "缩小范围", "Narrow it"), pick(zh, "先不改", "Keep as is")}}, OriginUpdate)
		change = b.change
	}
	return change
}

func orNow(t, now time.Time) time.Time {
	if t.IsZero() {
		return now
	}
	return t.UTC()
}
