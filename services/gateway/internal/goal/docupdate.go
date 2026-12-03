package goal

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

// RequirementsPatch changes the 要求 of a goal: goals.patch, the edit
// operation and accepted proposals. DailyTime (old phones) only changes
// the time of the cadence and keeps its rhythm (design 5.9).
type RequirementsPatch struct {
	Title        *string      `json:"title,omitempty"`
	Category     *string      `json:"category,omitempty"`
	Brief        *string      `json:"brief,omitempty"`
	DoneCriteria *string      `json:"done_criteria,omitempty"`
	Boundaries   *[]string    `json:"boundaries,omitempty"`
	Cadence      *Cadence     `json:"cadence,omitempty"`
	ReportStyle  *string      `json:"report_style,omitempty"`
	FocusRules   *[]FocusRule `json:"focus_rules,omitempty"`
	DailyTime    *string      `json:"daily_time,omitempty"`
}

// PatchInput is goals.patch.
type PatchInput = RequirementsPatch

// Settings is the requirements part of a GoalDocUpdate.
type Settings = RequirementsPatch

func (p RequirementsPatch) empty() bool {
	return p.Title == nil && p.Category == nil && p.Brief == nil && p.DoneCriteria == nil && p.Boundaries == nil &&
		p.Cadence == nil && p.ReportStyle == nil && p.FocusRules == nil && p.DailyTime == nil
}

// Empty reports a patch that changes nothing.
func (p RequirementsPatch) Empty() bool { return p.empty() }

func quoted(zh bool, s string) string {
	if s == "" {
		return pick(zh, "空", "empty")
	}
	return pick(zh, "「"+s+"」", "“"+s+"”")
}

// applyRequirements writes the patch into g. Every change is described
// with its old value (design 4.12: the adjusted record says what it was).
func applyRequirements(g *Goal, p RequirementsPatch) ([]string, error) {
	zh := g.Language != "en"
	var changes []string
	note := func(zhLabel, enLabel, from, to string) {
		changes = append(changes, pick(zh, zhLabel+"改为"+quoted(zh, to)+"（原来是"+quoted(zh, from)+"）", enLabel+" changed to "+quoted(zh, to)+" (was "+quoted(zh, from)+")"))
	}
	if p.Title != nil {
		title := strings.TrimSpace(*p.Title)
		if title == "" || runes(title) > MaxTitle {
			return nil, invalid("title is empty or too long")
		}
		if title != g.Title {
			note("名称", "Name", g.Title, title)
			g.Title = title
		}
	}
	if p.Category != nil {
		c := strings.TrimSpace(*p.Category)
		if !ValidCategory(c) {
			return nil, invalid("unknown category")
		}
		if c != g.Category {
			note("类别", "Category", CategoryName(g.Category, zh), CategoryName(c, zh))
			g.Category = c
		}
	}
	if p.Brief != nil {
		brief := strings.TrimSpace(*p.Brief)
		if brief == "" || runes(brief) > MaxBrief {
			return nil, invalid("brief is empty or too long")
		}
		if brief != g.Brief {
			changes = append(changes, pick(zh, "更新了委托", "brief updated"))
			g.Brief = brief
		}
	}
	if p.DoneCriteria != nil {
		done := strings.TrimSpace(*p.DoneCriteria)
		if runes(done) > MaxDoneCriteria {
			return nil, invalid("done criteria too long")
		}
		if done != g.DoneCriteria {
			ongoing := pick(zh, "持续关注", "ongoing")
			from, to := g.DoneCriteria, done
			if from == "" {
				from = ongoing
			}
			if to == "" {
				to = ongoing
			}
			note("完成标准", "Done criteria", from, to)
			g.DoneCriteria = done
		}
	}
	if p.Boundaries != nil {
		list := nonEmpty(*p.Boundaries)
		if len(list) > MaxBoundaries {
			return nil, invalid("too many boundaries")
		}
		for _, b := range list {
			if runes(b) > 200 {
				return nil, invalid("boundary too long")
			}
		}
		if strings.Join(list, "\n") != strings.Join(nonEmpty(g.Boundaries), "\n") {
			note("边界", "Boundaries", strings.Join(nonEmpty(g.Boundaries), pick(zh, "；", "; ")), strings.Join(list, pick(zh, "；", "; ")))
			g.Boundaries = list
		}
	}
	cadence := g.Cadence
	if !cadence.Valid() {
		cadence = DailyCadence(g.DailyTime)
	}
	if p.Cadence != nil {
		c := p.Cadence.Normalize()
		if !c.Valid() {
			return nil, invalid("cadence is invalid")
		}
		cadence = c
	}
	if p.DailyTime != nil && p.Cadence == nil {
		t := strings.TrimSpace(*p.DailyTime)
		if !ValidDailyTime(t) {
			return nil, invalid("daily time is invalid")
		}
		cadence.Time = t
	}
	old := g.Cadence
	if !old.Valid() {
		old = DailyCadence(g.DailyTime)
	}
	if !cadence.Same(old) {
		note("跟进节奏", "Cadence", old.Text(zh), cadence.Text(zh))
	}
	if !cadence.Same(g.Cadence) || !g.Cadence.Valid() {
		g.Cadence = cadence
	}
	g.DailyTime = g.Cadence.Time
	if p.ReportStyle != nil {
		style := strings.TrimSpace(*p.ReportStyle)
		if runes(style) > MaxReportStyle {
			return nil, invalid("report style too long")
		}
		if style != g.ReportStyle {
			note("汇报口径", "Report style", g.ReportStyle, style)
			g.ReportStyle = style
		}
	}
	if p.FocusRules != nil {
		rules := make([]FocusRule, 0, len(*p.FocusRules))
		for _, r := range *p.FocusRules {
			text := strings.TrimSpace(r.Text)
			if text == "" {
				continue
			}
			if runes(text) > 200 {
				return nil, invalid("focus rule too long")
			}
			rules = append(rules, FocusRule{Text: text})
		}
		if len(rules) > MaxRules {
			return nil, invalid("too many focus rules")
		}
		if !sameRules(rules, g.FocusRules) {
			before := []string{}
			for _, r := range g.FocusRules {
				before = append(before, r.Text)
			}
			after := []string{}
			for _, r := range rules {
				after = append(after, r.Text)
			}
			note("重点关注条件", "Focus conditions", strings.Join(before, pick(zh, "；", "; ")), strings.Join(after, pick(zh, "；", "; ")))
			g.FocusRules = rules
		}
	}
	return changes, nil
}

// ---------- watch item operations ----------

// WatchItemOp adds, changes or removes one watch item. Provenance is set by
// the server from the information-source layer, never by the model.
type WatchItemOp struct {
	ID         string       `json:"id,omitempty"`
	Op         string       `json:"op"`
	Name       string       `json:"name,omitempty"`
	Need       string       `json:"need,omitempty"`
	Source     string       `json:"source,omitempty"`
	SourceID   string       `json:"source_id,omitempty"`
	Freshness  string       `json:"freshness,omitempty"`
	Value      *string      `json:"value,omitempty"`
	Target     *Target      `json:"target,omitempty"`
	FocusRule  *string      `json:"focus_rule,omitempty"`
	Provenance []Provenance `json:"provenance,omitempty"`
}

