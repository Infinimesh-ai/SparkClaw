package goals

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/goal"
)

// setupCadence reads the cadence from the owner's own words when they gave
// one (the phone sends the cadence answer as a plain line such as
// "每周一三五 21:00"); it wins over the model's.
func (e *Execution) setupCadence(out *goalModelOutput) {
	for _, line := range strings.Split(e.in.Content, "\n") {
		if c, ok := goal.ParseCadence(strings.TrimSpace(line)); ok {
			out.Requirements.Cadence, out.Requirements.ChangeCadence = c, true
			return
		}
	}
}

// setupAnswers applies the questionnaire answers the owner sent as quoted
// "> 问题：答案" lines to the topics the model left open, so they count the
// same whether the turn came as a survey answer or as a discussion.
func (e *Execution) setupAnswers(out *goalModelOutput) {
	zh := e.zh()
	req := &out.Requirements
	modelWatch := false
	for _, w := range out.WatchItems {
		if w.Op != goal.WatchRemove && strings.TrimSpace(w.Name) != "" {
			modelWatch = true
		}
	}
	for _, a := range goal.ParseSurveyAnswers(e.in.Content) {
		switch goal.AnswerTopic(a.Question) {
		case goal.TopicReport:
			if strings.TrimSpace(req.ReportStyle) == "" {
				req.ReportStyle = a.Answer
			}
		case goal.TopicDone:
			if strings.TrimSpace(req.DoneCriteria) != "" {
				continue
			}
			if goal.ChoseOngoing(a.Answer) {
				out.Ongoing = true
				continue
			}
			out.Ongoing = false
			req.DoneCriteria = a.Answer
			if goal.TargetClause(a.Answer) == "" {
				// "达到目标数值就结束": the number is the one the request names.
				if d := goal.TargetDone(e.setupBrief(*out), zh); d != "" {
					req.DoneCriteria = d
				}
			}
		case goal.TopicBoundaries:
			merged := append([]string{}, req.Boundaries...)
			if len(merged) == 0 {
				merged = append(merged, e.doc.Goal.Boundaries...)
			}
			for _, v := range goal.AnswerValues(a.Answer) {
				if !containsString(merged, v) {
					merged = append(merged, v)
				}
			}
			req.Boundaries, req.ChangeBoundaries = merged, true
		case goal.TopicWatch:
			if modelWatch {
				// The model applied the answer its own way.
				continue
			}
			for _, v := range goal.AnswerValues(a.Answer) {
				if !e.hasWatchTopic(out.WatchItems, v) {
					out.WatchItems = append(out.WatchItems, answerWatchItem(v, zh))
				}
			}
		}
	}
}

// setupBrief is the goal's request as setup knows it this turn.
func (e *Execution) setupBrief(out goalModelOutput) string {
	return strings.Join([]string{e.doc.Goal.Brief, out.Requirements.Brief, e.doc.Goal.Title}, "\n")
}

// hasWatchTopic reports a topic already watched or added this turn.
func (e *Execution) hasWatchTopic(added []goalWatchOut, topic string) bool {
	same := func(name string) bool {
		name = strings.TrimSpace(name)
		return name != "" && (strings.Contains(name, topic) || strings.Contains(topic, name))
	}
	for _, w := range e.doc.LiveWatchItems() {
		if same(w.Name) {
			return true
		}
	}
	for _, w := range added {
		if same(w.Name) {
			return true
		}
	}
	return false
}

// answerWatchItem is the watch item of a topic the owner picked: asked
// when only the owner knows it, looked up otherwise.
func answerWatchItem(topic string, zh bool) goalWatchOut {
	w := goalWatchOut{Op: goal.WatchUpsert, Name: goal.Truncate(topic, 60), Source: goal.SourceExternal, Need: PickText(zh, topic+"的最新进展", "Latest on "+topic)}
	if goal.OwnDataTopic(topic) {
		w.Source, w.Need = goal.SourceUser, PickText(zh, "你当前的"+topic, "Your current "+topic)
	}
	return w
}

