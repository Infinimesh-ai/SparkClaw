package goals

import (
	"strings"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/goal"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/textlang"
)

func requirementsPatch(r goalRequirementsOut, create bool, goalName string) (goal.RequirementsPatch, bool) {
	p := goal.RequirementsPatch{}
	has := false
	title := strings.TrimSpace(r.Title)
	if create && (title == "" || goal.CutTitle(title)) {
		title = strings.TrimSpace(goalName)
	}
	if title != "" && !goal.CutTitle(title) {
		p.Title, has = &title, true
	}
	if b := strings.TrimSpace(r.Brief); b != "" {
		p.Brief, has = &b, true
	}
	if d := strings.TrimSpace(r.DoneCriteria); d != "" {
		d = goal.Truncate(d, goal.MaxDoneCriteria)
		p.DoneCriteria, has = &d, true
	}
	if r.ChangeBoundaries || (create && len(r.Boundaries) > 0) {
		b := []string{}
		for _, s := range r.Boundaries {
			if s = strings.TrimSpace(s); s != "" && len(b) < goal.MaxBoundaries {
				b = append(b, goal.Truncate(s, 200))
			}
		}
		p.Boundaries, has = &b, true
	}
	if s := strings.TrimSpace(r.ReportStyle); s != "" {
		s = goal.Truncate(s, goal.MaxReportStyle)
		p.ReportStyle, has = &s, true
	}
	if r.ChangeFocusRules {
		rules := []goal.FocusRule{}
		for _, text := range r.FocusRules {
			if text = strings.TrimSpace(text); text != "" && len(rules) < goal.MaxRules {
				rules = append(rules, goal.FocusRule{Text: text})
			}
		}
		p.FocusRules, has = &rules, true
	}
	if r.ChangeCadence || (create && r.Cadence.Kind != "") {
		if c := r.Cadence.Normalize(); c.Valid() {
			p.Cadence, has = &c, true
		}
	}
	return p, has
}

// watchOps converts the model's watch items. valuesOnly keeps only new
// values of known items (a check or an ask's answer); known lists the ids
// of the goal's live items.
func (e *Execution) watchOps(items []goalWatchOut, valuesOnly bool) []goal.WatchItemOp {
	known := map[string]bool{}
	for _, w := range e.doc.LiveWatchItems() {
		known[w.ID] = true
	}
	ops := []goal.WatchItemOp{}
	for _, w := range items {
		id := strings.TrimSpace(w.ID)
		if !known[id] {
			id = ""
		}
		if valuesOnly {
			v := strings.TrimSpace(w.Value)
			if id == "" || v == "" {
				continue
			}
			v = goal.Truncate(v, 200)
			ops = append(ops, goal.WatchItemOp{ID: id, Op: goal.WatchUpsert, Value: &v, Provenance: e.itemProv[id]})
			continue
		}
		if w.Op == goal.WatchRemove {
			if id != "" {
				ops = append(ops, goal.WatchItemOp{ID: id, Op: goal.WatchRemove})
			}
			continue
		}
		op := goal.WatchItemOp{ID: id, Op: goal.WatchUpsert, Name: goal.Truncate(strings.TrimSpace(w.Name), 60), Need: goal.Truncate(strings.TrimSpace(w.Need), 300), Source: w.Source}
		if id == "" && (op.Name == "" || op.Need == "" || op.Source == "") {
			continue
		}
		if _, ok := goal.ParseFreshness(w.Freshness); ok {
			op.Freshness = strings.TrimSpace(strings.ToLower(w.Freshness))
		} else if id != "" {
			if cur, ok := e.doc.WatchItem(id); ok {
				op.Freshness = cur.Freshness
			}
		}
		if id != "" && strings.TrimSpace(w.Freshness) == "" {
			if cur, ok := e.doc.WatchItem(id); ok {
				op.Freshness = cur.Freshness
			}
		}
		if v := strings.TrimSpace(w.Value); v != "" {
			v = goal.Truncate(v, 200)
			op.Value = &v
		}
		if w.TargetValue > 0 {
			op.Target = &goal.Target{Value: w.TargetValue, Unit: goal.Truncate(w.TargetUnit, 20), Period: goal.Truncate(w.TargetPeriod, 20)}
		}
		if f := strings.TrimSpace(w.FocusRule); f != "" {
			f = goal.Truncate(f, 200)
			op.FocusRule = &f
		}
		op.Spec = watchSpec(w)
		ops = append(ops, op)
	}
	return ops
}