const (
	WatchUpsert = "upsert"
	WatchRemove = "remove"
)

func validSource(s string) bool { return s == SourceExternal || s == SourceUser || s == SourceDerived }

func validateWatchOp(op WatchItemOp, valuesOnly bool) error {
	switch op.Op {
	case WatchUpsert:
	case WatchRemove:
		if valuesOnly || op.ID == "" {
			return invalid("watch item remove needs an id and edit scope")
		}
		return nil
	default:
		return invalid("watch item op must be upsert or remove")
	}
	if valuesOnly {
		if op.ID == "" {
			return invalid("only existing watch items take values here")
		}
	} else if op.ID == "" {
		if strings.TrimSpace(op.Name) == "" || strings.TrimSpace(op.Need) == "" || !validSource(op.Source) {
			return invalid("a new watch item needs a name, a need and a source")
		}
	}
	if op.Source != "" && !validSource(op.Source) {
		return invalid("unknown watch item source")
	}
	if _, ok := ParseFreshness(op.Freshness); !ok {
		return invalid("freshness must look like 12h, 7d or 2w")
	}
	if runes(op.Name) > 60 || runes(op.Need) > 300 || (op.Value != nil && runes(*op.Value) > 200) || (op.FocusRule != nil && runes(*op.FocusRule) > 200) {
		return invalid("watch item text too long")
	}
	if op.Target != nil && (op.Target.Value < 0 || runes(op.Target.Unit) > 20 || runes(op.Target.Period) > 20) {
		return invalid("watch item target is invalid")
	}
	return nil
}

// builder accumulates one change against a document.
type builder struct {
	doc    Doc
	change Change
	now    time.Time
	zh     bool
}

func newBuilder(doc Doc, now time.Time) *builder {
	return &builder{doc: doc, change: Base(doc, now), now: now.UTC(), zh: doc.Goal.Language != "en"}
}

// item returns the current state of a watch item, counting earlier puts of
// this change.
func (b *builder) item(id string) (WatchItem, bool) {
	for i := len(b.change.PutWatchItems) - 1; i >= 0; i-- {
		if b.change.PutWatchItems[i].ID == id {
			w := b.change.PutWatchItems[i]
			return w, w.RemovedAt == nil
		}
	}
	return b.doc.WatchItem(id)
}

func (b *builder) putItem(w WatchItem) {
	for i := range b.change.PutWatchItems {
		if b.change.PutWatchItems[i].ID == w.ID {
			b.change.PutWatchItems[i] = w
			return
		}
	}
	b.change.PutWatchItems = append(b.change.PutWatchItems, w)
}

func (b *builder) liveItemCount() int {
	n := 0
	seen := map[string]bool{}
	for _, w := range b.change.PutWatchItems {
		seen[w.ID] = true
		if w.RemovedAt == nil {
			n++
		}
	}
	for _, w := range b.doc.LiveWatchItems() {
		if !seen[w.ID] {
			n++
		}
	}
	return n
}

// applyWatchOps applies watch item operations. valuesOnly allows only new
// values of the items in allowed (nil means any existing item).
func (b *builder) applyWatchOps(ops []WatchItemOp, valuesOnly bool, allowed map[string]bool) ([]string, error) {
	var changes []string
	for _, op := range ops {
		if err := validateWatchOp(op, valuesOnly); err != nil {
			return nil, err
		}
		if valuesOnly {
			w, ok := b.item(op.ID)
			if !ok || (allowed != nil && !allowed[op.ID]) || op.Value == nil {
				continue
			}
			w.Value = strings.TrimSpace(*op.Value)
			t := b.now
			w.ValueAt = &t
			if len(op.Provenance) > 0 {
				w.Provenance = op.Provenance
			}
			b.putItem(w)
			continue
		}
		if op.Op == WatchRemove {
			w, ok := b.item(op.ID)
			if !ok {
				continue
			}
			t := b.now
			w.RemovedAt = &t
			b.putItem(w)
			changes = append(changes, pick(b.zh, "不再关注「"+w.Name+"」", "stopped watching “"+w.Name+"”"))
			continue
		}
		w, ok := WatchItem{}, false
		if op.ID != "" {
			w, ok = b.item(op.ID)
		}
		if !ok {
			if strings.TrimSpace(op.Name) == "" || strings.TrimSpace(op.Need) == "" || !validSource(op.Source) {
				return nil, invalid("a new watch item needs a name, a need and a source")
			}
			if b.liveItemCount() >= MaxWatchItems {
				return nil, invalid("too many watch items")
			}
			w = WatchItem{ID: NewID("gwi"), GoalID: b.doc.Goal.ID, Position: b.liveItemCount() + 1}
			changes = append(changes, pick(b.zh, "新增关注「"+strings.TrimSpace(op.Name)+"」", "now watching “"+strings.TrimSpace(op.Name)+"”"))
		} else if (op.Name != "" && op.Name != w.Name) || (op.Need != "" && op.Need != w.Need) || (op.Source != "" && op.Source != w.Source) {
			changes = append(changes, pick(b.zh, "调整了关注项「"+w.Name+"」", "changed the watch item “"+w.Name+"”"))
		}
		if n := strings.TrimSpace(op.Name); n != "" {
			w.Name = n
		}
		if n := strings.TrimSpace(op.Need); n != "" {
			w.Need = n
		}
		if op.Source != "" && op.Source != w.Source {
			w.Source, w.SourceID = op.Source, ""
		}
		if op.SourceID != "" {
			w.SourceID = op.SourceID
		}
		w.Freshness = strings.TrimSpace(strings.ToLower(op.Freshness))
		if op.Target != nil {
			if op.Target.Value > 0 {
				t := *op.Target
				w.Target = &t
			} else {
				w.Target = nil
			}
		}
		if op.FocusRule != nil {
			w.FocusRule = strings.TrimSpace(*op.FocusRule)
		}
		if op.Value != nil && strings.TrimSpace(*op.Value) != "" {
			w.Value = strings.TrimSpace(*op.Value)
			t := b.now
			w.ValueAt = &t
			if len(op.Provenance) > 0 {
				w.Provenance = op.Provenance
			}
		}
		b.putItem(w)
	}
	return changes, nil
}

func validatePlan(p Plan) error {
	if len(p.Stages) > MaxStages || len(p.CurrentActions) > MaxActionsPlan {
		return invalid("plan has too many stages or actions")
	}
	for _, s := range p.Stages {
		if strings.TrimSpace(s.Title) == "" || runes(s.Title) > 120 {
			return invalid("plan stage needs a short title")
		}
	}
	for _, a := range p.CurrentActions {
		if strings.TrimSpace(a.Text) == "" || runes(a.Text) > 200 || (a.Who != WhoUser && a.Who != WhoJingSi) {
			return invalid("plan action needs text and who (user or jingsi)")
		}
	}
	return nil
}