// setupDone settles the done criteria: a request that names a number to
// reach is done when it is reached, unless the owner chose to follow it
// with no end; a goal followed with no end says so explicitly.
func (e *Execution) setupDone(ctx context.Context, out *goalModelOutput) {
	if strings.TrimSpace(out.Requirements.DoneCriteria) != "" || strings.TrimSpace(e.doc.Goal.DoneCriteria) != "" {
		return
	}
	zh := e.zh()
	if !e.ownerChoseOngoing(ctx) {
		if d := goal.TargetDone(e.setupBrief(*out), zh); d != "" {
			out.Requirements.DoneCriteria, out.Ongoing = d, false
			return
		}
	}
	if out.Ongoing {
		out.Requirements.DoneCriteria = goal.OngoingDone(zh)
	}
}

// ownerChoseOngoing reports a done answer "持续关注" in this turn or an
// earlier one of the setup conversation.
func (e *Execution) ownerChoseOngoing(ctx context.Context) bool {
	texts := []string{e.in.Content}
	if e.rt != nil && e.rt.Store() != nil && e.in.Run.SessionID != "" {
		for _, m := range e.conversation(ctx, 8) {
			if m["role"] == "user" {
				texts = append(texts, m["content"])
			}
		}
	}
	for _, text := range texts {
		for _, a := range goal.ParseSurveyAnswers(text) {
			if goal.AnswerTopic(a.Question) == goal.TopicDone && goal.ChoseOngoing(a.Answer) {
				return true
			}
		}
	}
	return false
}

// finishSetup completes, at the first check, what setup left open when the
// owner started the goal early (the header button confirms at any time):
// the watch items and the done criteria. The model fills them from the
// setup conversation; the questionnaire answers and the request are the
// fallback; done criteria still unknown become a decision of this check.
func (e *Execution) finishSetup(ctx context.Context) {
	gaps := goal.SetupGaps(e.doc, false)
	needWatch, needDone := containsString(gaps, goal.TopicWatch), containsString(gaps, goal.TopicDone)
	if !needWatch && !needDone {
		return
	}
	zh := e.zh()
	language := e.doc.Goal.Language
	if language == "" {
		language = PickText(zh, "zh", "en")
	}
	conversation := e.conversation(ctx, 8)
	raw, _ := json.Marshal(map[string]any{
		"request": "GOAL_WORKFLOW_REQUEST", "operation": goal.OperationCreate, "trigger": e.trigger, "now": e.today(), "language": language,
		"goal": goalDocForModel(e.doc, time.Now()), "owner_text": "", "conversation": conversation,
		"finish_setup": "The owner tapped 开始跟进 before setup was complete. Fill only what is still missing, from the request and the owner's answers in the conversation: watch_items (external for topics to look up, user for figures only the owner knows, with a target when the goal names a number) and done_criteria. Leave every other field empty; ready=true; survey.questions=[].",
	})
	out, err := e.callModelWith(ctx, goalWorkflowSystem, goal.OperationCreate, raw)
	if err != nil {
		if ctx.Err() != nil {
			return
		}
		out = goalModelOutput{}
	}
	if !needWatch {
		out.WatchItems = nil
	} else {
		named := false
		for _, w := range out.WatchItems {
			if strings.TrimSpace(w.Name) != "" && w.Op != goal.WatchRemove {
				named = true
			}
		}
		if !named {
			out.WatchItems = nil
			for _, m := range conversation {
				if m["role"] != "user" {
					continue
				}
				for _, a := range goal.ParseSurveyAnswers(m["content"]) {
					if goal.AnswerTopic(a.Question) != goal.TopicWatch {
						continue
					}
					for _, v := range goal.AnswerValues(a.Answer) {
						if !e.hasWatchTopic(out.WatchItems, v) {
							out.WatchItems = append(out.WatchItems, answerWatchItem(v, zh))
						}
					}
				}
			}
		}
	}
	u := goal.Update{WatchItems: e.watchOps(out.WatchItems, false)}
	if needDone {
		done := strings.TrimSpace(out.Requirements.DoneCriteria)
		if done == "" {
			done = goal.TargetDone(e.setupBrief(out), zh)
		}
		if done != "" {
			done = goal.Truncate(done, goal.MaxDoneCriteria)
			u.Requirements = &goal.RequirementsPatch{DoneCriteria: &done}
		}
	}
	if len(u.WatchItems) > 0 || u.Requirements != nil {
		uc := e.uc()
		uc.Operation = goal.OperationCreate
		if err := e.applyGoalChange(ctx, e.in.OwnerID, e.doc.Goal.ID, func(doc goal.Doc) (goal.Change, error) {
			change, _, err := goal.ApplyUpdate(doc, uc, u, time.Now())
			return change, err
		}); err != nil {
			slog.Warn("goal setup completion rejected", "error", err)
		}
		e.Reload(ctx)
	}
	if needDone && strings.TrimSpace(e.doc.Goal.DoneCriteria) == "" {
		e.setupDecisions = goal.DoneCriteriaQuestions(e.doc)
	}
}

