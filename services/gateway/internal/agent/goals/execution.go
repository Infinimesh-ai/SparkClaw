package goals

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/goal"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/modelrouter"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
)

// ---------- execution ----------

// RunInput is the run a goal operation runs in: the run, the goal's owner,
// the typed action, the owner's text and whether it came from the main
// chat.
type RunInput struct {
	Run      app.AgentRun
	OwnerID  string
	Action   Action
	Content  string
	MainChat bool
}

// Execution is one goal operation on a bound goal document. It reaches the
// Runtime only through the StageRuntime, and the goal store through the
// Backend.
type Execution struct {
	rt      workflowprofile.StageRuntime
	goals   Backend
	in      RunInput
	doc     goal.Doc
	op      string
	trigger string
	started time.Time
	// question is the ask or decision an answer operation answers.
	question *goal.Question
	answer   string
	// provenance is the outside data this run fetched.
	provenance []goal.Provenance
	itemProv   map[string][]goal.Provenance
	// specs are source specs learned while fetching, saved after it.
	specs map[string]goal.SourceSpec
	wrote bool
	// setupDecisions are asked in the first check of a goal started
	// before setup settled them (its done criteria).
	setupDecisions []goal.DecisionDraft
}

// NewExecution prepares one goal operation on doc for the run in.
func NewExecution(rt workflowprofile.StageRuntime, backend Backend, in RunInput, doc goal.Doc, op, trigger string, started time.Time) *Execution {
	return &Execution{rt: rt, goals: backend, in: in, doc: doc, op: op, trigger: trigger, started: started}
}

// applyGoalChange computes a change from the current document and writes
// it, recomputing on a concurrent write.
func (e *Execution) applyGoalChange(ctx context.Context, ownerID, goalID string, compute func(goal.Doc) (goal.Change, error)) error {
	return UpdateGoal(ctx, e.goals, ownerID, goalID, compute)
}

func (e *Execution) zh() bool { return GoalZH(e.doc, e.in.Content) }

func (e *Execution) uc() goal.UpdateContext {
	return goal.UpdateContext{Operation: e.op, Trigger: e.trigger, SessionID: e.in.Run.SessionID, RunID: e.in.Run.ID, StartedAt: e.started,
		Provenance: e.provenance, Question: e.question, Answer: e.answer}
}

func (e *Execution) RecordFailure(ctx context.Context, timeout bool, detail string) string {
	uc := e.uc()
	_ = e.applyGoalChange(ctx, e.in.OwnerID, e.doc.Goal.ID, func(doc goal.Doc) (goal.Change, error) {
		return goal.FailedRecord(doc, uc, timeout, detail, time.Now()), nil
	})
	e.wrote = true
	if timeout {
		return PickText(e.zh(), "这次跟进超时了，下个跟进点按时再试。可以在目标页点「重试」立即再跟进一次。", "This check timed out. It will run again at the next check point; you can retry from the goal page now.")
	}
	return PickText(e.zh(), "这次跟进没有完成，可以稍后在目标页点「重试」。", "This check did not finish. You can retry from the goal page later.")
}

func (e *Execution) Reload(ctx context.Context) {
	if doc, found, err := e.goals.GetGoal(ctx, e.in.OwnerID, e.doc.Goal.ID, 10); err == nil && found {
		e.doc = doc
	}
}

// fetchNeeds lists the outside information this run may fetch: a check
// fetches its stale external watch items (always); a discussion offers the
// external items to the planner, which decides (design 4.10). Other
// operations never fetch.
func (e *Execution) fetchNeeds() ([]GoalNeed, bool) {
	needs := []GoalNeed{}
	switch e.op {
	case goal.OperationUpdate:
		manual := e.trigger == goal.TriggerManual || e.trigger == goal.TriggerSetup
		for _, w := range e.doc.StaleItems(goal.SourceExternal, manual, time.Now()) {
			needs = append(needs, needOf(w))
		}
		if len(e.doc.LiveWatchItems()) == 0 {
			// A goal confirmed before setup named its watch items: its
			// brief is what it watches.
			needs = append(needs, GoalNeed{Name: e.doc.Goal.Title, Need: goal.Truncate(firstNonEmpty(e.doc.Goal.Brief, e.doc.Goal.Title), 300), Channel: goal.ChannelSearch})
		}
		return needs, len(needs) > 0
	case goal.OperationDiscuss:
		for _, w := range e.doc.LiveWatchItems() {
			if w.Source == goal.SourceExternal {
				needs = append(needs, needOf(w))
			}
		}
		return needs, true
	}
	return nil, false
}