func cleanPlan(p Plan) Plan {
	out := Plan{Stages: []Stage{}, CurrentActions: []PlanAction{}}
	for _, s := range p.Stages {
		state := s.State
		if state != StateDoing && state != StateDoneTo {
			state = StatePending
		}
		out.Stages = append(out.Stages, Stage{Title: strings.TrimSpace(s.Title), State: state})
	}
	for _, a := range p.CurrentActions {
		state := a.State
		if state != StateDoing && state != StateDoneTo {
			state = StatePending
		}
		out.CurrentActions = append(out.CurrentActions, PlanAction{Text: strings.TrimSpace(a.Text), Who: a.Who, State: state})
	}
	return out
}

func samePlan(a, b Plan) bool {
	return fmt.Sprint(cleanPlan(a)) == fmt.Sprint(cleanPlan(b))
}

// ---------- GoalDocUpdate ----------

// NoteDraft is a new note with its kind.
type NoteDraft struct {
	Text string `json:"text"`
	Kind string `json:"kind"`
}

// NoteSupersede replaces a note with a new text.
type NoteSupersede struct {
	ID     string `json:"id"`
	ByText string `json:"by_text"`
}

// NoteVerify settles an unverified note: a new kind, or "removed" when the
// records disproved it.
type NoteVerify struct {
	ID   string `json:"id"`
	Kind string `json:"kind"`
}

// NotesPatch is the notes part of a GoalDocUpdate.
type NotesPatch struct {
	Add       []NoteDraft     `json:"add,omitempty"`
	Supersede []NoteSupersede `json:"supersede,omitempty"`
	Verify    []NoteVerify    `json:"verify,omitempty"`
}

// AskDraft asks the owner about one user watch item.
type AskDraft struct {
	ItemID  string   `json:"item_id"`
	Text    string   `json:"text"`
	Options []string `json:"options"`
}

// DecisionDraft is a new decision; Proposal is JingSi's change proposal.
type DecisionDraft struct {
	Text     string    `json:"text"`
	Options  []string  `json:"options"`
	Proposal *Proposal `json:"proposal,omitempty"`
}

// Answered is an answer the workflow recognised in a discussion.
type Answered struct {
	QuestionID string `json:"question_id"`
	Value      string `json:"value"`
}

// DigestDraft is a review's digest.
type DigestDraft struct {
	PeriodFrom string   `json:"period_from"`
	PeriodTo   string   `json:"period_to"`
	Summary    string   `json:"summary"`
	Progress   string   `json:"progress"`
	Patterns   []string `json:"patterns"`
	Body       string   `json:"body"`
}

// Update is GoalDocUpdate, the workflow's structured output. Every part may
// be empty (design 5.3).
type Update struct {
	Requirements   *RequirementsPatch `json:"requirements,omitempty"`
	WatchItems     []WatchItemOp      `json:"watch_items,omitempty"`
	Plan           *Plan              `json:"plan,omitempty"`
	Asks           []AskDraft         `json:"asks,omitempty"`
	DecisionsAdd   []DecisionDraft    `json:"decisions_add,omitempty"`
	DecisionsClose []string           `json:"decisions_close,omitempty"`
	Answered       []Answered         `json:"answered,omitempty"`
	Status         *Status            `json:"status,omitempty"`
	Record         *RecordDraft       `json:"record,omitempty"`
	Digest         *DigestDraft       `json:"digest,omitempty"`
	Notes          NotesPatch         `json:"notes,omitempty"`
}

// Empty reports whether the update writes nothing.
func (u Update) Empty() bool {
	return len(u.parts()) == 0
}

func (u Update) parts() map[string]bool {
	p := map[string]bool{}
	set := func(name string, ok bool) {
		if ok {
			p[name] = true
		}
	}
	set("requirements", u.Requirements != nil && !u.Requirements.empty())
	set("watch_items", len(u.WatchItems) > 0)
	set("plan", u.Plan != nil)
	set("asks", len(u.Asks) > 0)
	set("decisions_add", len(u.DecisionsAdd) > 0)
	set("decisions_close", len(u.DecisionsClose) > 0)
	set("answered", len(u.Answered) > 0)
	set("status", u.Status != nil)
	set("record", u.Record != nil)
	set("digest", u.Digest != nil)
	notes := 0
	for _, n := range u.Notes.Add {
		if strings.TrimSpace(n.Text) != "" {
			notes++
		}
	}
	set("notes_add", notes > 0)
	set("notes_other", len(u.Notes.Supersede) > 0 || len(u.Notes.Verify) > 0)
	return p
}

// Scopes of ValidateUpdate: the operations, with answer split by what is
// answered.
const (
	ScopeAnswerAsk    = "answer.ask"
	ScopeAnswerDecide = "answer.decide"
)

// AnswerScope is the validation scope of an answer to q.
func AnswerScope(q Question) string {
	if q.Kind == QuestionAsk {
		return ScopeAnswerAsk
	}
	return ScopeAnswerDecide
}

// allowedParts is the per-operation table of design 5.3.
var allowedParts = map[string][]string{
	OperationView:     {},
	OperationDiscuss:  {"notes_add", "answered", "requirements", "watch_items", "plan", "record"},
	OperationEdit:     {"requirements", "watch_items", "plan", "record"},
	OperationUpdate:   {"watch_items", "status", "asks", "decisions_add", "record"},
	ScopeAnswerAsk:    {"watch_items", "status", "record"},
	ScopeAnswerDecide: {"requirements", "watch_items", "plan", "record", "notes_add"},
	OperationReview:   {"digest", "notes_add", "notes_other", "decisions_add", "record"},
	OperationCreate:   {"requirements", "watch_items", "plan", "notes_add"},
	OperationNote:     {"notes_add"},
}

var updateOutcomes = []string{OutcomeChanged, OutcomeUnchanged, OutcomeFocus, OutcomeNeedsInput, OutcomeAwaiting}
var answerOutcomes = []string{OutcomeChanged, OutcomeUnchanged, OutcomeFocus}

