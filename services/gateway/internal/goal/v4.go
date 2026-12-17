package goal

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Version 4 of the goal document (JingSi docs/goals-design.md 4.1, 5.8):
// no kinds; requirements confirmed at setup; watch items decide what is
// fetched and what is asked; asks and decisions; digests from reviews.

const (
	CadenceDaily      = "daily"
	CadenceEveryNDays = "every_n_days"
	CadenceWeekdays   = "weekdays"

	SourceExternal = "external"
	SourceUser     = "user"
	SourceDerived  = "derived"

	QuestionAsk    = "ask"
	QuestionDecide = "decide"

	QuestionOpen      = "open"
	QuestionAnswered  = "answered"
	QuestionExpired   = "expired"
	QuestionDismissed = "dismissed"

	OriginUpdate = "update"
	OriginReview = "review"

	WhoUser   = "user"
	WhoJingSi = "jingsi"

	StatePending = "pending"
	StateDoing   = "doing"
	StateDoneTo  = "done"

	MaxWatchItems    = 12
	MaxBoundaries    = 8
	MaxStages        = 8
	MaxActionsPlan   = 6
	MaxOptions       = 4
	MaxOpenDecisions = 6
	MaxAsksPerRun    = 4
	MaxReportStyle   = 500
	MaxDoneCriteria  = 300
	// ProposalQuietDays: a declined proposal is not made again for 30 days
	// (design 4.13).
	ProposalQuietDays = 30
)

// Review thresholds (design 5.6). Backend configuration; tests change them.
var (
	ReviewMinRecords      = 7
	ReviewMinDays         = 7
	ReviewMaxUnsummarized = 10
	DigestMaxChars        = 1500
)

// Cadence is the follow-up rhythm confirmed at setup. Weekdays are 1..7,
// 1 = Monday. The reminder recurrence is derived from it; the model never
// writes a recurrence string.
type Cadence struct {
	Kind     string `json:"kind"`
	N        int    `json:"n,omitempty"`
	Weekdays []int  `json:"weekdays,omitempty"`
	Time     string `json:"time"`
}

// Provenance is where one piece of outside data came from (design 4.10).
type Provenance struct {
	Source    string `json:"source"`
	Need      string `json:"need"`
	FetchedAt string `json:"fetched_at"`
	URL       string `json:"url"`
}

// Target is a watch item's goal value; with it progress can be computed.
type Target struct {
	Value  float64 `json:"value"`
	Unit   string  `json:"unit,omitempty"`
	Period string  `json:"period,omitempty"`
}

// WatchItem is one thing a goal keeps an eye on (design 4.10). Source says
// whether it is fetched (external), asked (user) or computed (derived).
type WatchItem struct {
	ID         string       `json:"id"`
	GoalID     string       `json:"goal_id"`
	Position   int          `json:"position"`
	Name       string       `json:"name"`
	Need       string       `json:"need"`
	Source     string       `json:"source"`
	SourceID   string       `json:"source_id,omitempty"`
	Freshness  string       `json:"freshness,omitempty"`
	Value      string       `json:"value,omitempty"`
	ValueAt    *time.Time   `json:"value_at,omitempty"`
	Provenance []Provenance `json:"provenance,omitempty"`
	Target     *Target      `json:"target,omitempty"`
	FocusRule  string       `json:"focus_rule,omitempty"`
	RemovedAt  *time.Time   `json:"removed_at,omitempty"`
	// SourceSpec says how an external item is fetched from mail or the
	// shopping platforms; nil for search (source_spec.go).
	SourceSpec *SourceSpec `json:"source_spec,omitempty"`
}

// Stage is one stage or milestone of a plan.
type Stage struct {
	Title string `json:"title"`
	State string `json:"state"`
}

// PlanAction is one current action; Who is user or jingsi.
type PlanAction struct {
	Text  string `json:"text"`
	Who   string `json:"who"`
	State string `json:"state"`
}

// Plan is the plan section; empty for goals without a plan.
type Plan struct {
	Stages         []Stage      `json:"stages"`
	CurrentActions []PlanAction `json:"current_actions"`
}