func needOf(w goal.WatchItem) GoalNeed {
	return GoalNeed{ItemID: w.ID, Name: w.Name, Need: w.Need, Channel: w.ChannelOf(), Spec: w.SourceSpec, Since: w.ValueAt}
}

// fetch runs the information-source layer: each need goes to the source of
// its channel, and a discussion decides once for all of them whether to
// fetch. It returns the evidence and whether the Info quota ran out.
func (e *Execution) fetch(ctx context.Context) ([]GoalEvidence, bool, error) {
	needs, ok := e.fetchNeeds()
	if !ok {
		return nil, false, nil
	}
	mustFetch := e.op == goal.OperationUpdate
	registry := newGoalSourceRegistry(e.goals)
	var planned *GoalFetchPlan
	if !mustFetch {
		plan := e.planQueries(ctx, needs)
		planned = &plan
		if !plan.Fetch {
			e.auditFetch(ctx, infoSourceID, plan, len(needs))
			return nil, false, nil
		}
	}
	order := []goalFetcher{}
	groups := map[string][]GoalNeed{}
	for _, n := range needs {
		preferred := ""
		if w, ok := e.doc.WatchItem(n.ItemID); ok {
			preferred = w.SourceID
		}
		source := registry.Select(preferred, n.Channel)
		if n.Channel == goal.ChannelMail && source.ID() != mailSourceID {
			// The owner's mail is never searched on the web.
			source = unavailableMailSource{}
		}
		if _, seen := groups[source.ID()]; !seen {
			order = append(order, source)
		}
		groups[source.ID()] = append(groups[source.ID()], n)
	}
	evidence := []GoalEvidence{}
	quota := false
	e.itemProv = map[string][]goal.Provenance{}
	for _, source := range order {
		group := groups[source.ID()]
		if planned != nil && source.ID() != infoSourceID {
			if group = plannedNeeds(*planned, group); len(group) == 0 {
				continue
			}
		}
		plan, got, err := source.fetch(ctx, e, group, mustFetch, planned)
		e.auditFetch(ctx, source.ID(), plan, len(group))
		evidence = append(evidence, got...)
		if err != nil {
			if !IsInfoQuotaError(err) {
				return evidence, false, err
			}
			quota = true
		}
	}
	for _, ev := range evidence {
		e.provenance = append(e.provenance, ev.Provenance...)
		for _, id := range ev.ItemIDs {
			e.itemProv[id] = append(e.itemProv[id], ev.Provenance...)
		}
	}
	if observer, ok := e.goals.(EvidenceObserver); ok {
		observer.GoalEvidenceFetched(evidence)
	}
	e.saveSourceSpecs(ctx)
	return evidence, quota, nil
}

func (e *Execution) auditFetch(ctx context.Context, source string, plan GoalFetchPlan, needs int) {
	e.rt.Audit(ctx, app.AuditEvent{SessionID: e.in.Run.SessionID, RunID: e.in.Run.ID, Actor: "goal_workflow", Type: "goal.fetch.decision",
		Summary: plan.Reason, Fields: map[string]any{"goal_id": e.doc.Goal.ID, "operation": e.op, "source": source, "fetch": plan.Fetch, "queries": len(plan.Queries), "needs": needs}})
}

// saveSourceSpecs keeps what the sources learned (mail keywords they chose,
// the listings they track) for the next check.
func (e *Execution) saveSourceSpecs(ctx context.Context) {
	if len(e.specs) == 0 {
		return
	}
	specs := e.specs
	e.specs = nil
	err := e.applyGoalChange(ctx, e.in.OwnerID, e.doc.Goal.ID, func(doc goal.Doc) (goal.Change, error) {
		change, changed := goal.SetSourceSpecs(doc, specs, time.Now())
		if !changed {
			return goal.Change{}, errNoSpecChange
		}
		return change, nil
	})
	if err != nil && !errors.Is(err, errNoSpecChange) {
		slog.Warn("goal source spec not saved", "goal_id", e.doc.Goal.ID, "error", err)
		return
	}
	e.Reload(ctx)
}

var errNoSpecChange = errors.New("no source spec change")