// askStaleUserItems opens an ask for each stale user item the model did
// not ask about (design 4.13: a check asks for what only the owner
// knows). It reports whether it added any.
func (e *Execution) askStaleUserItems(u *goal.Update) bool {
	zh := e.zh()
	asked := map[string]bool{}
	for _, a := range u.Asks {
		asked[a.ItemID] = true
	}
	for _, q := range e.doc.OpenQuestions(goal.QuestionAsk) {
		asked[q.ItemID] = true
	}
	added := false
	for _, w := range e.doc.StaleItems(goal.SourceUser, false, time.Now()) {
		if len(u.Asks) >= goal.MaxAsksPerRun {
			break
		}
		if asked[w.ID] {
			continue
		}
		u.Asks = append(u.Asks, goal.AskDraft{ItemID: w.ID, Text: goal.Truncate(PickText(zh, w.Name+"现在是多少？", "What is your "+w.Name+" now?"), 200)})
		asked[w.ID], added = true, true
	}
	return added
}

// card builds the setup questionnaire or confirmation card.
func (e *Execution) card(ctx context.Context, out goalModelOutput) map[string]any {
	if e.op != goal.OperationCreate || e.in.MainChat {
		return nil
	}
	doc, found, err := e.goals.GetGoal(ctx, e.in.OwnerID, e.doc.Goal.ID, 1)
	if err != nil || !found {
		return nil
	}
	zh := e.zh()
	gaps := goal.SetupGaps(doc, out.Ongoing)
	if out.Ready && len(gaps) == 0 {
		return GoalConfirmCard(doc)
	}
	questions := []map[string]any{}
	hasCadence := false
	for i, q := range out.Survey.Questions {
		id := strings.TrimSpace(q.ID)
		if id == "" {
			id = fmt.Sprintf("q%d", i+1)
		}
		if q.Kind == "cadence" {
			if hasCadence {
				continue
			}
			hasCadence = true
			// The server picks the default: the goal's cadence, else the
			// category's recommended one.
			def := doc.Goal.Cadence.Normalize()
			if !def.Valid() {
				def = goal.RecommendedCadence(doc.Goal.Category)
			}
			title := strings.TrimSpace(q.Title)
			if title == "" {
				title = PickText(zh, "多久跟进一次？", "How often should I check?")
			}
			questions = append(questions, map[string]any{"id": id, "title": title, "kind": "cadence", "multi": false, "options": []map[string]string{}, "default": def})
			continue
		}
		options := []map[string]string{}
		for _, o := range q.Options {
			if strings.TrimSpace(o.Label) == "" {
				continue
			}
			value := strings.TrimSpace(o.Value)
			if value == "" {
				value = o.Label
			}
			options = append(options, map[string]string{"value": value, "label": o.Label})
		}
		if len(options) > 0 {
			questions = append(questions, map[string]any{"id": id, "title": q.Title, "kind": "choice", "multi": q.Multi, "options": options})
		}
	}
	if len(questions) == 0 {
		// Setup always ends a turn with a card: the model thought setup was
		// complete, or answered in plain text only (for example asking to
		// confirm). Ask what is missing, else show the confirm card.
		questions = setupGapQuestions(doc, gaps, zh)
		if len(questions) == 0 {
			return GoalConfirmCard(doc)
		}
	}
	title := strings.TrimSpace(out.Survey.Title)
	if title == "" {
		title = PickText(zh, "先确认几件事", "A few quick questions")
	}
	return map[string]any{"kind": "survey", "id": goal.NewID("survey"), "title": title, "questions": questions, "submit_label": PickText(zh, "提交", "Submit")}
}