// Proposal is a change JingSi proposes inside a decision: the same scope as
// edit. Accepting it writes it without the model. Before keeps the values
// it was based on; a proposal whose base changed since is stale.
type Proposal struct {
	Requirements *RequirementsPatch `json:"requirements,omitempty"`
	WatchItems   []WatchItemOp      `json:"watch_items,omitempty"`
	Plan         *Plan              `json:"plan,omitempty"`
	End          bool               `json:"end,omitempty"`
	Before       string             `json:"before,omitempty"`
}

// Question is an ask (a fact only the owner knows; expires at the next
// check point) or a decision (waits until answered or dismissed).
type Question struct {
	ID        string     `json:"id"`
	GoalID    string     `json:"goal_id"`
	Kind      string     `json:"kind"`
	Text      string     `json:"text"`
	Options   []string   `json:"options"`
	ItemID    string     `json:"item_id,omitempty"`
	RecordID  string     `json:"record_id,omitempty"`
	Origin    string     `json:"origin"`
	Proposal  *Proposal  `json:"proposal,omitempty"`
	State     string     `json:"state"`
	Answer    string     `json:"answer,omitempty"`
	CreatedAt time.Time  `json:"created_at"`
	ClosedAt  *time.Time `json:"closed_at,omitempty"`
}

// Digest is a 阶段总结 written by a review.
type Digest struct {
	ID         string    `json:"id"`
	GoalID     string    `json:"goal_id"`
	RecordID   string    `json:"record_id"`
	FromSeq    int64     `json:"from_seq"`
	ToSeq      int64     `json:"to_seq"`
	PeriodFrom string    `json:"period_from"`
	PeriodTo   string    `json:"period_to"`
	Summary    string    `json:"summary"`
	Progress   string    `json:"progress"`
	Patterns   []string  `json:"patterns"`
	Body       string    `json:"body"`
	CreatedAt  time.Time `json:"created_at"`
}

// RecordPatch changes an existing record. Empty fields are kept.
type RecordPatch struct {
	ID          string
	Outcome     string
	Headline    string
	Summary     string
	Body        string
	Metrics     []Metric
	CompletedAt *time.Time
}

// ---------- cadence ----------

// Valid reports a complete cadence.
func (c Cadence) Valid() bool {
	if !ValidDailyTime(c.Time) {
		return false
	}
	switch c.Kind {
	case CadenceDaily:
		return true
	case CadenceEveryNDays:
		return c.N >= 2 && c.N <= 90
	case CadenceWeekdays:
		if len(c.Weekdays) == 0 || len(c.Weekdays) > 7 {
			return false
		}
		seen := map[int]bool{}
		for _, d := range c.Weekdays {
			if d < 1 || d > 7 || seen[d] {
				return false
			}
			seen[d] = true
		}
		return true
	}
	return false
}

// Normalize sorts the weekdays and drops fields the kind does not use.
func (c Cadence) Normalize() Cadence {
	c.Time = strings.TrimSpace(c.Time)
	switch c.Kind {
	case CadenceDaily:
		c.N, c.Weekdays = 0, nil
	case CadenceEveryNDays:
		c.Weekdays = nil
	case CadenceWeekdays:
		c.N = 0
		days := append([]int(nil), c.Weekdays...)
		sort.Ints(days)
		if len(days) == 7 {
			return Cadence{Kind: CadenceDaily, Time: c.Time}
		}
		c.Weekdays = days
	}
	return c
}

// DailyCadence is the cadence of a version 3 goal's daily time.
func DailyCadence(t string) Cadence { return Cadence{Kind: CadenceDaily, Time: t} }

// Recurrence is the reminder rule of the cadence (design 5.4).
func (c Cadence) Recurrence() string {
	switch c.Kind {
	case CadenceEveryNDays:
		return fmt.Sprintf("every %d days", c.N)
	case CadenceWeekdays:
		parts := []string{}
		for _, d := range c.Weekdays {
			parts = append(parts, strconv.Itoa(d))
		}
		return "weekdays:" + strings.Join(parts, ",")
	}
	return "daily"
}

// Same reports equal cadences.
func (c Cadence) Same(o Cadence) bool {
	a, b := c.Normalize(), o.Normalize()
	if a.Kind != b.Kind || a.N != b.N || a.Time != b.Time || len(a.Weekdays) != len(b.Weekdays) {
		return false
	}
	for i := range a.Weekdays {
		if a.Weekdays[i] != b.Weekdays[i] {
			return false
		}
	}
	return true
}