func (e *Execution) planPatch(out goalModelOutput) *goal.Plan {
	if !out.Plan.Change {
		return nil
	}
	p := goal.Plan{Stages: out.Plan.Stages, CurrentActions: out.Plan.CurrentActions}
	if p.Stages == nil {
		p.Stages = []goal.Stage{}
	}
	if p.CurrentActions == nil {
		p.CurrentActions = []goal.PlanAction{}
	}
	return &p
}

func (e *Execution) decisions(in []goalDecisionOut) []goal.DecisionDraft {
	out := []goal.DecisionDraft{}
	for _, d := range in {
		text := strings.TrimSpace(d.Text)
		if text == "" || len(out) >= 3 {
			continue
		}
		draft := goal.DecisionDraft{Text: goal.Truncate(text, 200), Options: limitStrings(d.Options, goal.MaxOptions, 40)}
		switch d.ProposalKind {
		case "requirements":
			p, has := requirementsPatch(d.ProposalRequirements, false, "")
			if !has {
				continue
			}
			draft.Proposal = &goal.Proposal{Requirements: &p}
		case "watch_items":
			ops := e.watchOps(d.ProposalWatchItems, false)
			if len(ops) == 0 {
				continue
			}
			draft.Proposal = &goal.Proposal{WatchItems: ops}
		case "end":
			draft.Proposal = &goal.Proposal{End: true}
		}
		out = append(out, draft)
	}
	return out
}

func limitStrings(values []string, n, runes int) []string {
	out := []string{}
	for _, v := range values {
		if v = strings.TrimSpace(v); v != "" && len(out) < n {
			out = append(out, goal.Truncate(v, runes))
		}
	}
	return out
}

func noteDrafts(in []goal.NoteDraft) []goal.NoteDraft {
	out := []goal.NoteDraft{}
	for _, n := range in {
		if t := strings.TrimSpace(n.Text); t != "" && len(out) < 20 {
			kind := n.Kind
			if !goal.ValidNoteKind(kind) {
				kind = goal.NoteFact
			}
			out = append(out, goal.NoteDraft{Text: goal.Truncate(t, goal.MaxNoteText), Kind: kind})
		}
	}
	return out
}

// edits adds requirements, watch item and plan changes to u, and reports
// whether there were any.
func (e *Execution) edits(u *goal.Update, out goalModelOutput) bool {
	has := false
	if p, ok := requirementsPatch(out.Requirements, false, ""); ok {
		u.Requirements, has = &p, true
	}
	if ops := e.watchOps(out.WatchItems, false); len(ops) > 0 {
		u.WatchItems, has = ops, true
	}
	if p := e.planPatch(out); p != nil {
		u.Plan, has = p, true
	}
	return has
}

func adjustedDraft(out goalModelOutput) *goal.RecordDraft {
	record := out.Record
	record.Files = nil
	record.Metrics = nil
	record.Outcome = goal.OutcomeAdjusted
	if strings.TrimSpace(record.Headline) == "" {
		record.Headline = goal.Truncate(out.Reply, 80)
	}
	return &record
}