// ValidateUpdate checks an update against what its operation may write
// (design 5.3): view writes nothing; discuss writes notes and answers, and
// requirements, watch items or plan only with an adjusted record; edit
// writes requirements, watch items or plan with an adjusted record; update
// must carry a record and changes only watch item values; an answer to an
// ask writes the item's value and status and completes the ask's record;
// an answer to a decision is an edit; review must carry a digest; create
// writes requirements, watch items and plan; note writes notes only.
func ValidateUpdate(scope string, u Update) error {
	allowed, ok := allowedParts[scope]
	if !ok {
		return invalid("unknown operation")
	}
	parts := u.parts()
	for part := range parts {
		if !contains(allowed, part) {
			return invalid(scope + " must not write " + part)
		}
	}
	edits := parts["requirements"] || parts["watch_items"] || parts["plan"]
	adjusted := u.Record != nil && u.Record.Outcome == OutcomeAdjusted
	switch scope {
	case OperationDiscuss, ScopeAnswerDecide:
		if edits != adjusted || (u.Record != nil && !adjusted) {
			return invalid(scope + " changes requirements, watch items or plan only with an adjusted record")
		}
	case OperationEdit:
		if !edits || !adjusted {
			return invalid("edit must change something and carry an adjusted record")
		}
	case OperationUpdate:
		if u.Record == nil || !contains(updateOutcomes, u.Record.Outcome) {
			return invalid("update must carry a record with a check outcome")
		}
	case ScopeAnswerAsk:
		if u.Record != nil && !contains(answerOutcomes, u.Record.Outcome) {
			return invalid("an answer completes the record as changed, unchanged or focus")
		}
	case OperationReview:
		if u.Digest == nil || (u.Record != nil && u.Record.Outcome != OutcomeDigest) {
			return invalid("review must carry a digest")
		}
	}
	valuesOnly := scope == OperationUpdate || scope == ScopeAnswerAsk
	for _, op := range u.WatchItems {
		if err := validateWatchOp(op, valuesOnly); err != nil {
			return err
		}
	}
	if u.Plan != nil {
		if err := validatePlan(*u.Plan); err != nil {
			return err
		}
	}
	if u.Status != nil {
		if err := validateStatus(*u.Status); err != nil {
			return err
		}
	}
	if r := u.Record; r != nil {
		if !ValidOutcome(r.Outcome) || (r.Outcome != OutcomeDigest && strings.TrimSpace(r.Headline) == "") || tooLong(r.Headline, MaxHeadline) || tooLong(r.Summary, MaxSummary) || tooLong(r.Body, MaxBody) {
			return invalid("record is incomplete or too long")
		}
		if err := validateMetrics(r.Metrics); err != nil {
			return err
		}
		if len(r.Files) > 0 && scope != OperationUpdate {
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
	if len(u.Asks) > MaxAsksPerRun {
		return invalid("too many asks")
	}
	for _, a := range u.Asks {
		if a.ItemID == "" || strings.TrimSpace(a.Text) == "" || runes(a.Text) > 200 || len(a.Options) > MaxOptions {
			return invalid("an ask needs an item, a short text and at most 4 options")
		}
	}
	if len(u.DecisionsAdd) > 3 {
		return invalid("too many decisions")
	}
	for _, d := range u.DecisionsAdd {
		if strings.TrimSpace(d.Text) == "" || runes(d.Text) > 200 || len(d.Options) > MaxOptions {
			return invalid("a decision needs a short text and at most 4 options")
		}
		if p := d.Proposal; p != nil {
			if (p.Requirements == nil || p.Requirements.empty()) && len(p.WatchItems) == 0 && p.Plan == nil && !p.End {
				return invalid("a proposal must propose something")
			}
			for _, op := range p.WatchItems {
				if err := validateWatchOp(op, false); err != nil {
					return err
				}
			}
			if p.Plan != nil {
				if err := validatePlan(*p.Plan); err != nil {
					return err
				}
			}
		}
	}
	if dg := u.Digest; dg != nil {
		if strings.TrimSpace(dg.Summary) == "" || tooLong(dg.Summary, MaxSummary) || runes(dg.Body) > DigestMaxChars || len(dg.Patterns) > 10 || tooLong(dg.Progress, 500) {
			return invalid("digest needs a summary and a body within the length limit")
		}
	}
	if len(u.Notes.Add) > 20 {
		return invalid("too many notes")
	}
	for _, n := range u.Notes.Add {
		if tooLong(n.Text, MaxNoteText) || (n.Kind != "" && !ValidNoteKind(n.Kind)) {
			return invalid("note is too long or of an unknown kind")
		}
	}
	for _, v := range u.Notes.Verify {
		if v.Kind != "removed" && !ValidNoteKind(v.Kind) {
			return invalid("note verification needs a kind or removed")
		}
	}
	return nil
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
	// Provenance is the outside data this run fetched (design 4.10).
	Provenance []Provenance
	// Question is the ask or decision an answer operation answers, and
	// Answer the owner's answer.
	Question *Question
	Answer   string
}

// Scope is the validation scope of the context.
func (uc UpdateContext) Scope() string {
	if uc.Operation == OperationAnswer && uc.Question != nil {
		return AnswerScope(*uc.Question)
	}
	return uc.Operation
}

func marksUnread(trigger string) bool {
	return trigger == TriggerSchedule || trigger == TriggerManual || trigger == TriggerSetup || trigger == TriggerMainChat || trigger == TriggerReview
}

func (b *builder) record(uc UpdateContext, r RecordDraft, started time.Time) Record {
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
	g := b.change.Goal
	prov := uc.Provenance
	if prov == nil {
		prov = []Provenance{}
	}
	return Record{
		ID: NewID("grec"), GoalID: b.doc.Goal.ID, Trigger: uc.Trigger, Outcome: r.Outcome,
		Headline: strings.TrimSpace(r.Headline), Summary: strings.TrimSpace(r.Summary),
		Body: WithDisclaimer(body, g.Category, g.Language), Metrics: metrics, ObjectIDs: []string{}, Provenance: prov,
		SessionID: uc.SessionID, RunID: uc.RunID, StartedAt: started.UTC(), FinishedAt: b.now,
	}
}

func (b *builder) adjustedRecord(uc UpdateContext, headline string, lines []string) Record {
	text := strings.Join(lines, pick(b.zh, "；", "; "))
	if headline == "" {
		headline = text
	}
	trigger := uc.Trigger
	if trigger == "" || !ValidTrigger(trigger) {
		trigger = TriggerEdit
	}
	return Record{ID: NewID("grec"), GoalID: b.doc.Goal.ID, Trigger: trigger, Outcome: OutcomeAdjusted,
		Headline: Truncate(headline, MaxHeadline), Summary: Truncate(text, MaxSummary), Body: text, Metrics: []Metric{}, ObjectIDs: []string{}, Provenance: []Provenance{},
		SessionID: uc.SessionID, RunID: uc.RunID, StartedAt: b.now, FinishedAt: b.now}
}

func (b *builder) putQuestion(q Question) {
	for i := range b.change.PutQuestions {
		if b.change.PutQuestions[i].ID == q.ID {
			b.change.PutQuestions[i] = q
			return
		}
	}
	b.change.PutQuestions = append(b.change.PutQuestions, q)
}

func (b *builder) question(id string) (Question, bool) {
	for _, q := range b.change.PutQuestions {
		if q.ID == id {
			return q, true
		}
	}
	return b.doc.Question(id)
}

func (b *builder) close(q Question, state, answer string) {
	t := b.now
	q.State, q.Answer, q.ClosedAt = state, Truncate(answer, 500), &t
	b.putQuestion(q)
}

func normalizedText(s string) string {
	var out strings.Builder
	for _, r := range strings.ToLower(s) {
		if r > 127 || (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			if r != '，' && r != '。' && r != '？' && r != '！' && r != '、' && r != '：' {
				out.WriteRune(r)
			}
		}
	}
	return out.String()
}

// proposalQuiet reports a proposal like text that the owner declined in
// the last 30 days.
func (b *builder) proposalQuiet(text string) bool {
	key := normalizedText(text)
	for _, q := range b.doc.Questions {
		if q.Kind == QuestionDecide && q.Proposal != nil && q.State == QuestionDismissed && q.ClosedAt != nil &&
			b.now.Sub(*q.ClosedAt) < ProposalQuietDays*24*time.Hour && normalizedText(q.Text) == key {
			return true
		}
	}
	return false
}

// addDecision adds a decision unless the same one is open, or a declined
// proposal like it is still quiet.
func (b *builder) addDecision(d DecisionDraft, origin string) {
	key := normalizedText(d.Text)
	open := 0
	for _, q := range b.doc.OpenQuestions(QuestionDecide) {
		open++
		if normalizedText(q.Text) == key {
			return
		}
	}
	for _, q := range b.change.PutQuestions {
		if q.Kind == QuestionDecide && q.State == QuestionOpen {
			open++
		}
	}
	if open >= MaxOpenDecisions || (d.Proposal != nil && b.proposalQuiet(d.Text)) {
		return
	}
	q := Question{ID: NewID("gq"), GoalID: b.doc.Goal.ID, Kind: QuestionDecide, Text: strings.TrimSpace(d.Text), Options: nonEmpty(d.Options),
		Origin: origin, State: QuestionOpen, CreatedAt: b.now}
	if d.Proposal != nil {
		p := *d.Proposal
		p.Before = proposalBase(b.doc, p)
		q.Proposal = &p
		q.Options = ProposalOptions(b.zh)
	}
	b.putQuestion(q)
}

// ProposalOptions are the fixed options of a proposal (design 4.13).
func ProposalOptions(zh bool) []string {
	return []string{pick(zh, "同意", "Agree"), pick(zh, "不用了", "No thanks")}
}

// Accepts reports whether an answer to a proposal agrees to it.
func Accepts(answer string) bool {
	a := strings.ToLower(strings.TrimSpace(answer))
	for _, yes := range []string{"同意", "好", "好的", "可以", "行", "agree", "yes", "ok", "accept", "sure"} {
		if a == yes || strings.HasPrefix(a, yes+"，") || strings.HasPrefix(a, yes+",") || strings.HasPrefix(a, yes+"。") {
			return true
		}
	}
	return false
}

// applyProposal writes an accepted proposal. stale reports a proposal whose
// base changed; nothing is written then. end reports an end proposal: the
// caller runs the closing flow.
func (b *builder) applyProposal(q Question, uc UpdateContext) (stale, end bool, err error) {
	p := q.Proposal
	if p == nil {
		return false, false, invalid("not a proposal")
	}
	if ProposalStale(b.doc, *p) {
		b.close(q, QuestionExpired, uc.Answer)
		return true, false, nil
	}
	var lines []string
	if p.Requirements != nil && !p.Requirements.empty() {
		changes, err := applyRequirements(&b.change.Goal, *p.Requirements)
		if err != nil {
			return false, false, err
		}
		lines = append(lines, changes...)
	}
	if len(p.WatchItems) > 0 {
		changes, err := b.applyWatchOps(p.WatchItems, false, nil)
		if err != nil {
			return false, false, err
		}
		lines = append(lines, changes...)
	}
	if p.Plan != nil {
		b.change.Goal.Plan = cleanPlan(*p.Plan)
		lines = append(lines, pick(b.zh, "调整了计划", "plan adjusted"))
	}
	b.close(q, QuestionAnswered, uc.Answer)
	if p.End {
		return false, true, nil
	}
	if len(lines) == 0 {
		return false, false, nil
	}
	headline := pick(b.zh, "按静思的建议：", "As JingSi suggested: ") + strings.Join(lines, pick(b.zh, "；", "; "))
	auc := uc
	auc.Trigger = TriggerAnswer
	b.change.AppendRecords = append(b.change.AppendRecords, b.adjustedRecord(auc, headline, lines))
	return false, false, nil
}

// declineProposal closes a proposal as declined and remembers the decision
// in a note; the same proposal stays quiet for 30 days.
func (b *builder) declineProposal(q Question, answer string) {
	b.close(q, QuestionDismissed, answer)
	text := pick(b.zh, "不采纳建议："+q.Text, "Declined the suggestion: "+q.Text)
	b.addNote(text, NoteDecision, "")
}

func (b *builder) addNote(text, kind, sessionID string) *Note {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	live := b.doc.LiveNotes()
	for _, n := range live {
		if strings.TrimSpace(n.Text) == text {
			return nil
		}
	}
	for _, n := range b.change.PutNotes {
		if n.Text == text {
			return nil
		}
	}
	if len(live)+len(b.change.PutNotes) >= MaxNotes {
		return nil
	}
	if !ValidNoteKind(kind) {
		kind = NoteFact
	}
	n := Note{ID: NewID("gnote"), GoalID: b.doc.Goal.ID, Text: text, Source: NoteSourceWorkflow, Kind: kind, SessionID: sessionID, CreatedAt: b.now, UpdatedAt: b.now}
	b.change.PutNotes = append(b.change.PutNotes, n)
	return &n
}

// answerAsk closes an ask with the owner's value: the item takes the value
// and the ask's awaiting record is completed (design 4.13).
func (b *builder) answerAsk(q Question, value string, draft *RecordDraft) {
	if w, ok := b.item(q.ItemID); ok {
		if _, touched := b.putIndex(w.ID); !touched || w.ValueAt == nil || !w.ValueAt.Equal(b.now) {
			w.Value = Truncate(value, 200)
			t := b.now
			w.ValueAt = &t
			w.Provenance = nil
			b.putItem(w)
		}
	}
	b.close(q, QuestionAnswered, value)
	if q.RecordID == "" {
		return
	}
	t := b.now
	patch := RecordPatch{ID: q.RecordID, Outcome: OutcomeChanged, CompletedAt: &t}
	if draft != nil {
		patch.Outcome = draft.Outcome
		patch.Headline, patch.Summary = strings.TrimSpace(draft.Headline), strings.TrimSpace(draft.Summary)
		if body := strings.TrimSpace(draft.Body); body != "" {
			patch.Body = WithDisclaimer(body, b.change.Goal.Category, b.change.Goal.Language)
		}
		patch.Metrics = draft.Metrics
	} else if r, ok := b.doc.Record(q.RecordID); ok {
		line := pick(b.zh, "你的回答：", "Your answer: ") + value
		patch.Body = WithDisclaimer(stripDisclaimer(r.Body, b.change.Goal)+"\n\n"+q.Text+"\n"+line, b.change.Goal.Category, b.change.Goal.Language)
		if r.Outcome == OutcomeAwaiting {
			patch.Headline = Truncate(q.Text+" "+value, MaxHeadline)
		}
	}
	b.change.PatchRecords = append(b.change.PatchRecords, patch)
}

func (b *builder) putIndex(id string) (int, bool) {
	for i := range b.change.PutWatchItems {
		if b.change.PutWatchItems[i].ID == id {
			return i, true
		}
	}
	return 0, false
}

func stripDisclaimer(body string, g Goal) string {
	d := Disclaimer(g.Category, g.Language)
	body = strings.TrimSpace(body)
	body = strings.TrimSuffix(body, d)
	body = strings.TrimSpace(body)
	return strings.TrimSpace(strings.TrimSuffix(body, "---"))
}

// ApplyUpdate validates an update and turns it into one change. The
// disclaimer of the goal's category is appended to record bodies here,
// never by the model. It returns the appended record, if any. An end
// proposal agreed to in a discussion stays open: ending runs the closing
// review, so it is answered with goals.answer.
func ApplyUpdate(doc Doc, uc UpdateContext, u Update, now time.Time) (Change, *Record, error) {
	if !doc.Goal.Live() {
		return Change{}, nil, ErrNotFound
	}
	scope := uc.Scope()
	if uc.Operation == OperationAnswer && uc.Question == nil {
		return Change{}, nil, invalid("answer needs its question")
	}
	if err := ValidateUpdate(scope, u); err != nil {
		return Change{}, nil, err
	}
	b := newBuilder(doc, now)
	started := orNow(uc.StartedAt, b.now)
	var lines []string
	if r := u.Requirements; r != nil && !r.empty() {
		changes, err := applyRequirements(&b.change.Goal, *r)
		if err != nil {
			return Change{}, nil, err
		}
		lines = append(lines, changes...)
	}
	if len(u.WatchItems) > 0 {
		valuesOnly := scope == OperationUpdate || scope == ScopeAnswerAsk
		var allowed map[string]bool
		if scope == ScopeAnswerAsk {
			allowed = map[string]bool{uc.Question.ItemID: true}
		}
		changes, err := b.applyWatchOps(u.WatchItems, valuesOnly, allowed)
		if err != nil {
			return Change{}, nil, err
		}
		lines = append(lines, changes...)
	}
	if u.Plan != nil {
		plan := cleanPlan(*u.Plan)
		if !samePlan(plan, b.change.Goal.Plan) {
			if scope != OperationCreate {
				lines = append(lines, pick(b.zh, "调整了计划", "plan adjusted"))
			}
			b.change.Goal.Plan = plan
		}
	}
	// The question an answer operation answers.
	if scope == ScopeAnswerAsk {
		q, ok := b.question(uc.Question.ID)
		if !ok || q.State != QuestionOpen {
			return Change{}, nil, ErrStateConflict
		}
		b.answerAsk(q, uc.Answer, u.Record)
	}
	if scope == ScopeAnswerDecide {
		q, ok := b.question(uc.Question.ID)
		if !ok || q.State != QuestionOpen {
			return Change{}, nil, ErrStateConflict
		}
		b.close(q, QuestionAnswered, uc.Answer)
		if len(lines) == 0 {
			b.addNote(q.Text+pick(b.zh, "：", ": ")+uc.Answer, NoteDecision, uc.SessionID)
		}
	}
	// Answers recognised in a discussion.
	for _, a := range u.Answered {
		q, ok := b.question(a.QuestionID)
		if !ok || q.State != QuestionOpen || strings.TrimSpace(a.Value) == "" {
			continue
		}
		auc := uc
		auc.Answer = strings.TrimSpace(a.Value)
		switch {
		case q.Kind == QuestionAsk:
			b.answerAsk(q, auc.Answer, nil)
		case q.Proposal != nil && Accepts(auc.Answer) && !q.Proposal.End:
			if _, _, err := b.applyProposal(q, auc); err != nil {
				return Change{}, nil, err
			}
		case q.Proposal != nil && !Accepts(auc.Answer):
			b.declineProposal(q, auc.Answer)
		case q.Proposal == nil:
			b.close(q, QuestionAnswered, auc.Answer)
			if len(lines) == 0 {
				b.addNote(q.Text+pick(b.zh, "：", ": ")+auc.Answer, NoteDecision, uc.SessionID)
			}
		}
	}
	var record *Record
	if r := u.Record; r != nil && scope != ScopeAnswerAsk {
		switch {
		case r.Outcome == OutcomeAdjusted:
			headline := strings.TrimSpace(r.Headline)
			rec := b.adjustedRecord(uc, headline, lines)
			if len(lines) == 0 {
				rec.Summary, rec.Body = Truncate(strings.TrimSpace(firstText(r.Summary, r.Headline)), MaxSummary), strings.TrimSpace(firstText(r.Body, r.Summary, r.Headline))
			} else if s := strings.TrimSpace(r.Body); s != "" && !strings.Contains(s, rec.Body) {
				rec.Body = rec.Body + "\n\n" + s
			}
			record = &rec
		case scope == OperationReview:
			// The digest record is built below.
		default:
			rec := b.record(uc, *r, started)
			record = &rec
		}
	}
	if record != nil && scope == OperationUpdate {
		// Files become goal-owned objects.
		for _, o := range uc.Objects {
			record.ObjectIDs = append(record.ObjectIDs, o.ID)
		}
		for i, f := range u.Record.Files {
			object := Object{ID: NewID("gobj"), GoalID: doc.Goal.ID, Title: strings.TrimSpace(f.Title), Kind: f.MediaType,
				Path: fmt.Sprintf("%s/%s-%d%s", ObjectDir(doc.Goal.ID), record.ID, i+1, fileExtensions[f.MediaType]), CreatedAt: b.now, UpdatedAt: b.now}
			record.ObjectIDs = append(record.ObjectIDs, object.ID)
			b.change.PutObjects = append(b.change.PutObjects, object)
			b.change.Files = append(b.change.Files, FileWrite{Path: object.Path, Content: []byte(f.Content)})
		}
		b.change.PutObjects = append(b.change.PutObjects, uc.Objects...)
		// Asks belong to this check's record; an item with an open ask is
		// not asked again (design 4.13).
		asked := 0
		for _, a := range u.Asks {
			w, ok := b.item(a.ItemID)
			if !ok || w.Source != SourceUser || hasOpenAsk(b, a.ItemID) {
				continue
			}
			b.putQuestion(Question{ID: NewID("gq"), GoalID: doc.Goal.ID, Kind: QuestionAsk, Text: strings.TrimSpace(a.Text), Options: nonEmpty(a.Options),
				ItemID: a.ItemID, RecordID: record.ID, Origin: OriginUpdate, State: QuestionOpen, CreatedAt: b.now})
			asked++
		}
		if record.Outcome == OutcomeAwaiting && asked == 0 {
			record.Outcome = OutcomeUnchanged
		}
	}
	for _, d := range u.DecisionsAdd {
		origin := OriginUpdate
		if scope == OperationReview {
			origin = OriginReview
		}
		b.addDecision(d, origin)
	}
	if record != nil && scope == OperationUpdate && record.Outcome != OutcomeAwaiting && len(b.change.PutQuestions) > 0 {
		for _, q := range b.change.PutQuestions {
			if q.Kind == QuestionDecide && q.State == QuestionOpen && record.Outcome == OutcomeUnchanged {
				record.Outcome = OutcomeNeedsInput
			}
		}
	}
	for _, id := range u.DecisionsClose {
		if q, ok := b.question(id); ok && q.State == QuestionOpen && q.Kind == QuestionDecide {
			b.close(q, QuestionAnswered, "")
		}
	}
	if u.Digest != nil {
		rec, digest := b.digest(uc, *u.Digest, started)
		record = &rec
		b.change.AppendDigests = append(b.change.AppendDigests, digest)
	}
	if record != nil {
		b.change.AppendRecords = append(b.change.AppendRecords, *record)
		if marksUnread(uc.Trigger) {
			b.change.Goal.UnreadRecordID = record.ID
		}
	} else if len(lines) > 0 && scope != OperationCreate && scope != ScopeAnswerAsk {
		// Every requirements change writes an adjusted record (design 4.12).
		b.change.AppendRecords = append(b.change.AppendRecords, b.adjustedRecord(uc, "", lines))
	}
	if u.Status != nil {
		s := cleanStatus(*u.Status)
		s.AsOf = b.now.Format(time.RFC3339)
		if record != nil {
			s.RecordID = record.ID
		} else if uc.Question != nil {
			s.RecordID = uc.Question.RecordID
		}
		b.change.Goal.Status = s
	}
	if scope == OperationUpdate {
		// A successful check clears the quota and timeout flags (5.4).
		flags := b.change.Goal.Flags
		flags.QuotaExhausted, flags.ConsecutiveTimeouts = false, 0
		b.change.Goal.Flags = flags
	}
	for _, n := range u.Notes.Add {
		b.addNote(n.Text, n.Kind, uc.SessionID)
	}
	for _, s := range u.Notes.Supersede {
		old, ok := liveNote(doc, s.ID)
		if !ok {
			continue
		}
		if n := b.addNote(s.ByText, old.Kind, uc.SessionID); n != nil {
			old.SupersededBy, old.UpdatedAt = n.ID, b.now
			b.change.PutNotes = append(b.change.PutNotes, old)
		}
	}
	for _, v := range u.Notes.Verify {
		old, ok := liveNote(doc, v.ID)
		if !ok {
			continue
		}
		if v.Kind == "removed" {
			b.change.DeleteNoteIDs = append(b.change.DeleteNoteIDs, old.ID)
			continue
		}
		old.Kind, old.UpdatedAt = v.Kind, b.now
		b.change.PutNotes = append(b.change.PutNotes, old)
	}
	return b.change, record, nil
}

func liveNote(doc Doc, id string) (Note, bool) {
	for _, n := range doc.LiveNotes() {
		if n.ID == id {
			return n, true
		}
	}
	return Note{}, false
}

func hasOpenAsk(b *builder, itemID string) bool {
	for _, q := range b.doc.OpenQuestions(QuestionAsk) {
		if q.ItemID == itemID {
			if put, ok := b.question(q.ID); !ok || put.State == QuestionOpen {
				return true
			}
		}
	}
	for _, q := range b.change.PutQuestions {
		if q.Kind == QuestionAsk && q.ItemID == itemID && q.State == QuestionOpen {
			return true
		}
	}
	return false
}

func firstText(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

// digest builds the digest and its record. The digest covers the records
// after the previous review up to the newest one.
func (b *builder) digest(uc UpdateContext, d DigestDraft, started time.Time) (Record, Digest) {
	var to int64
	for _, r := range b.doc.Records {
		if r.Seq > to {
			to = r.Seq
		}
	}
	from := b.doc.Goal.LastReviewSeq + 1
	if from > to {
		from = to
	}
	g := b.change.Goal
	summary := strings.TrimSpace(d.Summary)
	period := strings.TrimSpace(d.PeriodFrom)
	if p := strings.TrimSpace(d.PeriodTo); p != "" && p != period {
		period += "–" + p
	}
	headline := summary
	if period != "" {
		headline = period + pick(b.zh, "：", ": ") + summary
	}
	body := strings.TrimSpace(d.Body)
	if body == "" {
		body = summary
	}
	rec := Record{ID: NewID("grec"), GoalID: b.doc.Goal.ID, Trigger: TriggerReview, Outcome: OutcomeDigest,
		Headline: Truncate(headline, MaxHeadline), Summary: Truncate(summary, MaxSummary), Body: WithDisclaimer(body, g.Category, g.Language),
		Metrics: []Metric{}, ObjectIDs: []string{}, Provenance: []Provenance{}, SessionID: uc.SessionID, RunID: uc.RunID, StartedAt: started, FinishedAt: b.now}
	patterns := nonEmpty(d.Patterns)
	digest := Digest{ID: NewID("gdig"), GoalID: b.doc.Goal.ID, RecordID: rec.ID, FromSeq: from, ToSeq: to,
		PeriodFrom: strings.TrimSpace(d.PeriodFrom), PeriodTo: strings.TrimSpace(d.PeriodTo), Summary: summary,
		Progress: strings.TrimSpace(d.Progress), Patterns: patterns, Body: body, CreatedAt: b.now}
	b.change.Goal.LastReviewSeq = to
	b.change.Goal.UnreadDigestID = digest.ID
	b.change.Goal.Flags.DigestMissing = false
	return rec, digest
}

// ---------- answers outside the model ----------

// AnswerProposal answers a proposal without the model (design 4.13):
// agree writes it with an adjusted record noting it was JingSi's
// suggestion; anything else declines it. stale reports a proposal whose
// base changed (nothing written but the closing); end reports an accepted
// end proposal, which the caller closes.
func AnswerProposal(doc Doc, questionID, answer, sessionID string, now time.Time) (Change, bool, bool, error) {
	if !doc.Goal.Live() {
		return Change{}, false, false, ErrNotFound
	}
	q, ok := doc.Question(questionID)
	if !ok || q.Kind != QuestionDecide || q.Proposal == nil {
		return Change{}, false, false, ErrNotFound
	}
	if q.State != QuestionOpen {
		return Change{}, false, false, ErrStateConflict
	}
	b := newBuilder(doc, now)
	uc := UpdateContext{Operation: OperationAnswer, Trigger: TriggerAnswer, SessionID: sessionID, Answer: answer, Question: &q}
	if !Accepts(answer) {
		b.declineProposal(q, answer)
		return b.change, false, false, nil
	}
	stale, end, err := b.applyProposal(q, uc)
	if err != nil {
		return Change{}, false, false, err
	}
	return b.change, stale, end, nil
}

// Dismiss strikes out an open decision: the same as 不用了 (design 4.13).
func Dismiss(doc Doc, questionID string, now time.Time) (Change, error) {
	if !doc.Goal.Live() {
		return Change{}, ErrNotFound
	}
	q, ok := doc.Question(questionID)
	if !ok || q.Kind != QuestionDecide {
		return Change{}, ErrNotFound
	}
	if q.State != QuestionOpen {
		return Change{}, ErrStateConflict
	}
	b := newBuilder(doc, now)
	if q.Proposal != nil {
		b.declineProposal(q, ProposalOptions(b.zh)[1])
	} else {
		b.close(q, QuestionDismissed, "")
	}
	return b.change, nil
}

// ExpireAsks closes the open asks at a new check point: they expire and
// their awaiting records become missed, never to change again (design
// 4.13, 5.4 step 2).
func ExpireAsks(doc Doc, now time.Time) (Change, bool) {
	asks := doc.OpenQuestions(QuestionAsk)
	if len(asks) == 0 {
		return Change{}, false
	}
	b := newBuilder(doc, now)
	missed := map[string]bool{}
	for _, q := range asks {
		b.close(q, QuestionExpired, "")
		if q.RecordID != "" && !missed[q.RecordID] {
			missed[q.RecordID] = true
			// A record with an external result keeps its outcome.
			if r, ok := doc.Record(q.RecordID); !ok || r.Outcome == OutcomeAwaiting {
				b.change.PatchRecords = append(b.change.PatchRecords, RecordPatch{ID: q.RecordID, Outcome: OutcomeMissed})
			}
		}
	}
	return b.change, true
}

// ---------- closing ----------

// BeginClose ends a goal (design 4.8): every goal can end. The state is
// done at once; the closing review writes the digest and then the 已结束
// record (FinishClose).
func BeginClose(doc Doc, now time.Time) (Change, error) {
	g := doc.Goal
	if !g.Live() {
		return Change{}, ErrNotFound
	}
	if g.State != StateActive && g.State != StatePaused {
		return Change{}, ErrStateConflict
	}
	change := Base(doc, now)
	t := now.UTC()
	change.Goal.State, change.Goal.CompletedAt = StateDone, &t
	change.Goal.Flags.Closing = true
	return change, nil
}

// FinishClose writes the 已结束 record after the closing review; reviewed
// is false when no closing digest could be written.
func FinishClose(doc Doc, reviewed bool, now time.Time) Change {
	change := Base(doc, now)
	zh := doc.Goal.Language != "en"
	headline := pick(zh, "目标已结束", "Goal ended")
	if !reviewed {
		headline = pick(zh, "目标已结束，结项总结没生成，可以在文档页重新生成", "Goal ended; the closing summary could not be written and can be regenerated")
		change.Goal.Flags.DigestMissing = true
	}
	t := now.UTC()
	change.Goal.Flags.Closing = false
	rec := Record{ID: NewID("grec"), GoalID: doc.Goal.ID, Trigger: TriggerEdit, Outcome: OutcomeDone, Headline: headline, Summary: headline, Body: headline,
		Metrics: []Metric{}, ObjectIDs: []string{}, Provenance: []Provenance{}, StartedAt: t, FinishedAt: t}
	change.AppendRecords = []Record{rec}
	change.Goal.UnreadRecordID = rec.ID
	return change
}

// ---------- version 3 goals ----------

// MigrationFallback is the rule-only split of a version 3 goal when the
// model fails (design 5.8 step 3): a track goal watches its brief; a plan
// goal asks the owner about it, with a target when its status had
// progress, so it keeps asking.
func MigrationFallback(doc Doc) Update {
	g := doc.Goal
	zh := g.Language != "en"
	need := Truncate(g.Brief, 300)
	op := WatchItemOp{Op: WatchUpsert, Name: Truncate(g.Title, 60), Need: need, Source: SourceExternal}
	if g.Kind == KindPlan {
		op.Source = SourceUser
		if p := g.Status.Progress; p != nil && p.Target > 0 {
			op.Target = &Target{Value: p.Target, Unit: p.Unit}
		}
	}
	report := pick(zh, "简短汇报", "Short report")
	boundaries := DefaultBoundaries(zh)
	return Update{WatchItems: []WatchItemOp{op}, Requirements: &RequirementsPatch{ReportStyle: &report, Boundaries: &boundaries}}
}

// The default boundary every goal has (design 4.6), in both languages.
const (
	DefaultBoundaryZH = "只整理信息，从不替你交易、购买、发送或预订"
	DefaultBoundaryEN = "Only organises information; never trades, buys, sends or books anything for you"
)

// DefaultBoundaries is the boundary every goal has, in the goal's language.
func DefaultBoundaries(zh bool) []string {
	return []string{pick(zh, DefaultBoundaryZH, DefaultBoundaryEN)}
}

// MigrationQuestions are the decisions added after migrating a goal: its
// done criteria when it has none (design 5.8 step 5).
func MigrationQuestions(doc Doc) []DecisionDraft {
	if strings.TrimSpace(doc.Goal.DoneCriteria) != "" {
		return nil
	}
	zh := doc.Goal.Language != "en"
	return []DecisionDraft{{Text: pick(zh, "这个目标做到什么算完成？", "When is this goal done?"), Options: []string{pick(zh, "持续关注，没有终点", "Ongoing, no end")}}}
}

// Migrate applies the version 4 split of a version 3 goal: requirements
// and watch items, an adjusted record and the done-criteria decision.
func Migrate(doc Doc, u Update, now time.Time) (Change, error) {
	if !doc.Goal.Live() {
		return Change{}, ErrNotFound
	}
	b := newBuilder(doc, now)
	if !b.change.Goal.Cadence.Valid() {
		b.change.Goal.Cadence = DailyCadence(b.change.Goal.DailyTime)
	}
	if u.Requirements != nil {
		r := *u.Requirements
		r.Title, r.Category, r.Brief, r.Cadence, r.DailyTime, r.FocusRules = nil, nil, nil, nil, nil, nil
		if _, err := applyRequirements(&b.change.Goal, r); err != nil {
			return Change{}, err
		}
	}
	if len(doc.LiveWatchItems()) == 0 {
		if _, err := b.applyWatchOps(u.WatchItems, false, nil); err != nil {
			return Change{}, err
		}
	}
	if u.Plan != nil && validatePlan(*u.Plan) == nil {
		b.change.Goal.Plan = cleanPlan(*u.Plan)
	}
	b.change.Goal.Flags.V4Migrated = true
	text := pick(b.zh, "已按新版整理了这个目标，有不对的地方直接告诉我", "This goal was reorganised for the new version. Tell me if anything is off")
	b.change.AppendRecords = append(b.change.AppendRecords, b.adjustedRecord(UpdateContext{Trigger: TriggerEdit}, text, []string{text}))
	b.doc.Goal.DoneCriteria = b.change.Goal.DoneCriteria
	for _, d := range MigrationQuestions(b.doc) {
		b.addDecision(d, OriginReview)
	}
	return b.change, nil
}