// NextDue is the first check point of the cadence after now in timezone.
func (c Cadence) NextDue(timezone string, now time.Time) time.Time {
	loc, err := time.LoadLocation(timezone)
	if err != nil {
		loc = time.UTC
	}
	var h, m int
	fmt.Sscanf(c.Time, "%d:%d", &h, &m)
	local := now.In(loc)
	days := map[time.Weekday]bool{}
	if c.Kind == CadenceWeekdays {
		for _, d := range c.Weekdays {
			days[time.Weekday(d%7)] = true
		}
	}
	for i := 0; i < 9; i++ {
		due := time.Date(local.Year(), local.Month(), local.Day()+i, h, m, 0, 0, loc)
		if !due.After(now) {
			continue
		}
		if c.Kind == CadenceWeekdays && !days[due.Weekday()] {
			continue
		}
		return due.UTC()
	}
	return time.Date(local.Year(), local.Month(), local.Day()+1, h, m, 0, 0, loc).UTC()
}

var weekdayNamesZH = []string{"", "一", "二", "三", "四", "五", "六", "日"}
var weekdayNamesEN = []string{"", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat", "Sun"}

// Text is the plain-language cadence, such as 每周一三五 21:00.
func (c Cadence) Text(zh bool) string {
	c = c.Normalize()
	switch c.Kind {
	case CadenceEveryNDays:
		return pick(zh, fmt.Sprintf("每 %d 天 %s", c.N, c.Time), fmt.Sprintf("Every %d days at %s", c.N, c.Time))
	case CadenceWeekdays:
		if len(c.Weekdays) == 5 && c.Weekdays[0] == 1 && c.Weekdays[4] == 5 {
			return pick(zh, "每个工作日 "+c.Time, "Weekdays at "+c.Time)
		}
		if len(c.Weekdays) == 2 && c.Weekdays[0] == 6 && c.Weekdays[1] == 7 {
			return pick(zh, "每周末 "+c.Time, "Weekends at "+c.Time)
		}
		var zhDays, enDays []string
		for _, d := range c.Weekdays {
			zhDays = append(zhDays, weekdayNamesZH[d])
			enDays = append(enDays, weekdayNamesEN[d])
		}
		return pick(zh, "每周"+strings.Join(zhDays, "")+" "+c.Time, "Every "+strings.Join(enDays, ", ")+" at "+c.Time)
	}
	return pick(zh, "每天 "+c.Time, "Daily at "+c.Time)
}

var (
	cadenceTimePattern = regexp.MustCompile(`(上午|早上|早晨|下午|晚上|傍晚|中午|夜里|凌晨)?\s*([01]?[0-9]|2[0-3])\s*(?:[:：点]\s*([0-5][0-9]|半)?)\s*(?:分)?\s*(am|pm)?`)
	everyNPattern      = regexp.MustCompile(`(?i)(?:每|every)\s*(\d{1,2})\s*(?:天|日|days?)`)
	weekdayListPattern = regexp.MustCompile(`(?:每周|每星期|周|星期|礼拜)([一二三四五六日天、,，和及与]+)`)
	enWeekdays         = map[string]int{"mon": 1, "tue": 2, "wed": 3, "thu": 4, "fri": 5, "sat": 6, "sun": 7}
	enWeekdayPattern   = regexp.MustCompile(`(?i)\b(mon|tue|wed|thu|fri|sat|sun)[a-z]*\b`)
)

// ParseCadence reads a plain-language cadence line, as the phone's cadence
// picker writes it into the questionnaire answer (每周一三五 21:00, 每个工作日
// 17:40, 每 3 天 08:00, 每天 21:00, Weekdays at 17:40). false when the text
// names no time.
func ParseCadence(text string) (Cadence, bool) {
	text = strings.TrimSpace(text)
	if text == "" {
		return Cadence{}, false
	}
	t, ok := parseClock(text)
	if !ok {
		return Cadence{}, false
	}
	lower := strings.ToLower(text)
	switch {
	case strings.Contains(text, "工作日") || strings.Contains(lower, "weekday") || strings.Contains(lower, "workday"):
		return Cadence{Kind: CadenceWeekdays, Weekdays: []int{1, 2, 3, 4, 5}, Time: t}, true
	case strings.Contains(text, "周末") || strings.Contains(lower, "weekend"):
		return Cadence{Kind: CadenceWeekdays, Weekdays: []int{6, 7}, Time: t}, true
	}
	if m := everyNPattern.FindStringSubmatch(text); m != nil {
		if n, _ := strconv.Atoi(m[1]); n >= 2 {
			return Cadence{Kind: CadenceEveryNDays, N: n, Time: t}, true
		}
		return Cadence{Kind: CadenceDaily, Time: t}, true
	}
	if m := weekdayListPattern.FindStringSubmatch(text); m != nil {
		days := []int{}
		for _, r := range m[1] {
			switch r {
			case '一':
				days = append(days, 1)
			case '二':
				days = append(days, 2)
			case '三':
				days = append(days, 3)
			case '四':
				days = append(days, 4)
			case '五':
				days = append(days, 5)
			case '六':
				days = append(days, 6)
			case '日', '天':
				days = append(days, 7)
			}
		}
		if c := (Cadence{Kind: CadenceWeekdays, Weekdays: dedupeInts(days), Time: t}).Normalize(); c.Valid() {
			return c, true
		}
	}
	if ms := enWeekdayPattern.FindAllStringSubmatch(lower, -1); len(ms) > 0 {
		days := []int{}
		for _, m := range ms {
			days = append(days, enWeekdays[strings.ToLower(m[1])])
		}
		if c := (Cadence{Kind: CadenceWeekdays, Weekdays: dedupeInts(days), Time: t}).Normalize(); c.Valid() {
			return c, true
		}
	}
	if strings.Contains(text, "每天") || strings.Contains(text, "每日") || strings.Contains(text, "每晚") || strings.Contains(text, "每早") || strings.Contains(lower, "daily") || strings.Contains(lower, "every day") {
		return Cadence{Kind: CadenceDaily, Time: t}, true
	}
	return Cadence{}, false
}

func dedupeInts(values []int) []int {
	seen := map[int]bool{}
	out := []int{}
	for _, v := range values {
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}

func parseClock(text string) (string, bool) {
	m := cadenceTimePattern.FindStringSubmatch(text)
	if m == nil {
		return "", false
	}
	h, _ := strconv.Atoi(m[2])
	minute := 0
	switch m[3] {
	case "":
	case "半":
		minute = 30
	default:
		minute, _ = strconv.Atoi(m[3])
	}
	switch {
	case (m[1] == "下午" || m[1] == "晚上" || m[1] == "傍晚" || m[1] == "夜里" || strings.EqualFold(m[4], "pm")) && h < 12:
		h += 12
	case strings.EqualFold(m[4], "am") && h == 12:
		h = 0
	}
	if h > 23 {
		return "", false
	}
	return fmt.Sprintf("%02d:%02d", h, minute), true
}

// ---------- watch items ----------

// LiveWatchItems are the watch items not removed, in position order.
func (d Doc) LiveWatchItems() []WatchItem {
	out := []WatchItem{}
	for _, w := range d.WatchItems {
		if w.RemovedAt == nil {
			out = append(out, w)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Position < out[j].Position })
	return out
}

// WatchItem finds a live watch item.
func (d Doc) WatchItem(id string) (WatchItem, bool) {
	for _, w := range d.LiveWatchItems() {
		if w.ID == id {
			return w, true
		}
	}
	return WatchItem{}, false
}

var freshnessPattern = regexp.MustCompile(`^(\d{1,3})([hdw])$`)

// ParseFreshness reads a freshness such as 7d, 12h or 2w; zero means the
// item follows the cadence (stale at every check point).
func ParseFreshness(s string) (time.Duration, bool) {
	s = strings.TrimSpace(strings.ToLower(s))
	if s == "" {
		return 0, true
	}
	m := freshnessPattern.FindStringSubmatch(s)
	if m == nil {
		return 0, false
	}
	n, _ := strconv.Atoi(m[1])
	unit := map[string]time.Duration{"h": time.Hour, "d": 24 * time.Hour, "w": 7 * 24 * time.Hour}[m[2]]
	return time.Duration(n) * unit, n > 0
}

// Stale reports whether a watch item needs new information at a check
// point: never fetched, following the cadence, or older than its
// freshness. A small allowance keeps a 7d item fetched weekly.
func (w WatchItem) Stale(now time.Time) bool {
	if w.ValueAt == nil {
		return true
	}
	d, _ := ParseFreshness(w.Freshness)
	if d == 0 {
		return true
	}
	return now.Sub(*w.ValueAt) >= d-time.Hour
}

// StaleItems lists the live items of source that are stale. A manual check
// treats every external item as stale (design 5.4).
func (d Doc) StaleItems(source string, manual bool, now time.Time) []WatchItem {
	out := []WatchItem{}
	for _, w := range d.LiveWatchItems() {
		if w.Source != source {
			continue
		}
		if (manual && source == SourceExternal) || w.Stale(now) {
			out = append(out, w)
		}
	}
	return out
}

// ---------- questions ----------

// OpenQuestions lists the open questions of a kind, oldest first.
func (d Doc) OpenQuestions(kind string) []Question {
	out := []Question{}
	for _, q := range d.Questions {
		if q.State == QuestionOpen && (kind == "" || q.Kind == kind) {
			out = append(out, q)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })
	return out
}

// Question finds a question of the goal.
func (d Doc) Question(id string) (Question, bool) {
	for _, q := range d.Questions {
		if q.ID == id {
			return q, true
		}
	}
	return Question{}, false
}

// NeedsInput is 需要你决定: an open decision (design 5.3).
func (d Doc) NeedsInput() bool { return len(d.OpenQuestions(QuestionDecide)) > 0 }

// Awaiting is 等你汇报: an open ask.
func (d Doc) Awaiting() bool { return len(d.OpenQuestions(QuestionAsk)) > 0 }

// LatestDigest is the newest digest.
func (d Doc) LatestDigest() (Digest, bool) {
	if len(d.Digests) == 0 {
		return Digest{}, false
	}
	latest := d.Digests[0]
	for _, x := range d.Digests[1:] {
		if x.ToSeq > latest.ToSeq || (x.ToSeq == latest.ToSeq && x.CreatedAt.After(latest.CreatedAt)) {
			latest = x
		}
	}
	return latest, true
}

// ModelRecords are the records the model reads: those after the latest
// digest, newest first, at most ReviewMaxUnsummarized (design 4.11).
func (d Doc) ModelRecords() []Record {
	var after int64
	if dg, ok := d.LatestDigest(); ok {
		after = dg.ToSeq
	}
	out := []Record{}
	for _, r := range d.Records {
		if r.Seq <= after || r.Outcome == OutcomeDigest {
			continue
		}
		if len(out) >= ReviewMaxUnsummarized {
			break
		}
		out = append(out, r)
	}
	return out
}

// ReviewDue reports whether the backend should queue a review after a
// record was written (design 4.11): 7 records since the last review, 7
// days since it with new records, or more records than the model reads.
func ReviewDue(d Doc, now time.Time) bool {
	if d.Unreviewed == 0 || d.Goal.Flags.ReviewQueued || !d.Goal.Live() {
		return false
	}
	if d.Unreviewed > ReviewMaxUnsummarized || d.Unreviewed >= ReviewMinRecords {
		return true
	}
	since := d.Goal.CreatedAt
	if dg, ok := d.LatestDigest(); ok {
		since = dg.CreatedAt
	}
	return now.Sub(since) >= time.Duration(ReviewMinDays)*24*time.Hour
}

// ---------- derived fields for phones that predate version 4 ----------

// DerivedKind is the version 3 kind old phones read: plan when the goal
// asks the owner or has an end, track otherwise.
func (d Doc) DerivedKind() string {
	items := d.LiveWatchItems()
	ends := d.Goal.DoneCriteria != "" && !IsOngoingDone(d.Goal.DoneCriteria)
	if len(items) == 0 && !ends && ValidKind(d.Goal.Kind) {
		return d.Goal.Kind
	}
	if ends {
		return KindPlan
	}
	for _, w := range items {
		if w.Source == SourceUser {
			return KindPlan
		}
	}
	return KindTrack
}

// DerivedNextSteps is 接下来 for old phones: open decisions, then the
// plan's current actions that are not done.
func (d Doc) DerivedNextSteps() []string {
	out := []string{}
	for _, q := range d.OpenQuestions(QuestionDecide) {
		out = append(out, q.Text)
	}
	for _, a := range d.Goal.Plan.CurrentActions {
		if a.State != StateDoneTo && strings.TrimSpace(a.Text) != "" {
			out = append(out, a.Text)
		}
	}
	if len(out) == 0 {
		out = append(out, nonEmpty(d.Goal.Status.NextSteps)...)
	}
	if len(out) > MaxNextSteps {
		out = out[:MaxNextSteps]
	}
	return out
}

// DerivedActions are buttons for old phones: the options of the first open
// decision, else of the first open ask; tapping one sends its text as
// discussion, which the workflow reads as the answer.
func (d Doc) DerivedActions() []Action {
	qs := append(d.OpenQuestions(QuestionDecide), d.OpenQuestions(QuestionAsk)...)
	out := []Action{}
	if len(qs) == 0 {
		return out
	}
	q := qs[0]
	zh := d.Goal.Language != "en"
	for _, o := range q.Options {
		if len(out) >= MaxActions {
			break
		}
		out = append(out, Action{Label: Truncate(o, 30), Send: Truncate(q.Text+pick(zh, "：", ": ")+o, 500)})
	}
	return out
}

// ---------- requirements in plain language ----------

// RequirementLines is the plain-language 要求 (design 4.4, 4.6).
type RequirementLines struct {
	Watch      []string `json:"watch"`
	Ask        []string `json:"ask"`
	Boundaries []string `json:"boundaries"`
	Done       string   `json:"done"`
	Cadence    string   `json:"cadence"`
	Report     string   `json:"report"`
}

func itemLine(w WatchItem, zh bool) string {
	line := strings.TrimSpace(w.Name)
	if need := strings.TrimSpace(w.Need); need != "" && need != line {
		if line == "" {
			line = need
		} else {
			line += pick(zh, "：", ": ") + need
		}
	}
	if w.Target != nil && w.Target.Value > 0 {
		target := strconv.FormatFloat(w.Target.Value, 'f', -1, 64) + w.Target.Unit
		if p := TargetPeriodText(w.Target.Period, zh); p != "" {
			target = p + " " + target
		}
		line += pick(zh, "（目标："+target+"）", " (target: "+target+")")
	}
	if w.FocusRule != "" {
		line += pick(zh, "；"+w.FocusRule+" 时标为重点", "; flagged when "+w.FocusRule)
	}
	return line
}

var periodCode = regexp.MustCompile(`^(\d+)\s*([dwmyDWMY])$`)

// TargetPeriodText is a target's period in plain words: the model writes
// codes such as "1y" or "3m" ("一年内", "3 个月内"); any other text is kept.
func TargetPeriodText(period string, zh bool) string {
	period = strings.TrimSpace(period)
	m := periodCode.FindStringSubmatch(period)
	if m == nil {
		return period
	}
	n := m[1]
	unit := map[string][2]string{"d": {"天", "day"}, "w": {"周", "week"}, "m": {"个月", "month"}, "y": {"年", "year"}}[strings.ToLower(m[2])]
	if zh {
		if n == "1" {
			return map[string]string{"d": "一天内", "w": "一周内", "m": "一个月内", "y": "一年内"}[strings.ToLower(m[2])]
		}
		return n + " " + unit[0] + "内"
	}
	if n == "1" {
		return "within a " + unit[1]
	}
	return "within " + n + " " + unit[1] + "s"
}

// Requirements builds the plain-language requirements of a goal.
func (d Doc) Requirements() RequirementLines {
	g := d.Goal
	zh := g.Language != "en"
	out := RequirementLines{Watch: []string{}, Ask: []string{}, Boundaries: nonEmpty(g.Boundaries)}
	for _, w := range d.LiveWatchItems() {
		switch w.Source {
		case SourceUser:
			out.Ask = append(out.Ask, itemLine(w, zh))
		case SourceExternal:
			out.Watch = append(out.Watch, itemLine(w, zh))
		default:
			out.Watch = append(out.Watch, itemLine(w, zh)+pick(zh, "（由记录推算）", " (computed from the records)"))
		}
	}
	out.Done = strings.TrimSpace(g.DoneCriteria)
	if out.Done == "" {
		out.Done = pick(zh, "持续关注，没有终点", "Ongoing, no end")
	}
	cadence := g.Cadence
	if !cadence.Valid() {
		cadence = DailyCadence(g.DailyTime)
	}
	out.Cadence = cadence.Text(zh)
	report := strings.TrimSpace(g.ReportStyle)
	rules := []string{}
	for _, r := range g.FocusRules {
		rules = append(rules, r.Text)
	}
	if len(rules) > 0 {
		focus := pick(zh, "重点关注：", "Flag: ") + strings.Join(rules, pick(zh, "；", "; "))
		if report == "" {
			report = focus
		} else {
			report += pick(zh, "；", "; ") + focus
		}
	}
	out.Report = report
	return out
}

// AllFocusRules are the goal-level conditions plus each item's own, as old
// phones read focus_rules (design 5.8).
func (d Doc) AllFocusRules() []FocusRule {
	out := append([]FocusRule{}, d.Goal.FocusRules...)
	for _, w := range d.LiveWatchItems() {
		if w.FocusRule != "" {
			out = append(out, FocusRule{Text: w.Name + pick(d.Goal.Language != "en", "：", ": ") + w.FocusRule})
		}
	}
	return out
}

// ---------- setup completeness ----------

// SetupGaps lists which of the five setup topics are still missing
// (design 4.6): watch, done, boundaries, cadence, report. ongoing reports
// that the owner chose 持续关注 for the done criteria.
func SetupGaps(d Doc, ongoing bool) []string {
	gaps := []string{}
	if len(d.LiveWatchItems()) == 0 {
		gaps = append(gaps, "watch")
	}
	if strings.TrimSpace(d.Goal.DoneCriteria) == "" && !ongoing {
		gaps = append(gaps, "done")
	}
	if len(nonEmpty(d.Goal.Boundaries)) == 0 {
		gaps = append(gaps, "boundaries")
	}
	if !d.Goal.Cadence.Valid() {
		gaps = append(gaps, "cadence")
	}
	if strings.TrimSpace(d.Goal.ReportStyle) == "" {
		gaps = append(gaps, "report")
	}
	return gaps
}

// ---------- proposals ----------

// proposalBase is what a proposal was based on.
func proposalBase(d Doc, p Proposal) string {
	g := d.Goal
	base := map[string]any{}
	if r := p.Requirements; r != nil {
		if r.Title != nil {
			base["title"] = g.Title
		}
		if r.DoneCriteria != nil {
			base["done_criteria"] = g.DoneCriteria
		}
		if r.Boundaries != nil {
			base["boundaries"] = nonEmpty(g.Boundaries)
		}
		if r.Cadence != nil || r.DailyTime != nil {
			base["cadence"] = g.Cadence.Normalize()
		}
		if r.ReportStyle != nil {
			base["report_style"] = g.ReportStyle
		}
		if r.FocusRules != nil {
			base["focus_rules"] = nonNilFocus(g.FocusRules)
		}
		if r.Brief != nil {
			base["brief"] = g.Brief
		}
		if r.Category != nil {
			base["category"] = g.Category
		}
	}
	if len(p.WatchItems) > 0 {
		ids := []string{}
		for _, w := range d.LiveWatchItems() {
			ids = append(ids, w.ID+"|"+w.Name+"|"+w.Need+"|"+w.Source)
		}
		base["watch_items"] = ids
	}
	if p.Plan != nil {
		base["plan"] = g.Plan
	}
	if p.End {
		base["state"] = g.State
	}
	raw, _ := json.Marshal(base)
	return string(raw)
}

func nonNilFocus(r []FocusRule) []FocusRule {
	if r == nil {
		return []FocusRule{}
	}
	return r
}

// ProposalStale reports whether the document changed under a proposal.
func ProposalStale(d Doc, p Proposal) bool {
	return p.Before != "" && proposalBase(d, p) != p.Before
}

// ---------- helpers ----------

func runes(s string) int { return utf8.RuneCountInString(s) }