// Run executes the operation and returns the reply, an optional goal card
// and the run state.
func (e *Execution) Run(ctx context.Context) (string, map[string]any, string) {
	zh := e.zh()
	if e.op == goal.OperationAnswer {
		if reply, state, done := e.prepareAnswer(ctx); done {
			return reply, nil, state
		}
	}
	if e.op == goal.OperationUpdate && e.trigger == goal.TriggerSetup {
		e.finishSetup(ctx)
	}
	evidence, quota, err := e.fetch(ctx)
	if err != nil && ctx.Err() != nil {
		return "", nil, "failed"
	}
	if quota && e.op == goal.OperationUpdate {
		// Nothing is made up and the status is kept (design 5.4).
		uc := e.uc()
		if err := e.applyGoalChange(ctx, e.in.OwnerID, e.doc.Goal.ID, func(doc goal.Doc) (goal.Change, error) {
			return goal.QuotaRecord(doc, uc, time.Now()), nil
		}); err != nil {
			return PickText(zh, "目标暂时无法保存，请稍后再试。", "The goal could not be saved. Try again later."), nil, "failed"
		}
		e.wrote = true
		return PickText(zh, "Info 搜索额度用完，这次没能更新。额度恢复后，下一次跟进会自动更新。", "The Info search quota ran out, so this check could not update. The next check after the quota recovers will update it."), nil, "completed"
	}
	out, err := e.callModel(ctx, e.Request(ctx, evidence, quota))
	var incomplete *modelrouter.IncompleteOutputError
	if err != nil && e.op == goal.OperationCreate && ctx.Err() == nil && errors.As(err, &incomplete) {
		// Setup output cut off at the budget: apply the owner's own answers
		// and let the server's questions (or the confirm card) carry on.
		slog.Warn("goal setup output incomplete; using server questions", "goal_id", e.doc.Goal.ID)
		out, err = goalModelOutput{Reply: PickText(zh, "请在下面的卡片里补充或确认设置。", "Please complete or confirm the setup in the card below.")}, nil
	}
	if err != nil {
		if ctx.Err() != nil {
			return "", nil, "failed"
		}
		if e.op == goal.OperationUpdate {
			e.RecordFailure(ctx, false, err.Error())
		}
		return PickText(zh, "模型暂时不可用", "The model is temporarily unavailable"), nil, "failed"
	}
	if e.op != goal.OperationCreate {
		// Earlier setup replies in the conversation ask to tap 开始跟进; a confirmed goal never does.
		out.Reply = StripConfirmPrompt(out.Reply)
		out.Record.Body = StripConfirmPrompt(out.Record.Body)
	}
	if e.op == goal.OperationCreate {
		e.setupCadence(&out)
		e.setupAnswers(&out)
		e.setupDone(ctx, &out)
	}
	update := e.sanitize(out)
	if e.op == goal.OperationUpdate && len(e.setupDecisions) > 0 {
		update.DecisionsAdd = append(update.DecisionsAdd, e.setupDecisions...)
	}
	if e.op == goal.OperationUpdate && update.Record != nil && update.Record.Outcome == goal.OutcomeChanged && len(e.doc.Records) > 0 &&
		SameRecordText(RecordKey(update.Record.Summary, update.Record.Headline, update.Record.Metrics), RecordKey(e.doc.Records[0].Summary, e.doc.Records[0].Headline, e.doc.Records[0].Metrics)) {
		// The check repeats the newest record: nothing changed since (design 4.4 folds these).
		update.Record.Outcome = goal.OutcomeUnchanged
	}
	if update.Record != nil && quota && e.op != goal.OperationUpdate && update.Record.Outcome != goal.OutcomeAdjusted {
		update.Record = nil
	}
	var written *goal.Record
	if !update.Empty() || e.op == goal.OperationAnswer {
		uc := e.uc()
		if update.Record != nil && len(update.Record.Files) > 0 && strings.TrimSpace(e.doc.Goal.Workspace) == "" {
			// No workspace to keep the goal's objects in.
			update.Record.Files = nil
		}
		err := e.applyGoalChange(ctx, e.in.OwnerID, e.doc.Goal.ID, func(doc goal.Doc) (goal.Change, error) {
			change, record, err := goal.ApplyUpdate(doc, uc, update, time.Now())
			if err != nil {
				return change, err
			}
			if err := WriteGoalFiles(doc.Goal.Workspace, change.Files); err != nil {
				return goal.Change{}, err
			}
			written = record
			return change, nil
		})
		switch {
		case err == nil:
			e.wrote = true
		case errors.Is(err, goal.ErrInvalid) && e.op == goal.OperationUpdate:
			e.RecordFailure(ctx, false, err.Error())
			return PickText(zh, "这次跟进的结果没能通过校验，已记为失败，可以稍后重试。", "This check's result did not pass validation and was recorded as failed. You can retry later."), nil, "failed"
		case errors.Is(err, goal.ErrStateConflict) && e.op == goal.OperationAnswer:
			return PickText(zh, "这个问题已经处理过了。", "This question was already handled."), nil, "blocked"
		case !errors.Is(err, goal.ErrInvalid):
			return PickText(zh, "目标暂时无法保存，请稍后再试。", "The goal could not be saved. Try again later."), nil, "failed"
		default:
			slog.Warn("goal update rejected", "operation", e.op, "error", err)
		}
	}
	reply := strings.TrimSpace(out.Reply)
	if reply == "" && written != nil {
		reply = written.Body
	}
	if reply == "" {
		reply = PickText(zh, "好的。", "OK.")
	}
	if written != nil && e.op == goal.OperationUpdate {
		reply = goal.WithDisclaimer(reply, e.doc.Goal.Category, e.doc.Goal.Language)
	}
	return reply, e.card(ctx, out), "completed"
}