// sanitize keeps only the parts the operation may write; the result is
// still validated by goal.ValidateUpdate.
func (e *Execution) sanitize(out goalModelOutput) goal.Update {
	var u goal.Update
	switch e.scope() {
	case goal.OperationView:
	case goal.OperationNote:
		u.Notes.Add = noteDrafts(out.Notes.Add)
	case goal.OperationCreate:
		if p, ok := requirementsPatch(out.Requirements, true, out.GoalName); ok {
			e.keepGoalLanguage(&p)
			u.Requirements = &p
		}
		if c := strings.TrimSpace(out.Category); e.doc.Goal.Flags.CategoryAuto && goal.ValidCategory(c) {
			if u.Requirements == nil {
				u.Requirements = &goal.RequirementsPatch{}
			}
			u.Requirements.Category = &c
		}
		u.WatchItems = e.watchOps(out.WatchItems, false)
		u.Plan = e.planPatch(out)
		u.Notes.Add = noteDrafts(out.Notes.Add)
	case goal.OperationDiscuss:
		u.Notes.Add = noteDrafts(out.Notes.Add)
		for _, a := range out.Answered {
			if _, ok := e.doc.Question(a.QuestionID); ok && strings.TrimSpace(a.Value) != "" {
				u.Answered = append(u.Answered, goal.Answered{QuestionID: a.QuestionID, Value: goal.Truncate(strings.TrimSpace(a.Value), 500)})
			}
		}
		if e.edits(&u, out) {
			u.Record = adjustedDraft(out)
		}
	case goal.OperationEdit, goal.ScopeAnswerDecide:
		if e.edits(&u, out) {
			u.Record = adjustedDraft(out)
		}
		if e.scope() == goal.ScopeAnswerDecide {
			u.Notes.Add = noteDrafts(out.Notes.Add)
		}
	case goal.OperationUpdate, goal.ScopeAnswerAsk:
		u.WatchItems = e.watchOps(out.WatchItems, true)
		if e.scope() == goal.ScopeAnswerAsk {
			allowed := []goal.WatchItemOp{}
			for _, op := range u.WatchItems {
				if op.ID == e.question.ItemID {
					allowed = append(allowed, op)
				}
			}
			u.WatchItems = allowed
		}
		record := out.Record
		record.Metrics = clampMetrics(record.Metrics)
		allowedOutcomes := []string{goal.OutcomeChanged, goal.OutcomeUnchanged, goal.OutcomeFocus, goal.OutcomeNeedsInput, goal.OutcomeAwaiting}
		if e.scope() == goal.ScopeAnswerAsk {
			allowedOutcomes = allowedOutcomes[:3]
			record.Files = nil
		}
		if !containsString(allowedOutcomes, record.Outcome) {
			record.Outcome = goal.OutcomeChanged
		}
		if strings.TrimSpace(record.Headline) == "" {
			record.Headline = goal.Truncate(firstNonEmpty(out.Status.Headline, out.Reply), 120)
		}
		if e.op == goal.OperationUpdate {
			for _, a := range out.Asks {
				if w, ok := e.doc.WatchItem(a.ItemID); ok && w.Source == goal.SourceUser && strings.TrimSpace(a.Text) != "" && len(u.Asks) < goal.MaxAsksPerRun {
					u.Asks = append(u.Asks, goal.AskDraft{ItemID: a.ItemID, Text: goal.Truncate(strings.TrimSpace(a.Text), 200), Options: limitStrings(a.Options, goal.MaxOptions, 40)})
				}
			}
			if e.askStaleUserItems(&u) && record.Outcome == goal.OutcomeUnchanged {
				// The report waits for the owner's numbers.
				record.Outcome = goal.OutcomeAwaiting
			}
			u.DecisionsAdd = e.decisions(out.DecisionsAdd)
			if record.Outcome == goal.OutcomeNeedsInput && len(u.DecisionsAdd) == 0 && !e.doc.NeedsInput() {
				record.Outcome = goal.OutcomeChanged
			}
		}
		u.Record = &record
		if strings.TrimSpace(out.Status.Headline) != "" {
			s := goal.Status{Headline: out.Status.Headline, Summary: out.Status.Summary, Metrics: clampMetrics(out.Status.Metrics), FocusHits: out.Status.FocusHits}
			if out.Status.HasProgress {
				p := out.Status.Progress
				s.Progress = &p
			}
			u.Status = &s
		}
	case goal.OperationReview:
		if strings.TrimSpace(out.Digest.Summary) != "" {
			d := out.Digest
			d.Body = goal.Truncate(strings.TrimSpace(d.Body), goal.DigestMaxChars)
			d.Patterns = limitStrings(d.Patterns, 10, 200)
			d.Progress = goal.Truncate(d.Progress, 500)
			u.Digest = &d
		}
		u.Notes.Add = noteDrafts(out.Notes.Add)
		for _, s := range out.Notes.Supersede {
			if strings.TrimSpace(s.ID) != "" && strings.TrimSpace(s.ByText) != "" {
				u.Notes.Supersede = append(u.Notes.Supersede, goal.NoteSupersede{ID: s.ID, ByText: goal.Truncate(strings.TrimSpace(s.ByText), goal.MaxNoteText)})
			}
		}
		for _, v := range out.Notes.Verify {
			if strings.TrimSpace(v.ID) != "" && (v.Kind == "removed" || goal.ValidNoteKind(v.Kind)) {
				u.Notes.Verify = append(u.Notes.Verify, v)
			}
		}
		decisions := e.decisions(out.DecisionsAdd)
		if len(decisions) > 2 {
			decisions = decisions[:2]
		}
		u.DecisionsAdd = decisions
	}
	return u
}