// setupGapQuestions are the server's own questions for setup topics the
// model left open.
func setupGapQuestions(doc goal.Doc, gaps []string, zh bool) []map[string]any {
	opts := func(labels ...string) []map[string]string {
		out := []map[string]string{}
		for _, l := range labels {
			out = append(out, map[string]string{"value": l, "label": l})
		}
		return out
	}
	questions := []map[string]any{}
	for _, gap := range gaps {
		switch gap {
		case "done":
			questions = append(questions, map[string]any{"id": "done", "title": PickText(zh, "做到什么算完成？", "When is this goal done?"), "kind": "choice", "multi": false,
				"options": opts(PickText(zh, "持续关注，没有终点", "Ongoing, no end"), PickText(zh, "达到目标数值就结束", "When the target is reached"))})
		case "boundaries":
			questions = append(questions, map[string]any{"id": "boundaries", "title": PickText(zh, "有什么是静思不该做的？", "What should JingSi not do?"), "kind": "choice", "multi": true,
				"options": opts(PickText(zh, "只整理信息，不替我做决定", "Only organise information, never decide for me"), PickText(zh, "不要提醒太频繁", "Do not remind me too often"))})
		case "report":
			questions = append(questions, map[string]any{"id": "report", "title": PickText(zh, "汇报要多详细？", "How detailed should reports be?"), "kind": "choice", "multi": false,
				"options": opts(PickText(zh, "一句话结论", "One-line conclusion"), PickText(zh, "简短汇报", "Short report"), PickText(zh, "详细报告", "Detailed report"))})
		case "cadence":
			questions = append(questions, map[string]any{"id": "cadence", "title": PickText(zh, "多久跟进一次？", "How often should I check?"), "kind": "cadence", "multi": false,
				"options": []map[string]string{}, "default": goal.RecommendedCadence(doc.Goal.Category)})
		}
	}
	return questions
}

// confirmSections are the labels of the confirmation card's sections
// (design 4.6).
var confirmSections = []struct{ key, zh, en string }{
	{"watch", "我会帮你盯", "I will watch"},
	{"ask", "我会问你", "I will ask you"},
	{"not", "我不会做", "I will not"},
	{"done", "什么时候算完成", "When it is done"},
	{"cadence", "节奏与汇报", "Rhythm and reports"},
}

// GoalConfirmCard is the setup confirmation card: tapping its button calls
// goals.confirm. sections carry the five topics; items stay for phones
// that predate them.
func GoalConfirmCard(doc goal.Doc) map[string]any {
	g := doc.Goal
	zh := g.Language != "en"
	req := doc.Requirements()
	rules := []string{}
	for _, r := range doc.AllFocusRules() {
		rules = append(rules, r.Text)
	}
	focus := strings.Join(rules, PickText(zh, "；", "; "))
	if focus == "" {
		focus = PickText(zh, "无", "None")
	}
	items := []map[string]string{
		{"label": PickText(zh, "名称", "Name"), "value": g.Title},
		{"label": PickText(zh, "类别", "Category"), "value": goal.CategoryName(g.Category, zh)},
		{"label": PickText(zh, "跟进节奏", "Check rhythm"), "value": req.Cadence},
		{"label": PickText(zh, "重点关注", "Focus conditions"), "value": focus},
		{"label": PickText(zh, "汇报口径", "Brief"), "value": g.Brief},
	}
	cadence := []string{req.Cadence}
	if req.Report != "" {
		cadence = append(cadence, req.Report)
	}
	lines := map[string][]string{"watch": req.Watch, "ask": req.Ask, "not": req.Boundaries, "done": {req.Done}, "cadence": cadence}
	sections := []map[string]any{}
	for _, s := range confirmSections {
		l := lines[s.key]
		if l == nil {
			l = []string{}
		}
		sections = append(sections, map[string]any{"key": s.key, "label": PickText(zh, s.zh, s.en), "lines": l})
	}
	card := map[string]any{"kind": "confirm", "goal_id": g.ID, "title": PickText(zh, "确认目标设置", "Confirm this goal"), "items": items, "sections": sections, "submit_label": PickText(zh, "开始跟进", "Start")}
	card["disclaimer"] = goal.Disclaimer(g.Category, g.Language)
	return card
}