// prepareAnswer binds the question an answer operation answers. A proposal
// is answered without the model (design 4.13). done reports an answer
// already handled here.
func (e *Execution) prepareAnswer(ctx context.Context) (string, string, bool) {
	zh := e.zh()
	q, ok := e.doc.Question(e.in.Action.QuestionID)
	if !ok || q.State != goal.QuestionOpen {
		return PickText(zh, "这个问题已经处理过了。", "This question was already handled."), "blocked", true
	}
	e.answer = strings.TrimSpace(e.in.Action.Answer)
	if e.answer == "" {
		e.answer = strings.TrimSpace(e.in.Content)
	}
	if q.Proposal != nil {
		reply, err := AnswerGoalProposal(ctx, e.goals, e.goals.QueueGoalReview, e.in.OwnerID, e.doc.Goal.ID, q.ID, e.answer, e.in.Run.SessionID)
		if err != nil {
			return PickText(zh, "这个建议暂时无法处理，请稍后再试。", "The suggestion could not be handled. Try again later."), "failed", true
		}
		e.wrote = true
		return reply, "completed", true
	}
	e.question = &q
	return "", "", false
}

// AnswerGoalProposal answers a proposal without the model and returns the
// reply. An accepted end proposal begins closing the goal; the caller
// queues the closing review.
func AnswerGoalProposal(ctx context.Context, repo store.GoalRepository, queue func(ctx context.Context, ownerID, goalID, trigger string) error, ownerID, goalID, questionID, answer, sessionID string) (string, error) {
	var stale, end bool
	doc, err := UpdateGoalDoc(ctx, repo, ownerID, goalID, func(doc goal.Doc) (goal.Change, error) {
		change, s, en, err := goal.AnswerProposal(doc, questionID, answer, sessionID, time.Now())
		stale, end = s, en
		return change, err
	})
	if err != nil {
		return "", err
	}
	zh := doc.Goal.Language != "en"
	switch {
	case stale:
		return PickText(zh, "这个建议基于的设置已经变了，没有照做。需要的话可以重新告诉我。", "The settings this suggestion was based on have changed, so nothing was applied."), nil
	case end:
		if _, err := UpdateGoalDoc(ctx, repo, ownerID, goalID, func(doc goal.Doc) (goal.Change, error) { return goal.BeginClose(doc, time.Now()) }); err != nil {
			return "", err
		}
		if err := queue(ctx, ownerID, goalID, goal.ReviewClose); err != nil {
			slog.Warn("goal closing review not queued", "error", err)
			_, _ = UpdateGoalDoc(context.WithoutCancel(ctx), repo, ownerID, goalID, func(doc goal.Doc) (goal.Change, error) { return goal.FinishClose(doc, false, time.Now()), nil })
		}
		return PickText(zh, "好的，这个目标已结束，正在整理结项总结。", "OK. This goal has ended; the closing summary is being written."), nil
	case goal.Accepts(answer):
		return PickText(zh, "好的，已按建议调整。", "OK, applied the suggestion."), nil
	}
	return PickText(zh, "好的，不改。", "OK, nothing changed."), nil
}

func (e *Execution) today() string {
	loc, err := time.LoadLocation(e.doc.Goal.Timezone)
	if err != nil {
		loc = time.UTC
	}
	return time.Now().In(loc).Format("2006-01-02 15:04 Mon")
}

// ownerText is the input the workflow reads: the owner's sentence, never
// the rest of the main chat (design 5.3).
func (e *Execution) ownerText() string {
	if e.trigger == goal.TriggerSchedule || e.trigger == goal.TriggerManual || e.trigger == goal.TriggerSetup || e.trigger == goal.TriggerReview {
		return ""
	}
	return goal.Truncate(e.in.Content, 4000)
}

// ---------- model output ----------

// ---------- model output → GoalDocUpdate ----------

// ---------- setup ----------

// ---------- version 3 goals ----------

// ---------- review ----------

// ---------- notes before a conversation leaves ----------