// keepGoalLanguage makes the boundaries and report style a setup
// writes fit the goal: the default boundary is always the
// server's own wording (the model translated "owner" as 房主), and for a
// Chinese goal texts without any Chinese are dropped (the model copied
// English wording).
func (e *Execution) keepGoalLanguage(p *goal.RequirementsPatch) {
	zh := e.doc.Goal.Language != "en" && (e.doc.Goal.Language != "" || textlang.IsChinese(e.doc.Goal.Title+e.doc.Goal.Brief))
	if p.Boundaries != nil {
		kept := goal.DefaultBoundaries(zh)
		for _, b := range *p.Boundaries {
			if (zh && !textlang.IsChinese(b)) || isDefaultBoundary(b) || len(kept) >= goal.MaxBoundaries {
				continue
			}
			kept = append(kept, b)
		}
		p.Boundaries = &kept
	}
	if zh && p.ReportStyle != nil && !textlang.IsChinese(*p.ReportStyle) {
		p.ReportStyle = nil
	}
}

// isDefaultBoundary reports a model's own wording of the default boundary.
func isDefaultBoundary(b string) bool {
	l := strings.ToLower(b)
	if strings.Contains(l, "房主") || strings.Contains(l, "所有者") {
		return true
	}
	if strings.Contains(l, "交易") && (strings.Contains(l, "购买") || strings.Contains(l, "预订") || strings.Contains(l, "下单")) {
		return true
	}
	return strings.Contains(l, "trade") && (strings.Contains(l, "buy") || strings.Contains(l, "book"))
}

func clampMetrics(m []goal.Metric) []goal.Metric {
	if len(m) > goal.MaxMetrics {
		return m[:goal.MaxMetrics]
	}
	return m
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

// watchSpec is the channel the model gave an external item: nil keeps the
// current one (no channel written), search clears it.
func watchSpec(w goalWatchOut) *goal.SourceSpec {
	channel := strings.TrimSpace(w.Channel)
	if !goal.ValidChannel(channel) {
		return nil
	}
	if channel == goal.ChannelSearch {
		return &goal.SourceSpec{Channel: goal.ChannelSearch}
	}
	product := w.Product
	return &goal.SourceSpec{Channel: channel, Keywords: w.MailKeywords, Product: &product, Platforms: w.Platforms}
}
