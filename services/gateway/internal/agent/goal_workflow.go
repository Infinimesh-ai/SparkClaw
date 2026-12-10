package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/goal"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/infinimeshinfo"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/modelrouter"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/textlang"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/websearch"
)

// GoalRunTimeout is the time budget of one goal run: the scheduler's job
// timeout, unchanged this phase (design 5.4). Tests shorten it.
var GoalRunTimeout = 5 * time.Minute

// GoalAction is a typed goal operation that skips intent routing: requests
// from the 目标 tab, daily checks and setup (design 5.3). The goal must
// belong to the message's owner.
type GoalAction struct {
	GoalID    string `json:"goal_id"`
	Operation string `json:"operation"`
	Trigger   string `json:"trigger"`
	// QuestionID and Answer bind an answer operation to its question.
	QuestionID string `json:"question_id,omitempty"`
	Answer     string `json:"answer,omitempty"`
	// Review is the kind of a review operation: auto, manual or close.
	Review string `json:"review,omitempty"`
}

type goalActionKey struct{}

// WithGoalAction binds a typed goal action to the next message handled
// under ctx.
func WithGoalAction(ctx context.Context, action GoalAction) context.Context {
	return context.WithValue(ctx, goalActionKey{}, action)
}

func goalActionFrom(ctx context.Context) (GoalAction, bool) {
	action, ok := ctx.Value(goalActionKey{}).(GoalAction)
	return action, ok && action.GoalID != ""
}

// GoalBackend gives the goal workflow its document store, Info search and
// the conversation side of creating a goal from the main chat.
type GoalBackend interface {
	store.GoalRepository
	SearchInfo(ctx context.Context, query string) (websearch.Result, error)
	// CreateGoalFromChat creates a goal in setup on the device of the main
	// chat conversation sessionID, with its own conversation, and starts
	// the setup questionnaire there.
	CreateGoalFromChat(ctx context.Context, ownerID, sessionID, category, request string) (goal.Doc, error)
	// QueueGoalReview queues one hidden review run of the goal (design
	// 5.6); trigger is auto, manual or close.
	QueueGoalReview(ctx context.Context, ownerID, goalID, trigger string) error
}

// WithGoals enables the 目标 workflow.
func (r Runtime) WithGoals(backend GoalBackend) Runtime {
	r.goals = backend
	return r
}

// HandleGoalAction runs one typed goal action in sessionID. content is the
// owner's text, or the check marker of an input-free check.
func (r Runtime) HandleGoalAction(ctx context.Context, sessionID, messageID, runID, content string, action GoalAction, ingress *app.MessageIngressContext, emit StreamHandler) (Result, error) {
	return r.handleMessage(WithGoalAction(ctx, action), sessionID, content, nil, emit, messageID, runID, ingress, nil)
}

// IsInfoQuotaError reports an Info answer that the search quota is used up.
func IsInfoQuotaError(err error) bool {
	var api *infinimeshinfo.APIError
	if errors.As(err, &api) {
		code := strings.ToUpper(api.Code)
		return api.StatusCode == 402 || strings.Contains(code, "QUOTA") || strings.Contains(code, "CREDIT") || strings.Contains(code, "INSUFFICIENT") || strings.Contains(code, "BALANCE")
	}
	text := strings.ToLower(fmt.Sprint(err))
	return err != nil && (strings.Contains(text, "quota_exceeded") || strings.Contains(text, "insufficient credit") || strings.Contains(text, "quota exhausted"))
}

// ---------- profile ----------

type goalProfile struct{}

func (goalProfile) ID() app.WorkflowID           { return app.WorkflowGoalManage }
func (goalProfile) Revision() int                { return 1 }
func (goalProfile) Capability() app.CapabilityID { return app.CapabilityGoalManage }
func (goalProfile) Finalization() workflowFinalizationMode {
	return workflowFinalizationModel
}
func (goalProfile) Prepare(*app.WorkflowState) (workflowPreparation, error) {
	return workflowPreparation{}, nil
}
func (goalProfile) TransitionInstruction(app.ToolOutcome, app.NodeAssessment) string { return "" }
func (goalProfile) StageContext(s *app.WorkflowState) workflowStageContext {
	return workflowStageContextForState(s, "goal", "records", "local", "", "Use only the bound goal document.")
}
func (goalProfile) Assess(_ *app.WorkflowState, o app.ToolOutcome) app.NodeAssessment {
	return terminalGenericAssessment(o, "goal_updated", "goal_update_failed")
}

func goalVariant(key, zh, en string, op app.RouteOperation, description string, examples, negatives []string) workflowRoutingVariant {
	return workflowRoutingVariant{Key: key, ClarifyLabel: workflowClarifyLabel{ZH: zh, EN: en}, Route: workflowRouteTemplate{Operation: op}, TreeDescription: description, EmbedTexts: examples, HardNegatives: negatives}
}

// RoutingSemantics is used only for main-chat intent routing; the 目标 tab
// and daily checks bind a GoalAction and never route.
func (goalProfile) RoutingSemantics() workflowRoutingSemantics {
	return workflowRoutingSemantics{Variants: []workflowRoutingVariant{
		goalVariant("create", "新建一个长期目标", "Create a long-running goal", app.RouteOperationCreate,
			"The owner asks to set up a new long-running goal that SparkClaw follows every day: tracking stocks, news, prices or tickets, or a personal plan such as running, saving or losing weight.",
			[]string{"帮我建个目标，每天跟踪 AI 新闻", "以后每天提醒我记账，帮我盯着", "帮我建一个每周跑 3 次的目标", "新建目标：每天收盘后汇总大盘", "帮我长期关注黄金价格", "Set up a goal to track AI news every day", "建个目标帮我三个月减重 5 公斤"},
			[]string{"提醒我明天 9 点开会", "一分钟后提醒我吃饭", "今天的 AI 新闻有哪些", "黄金现在多少钱", "每天早上八点提醒我喝水"}),
		goalVariant("view", "查看目标进展", "Check a goal's progress", app.RouteOperationRead,
			"The owner asks how one of their existing goals is going, or what its latest check found, without changing it.",
			[]string{"我的跑步目标怎么样了", "股票那个目标最近有什么", "减重目标进展如何", "AI 新闻目标今天说了什么", "How is my running goal going?", "存钱计划完成多少了"},
			[]string{"今天股市怎么样", "跑步有什么好处", "查看我的定时任务", "我的药箱里有什么"}),
		goalVariant("edit", "修改目标设置", "Change a goal's settings", app.RouteOperationEdit,
			"The owner changes an existing goal: its name, what it watches, when it is done, what it must not do, its rhythm or how it reports.",
			[]string{"把股票目标改到晚上 9 点跟进", "AI 新闻那个目标别看融资新闻了", "跑步目标改名叫晨跑计划", "股票目标的重点关注改成跌超 3%", "Move my news goal's daily check to 7 am", "减重目标的汇报只要体重变化就行"},
			[]string{"把喝水提醒改到下午三点", "修改这个文档", "把药箱里布洛芬数量改成 5", "把明天的会议提醒推迟一小时"}),
		goalVariant("update", "更新目标进度", "Report progress on a goal", app.RouteOperationTransform,
			"The owner reports a fact one of their goals watches, such as a run done, weight measured or money saved.",
			[]string{"今天跑了 5 公里", "我存到 800 了", "今天体重 68.5 公斤", "单词背完了 30 个", "I ran 5 km today", "这周已经跑了两次"},
			[]string{"今天天气不错", "跑步机多少钱", "我刚吃了布洛芬", "帮我记一下明天开会"}),
		goalVariant("discuss", "讨论一个目标", "Discuss a goal", app.RouteOperationAnswer,
			"The owner wants to discuss or get advice about one of their existing goals, such as adjusting a plan or understanding what a goal's check reported.",
			[]string{"帮我分析一下跑步计划要不要调整", "股票目标里说的科创 50 为什么跌这么多", "我的存钱计划是不是太激进了", "Should I change my running plan?", "减重目标这周没达标，你觉得问题在哪", "我的新闻目标汇报太长了，聊聊怎么精简"},
			[]string{"为什么科创 50 跌这么多", "怎么科学跑步", "解释一下什么是科创 50", "存钱有什么好方法"}),
	}}
}

func goalNode() app.WorkflowNode {
	return app.WorkflowNode{
		ID: "goal_workflow", InitialStage: "goal_workflow",
		Goal: app.NodeGoal{ObjectiveIDs: []string{"objective_1"}, Summary: "Run the bound goal operation on one owner goal document", Completion: app.CompletionEvidence},
		InitialScope: app.CapabilityScope{Requirements: []app.CapabilityRequirement{
			{Name: app.ToolCapabilityGoalDocRead}, {Name: app.ToolCapabilityGoalDocWrite}, {Name: app.ToolCapabilityGoalWebSearch},
		}},
		// No approval-requiring tool can exist in this scope (design 5.3).
		AllowedRisks: []app.RiskLevel{app.RiskRead, app.RiskDraft}, MaxAttempts: 1, InvocationMode: app.WorkflowInvocationDirectOnce,
	}
}

func (p goalProfile) Resolve(route app.RouteDecision, turn string) (app.IntentEnvelope, app.WorkflowPlan, error) {
	n := goalNode()
	return singleObjectiveIntent(turn, app.IntentDomainGoal, app.IntentOperation(route.Slots.Operation), app.TargetRef{Kind: app.TargetKindNone}, app.DataScopeLocal),
		app.WorkflowPlan{SchemaVersion: 1, ProfileID: p.ID(), ProfileRevision: p.Revision(), InitialNodeIDs: []app.WorkflowNodeID{n.ID}, Completion: app.CompletionEvidence, Nodes: []app.WorkflowNode{n}}, nil
}

// goalOperationForRoute maps the main-chat route operation to a goal operation.
func goalOperationForRoute(op app.RouteOperation) string {
	switch op {
	case app.RouteOperationCreate:
		return goal.OperationCreate
	case app.RouteOperationRead:
		return goal.OperationView
	case app.RouteOperationEdit:
		return goal.OperationEdit
	case app.RouteOperationTransform:
		return goal.OperationUpdate
	default:
		return goal.OperationDiscuss
	}
}

// ---------- entry ----------

// goalActionForMessage returns the goal action of a message: an explicit
// GoalAction, or discuss for a message sent in a goal conversation.
func (r Runtime) goalActionForMessage(ctx context.Context, ownerID, sessionID string) (GoalAction, bool, error) {
	if action, ok := goalActionFrom(ctx); ok {
		return action, true, nil
	}
	links, err := r.goals.ListGoalSessions(ctx, ownerID)
	if err != nil {
		return GoalAction{}, false, err
	}
	for _, link := range links {
		if link.SessionID == sessionID && link.State != goal.SessionDeleted {
			return GoalAction{GoalID: link.GoalID, Operation: goal.OperationDiscuss, Trigger: goal.TriggerDiscuss}, true, nil
		}
	}
	return GoalAction{}, false, nil
}

type goalRunInput struct {
	run       app.AgentRun
	ownerID   string
	action    GoalAction
	content   string
	route     app.ReturnRoute
	emit      StreamHandler
	mainChat  bool
	sessionID string
}

func goalZH(doc goal.Doc, text string) bool {
	if doc.Goal.Language != "" {
		return doc.Goal.Language == "zh"
	}
	return textlang.IsChinese(text)
}

// runGoalAction runs one goal operation on a bound goal document. Every
// write goes through GoalDocUpdate validation and one store change.
func (r Runtime) runGoalAction(ctx context.Context, in goalRunInput) (Result, error) {
	doc, found, err := r.goals.GetGoal(ctx, in.ownerID, in.action.GoalID, 10)
	if err != nil {
		return Result{}, fmt.Errorf("load goal: %w", err)
	}
	if found && doc.Goal.State == goal.StateSettingUp && (in.action.Operation == goal.OperationDiscuss || in.action.Operation == goal.OperationEdit) {
		// Any owner turn in a goal still setting up continues setup, also
		// a retry after a failed first run; it is labelled create.
		in.action.Operation = goal.OperationCreate
	}
	route := app.RouteDecision{SchemaVersion: app.RouteDecisionSchemaVersion, Status: app.RouteMatched, CatalogRevision: r.capabilities.Revision(),
		Confidence: 1, Reason: "goal_action:" + in.action.Operation}
	if path, err := r.capabilities.PathTo(app.CapabilityGoalManage); err == nil {
		route.CapabilityPath = path
	}
	route.Slots = app.RouteSlots{Operation: app.RouteOperationAnswer, Query: semanticRoutingContent(in.content), TargetRef: in.action.GoalID}
	if in.run.MessageContext != nil {
		in.run.MessageContext.Route = route
	}
	in.run.ModelLane = "goal"
	r.addAudit(ctx, app.AuditEvent{SessionID: in.run.SessionID, RunID: in.run.ID, Actor: "goal_workflow", Type: "goal.action.bound",
		Summary: "Typed goal action bypassed intent routing", Fields: map[string]any{"goal_id": in.action.GoalID, "operation": in.action.Operation, "trigger": in.action.Trigger, "main_chat": in.mainChat}})
	if !found {
		zh := textlang.IsChinese(in.content)
		return r.finishGoalRun(ctx, in, route, "blocked", pickText(zh, "这个目标已不存在。", "This goal no longer exists."), nil)
	}
	op := in.action.Operation
	if !goal.ValidOperation(op) {
		return Result{}, errors.New("unknown goal operation")
	}
	trigger := in.action.Trigger
	if !goal.ValidTrigger(trigger) {
		trigger = goal.TriggerDiscuss
	}
	timed, cancel := context.WithTimeout(ctx, GoalRunTimeout)
	defer cancel()
	exec := goalExecution{r: r, in: in, doc: doc, op: op, trigger: trigger, started: in.run.StartedAt}
	live := doc.Goal.State == goal.StateActive || doc.Goal.State == goal.StatePaused
	if live && !doc.Goal.Flags.V4Migrated && op != goal.OperationCreate {
		// A version 3 goal is split at its first run (design 5.8).
		exec.migrate(timed)
	}
	if op == goal.OperationUpdate && trigger == goal.TriggerSchedule {
		// A new check point: open asks expire (design 4.13).
		expired := false
		_ = r.applyGoalChange(timed, in.ownerID, doc.Goal.ID, func(d goal.Doc) (goal.Change, error) {
			change, ok := goal.ExpireAsks(d, time.Now())
			if !ok {
				return goal.Base(d, time.Now()), nil
			}
			expired = true
			return change, nil
		})
		if expired {
			exec.reload(timed)
		}
	}
	var reply, state string
	var card map[string]any
	if op == goal.OperationReview {
		kind := in.action.Review
		if kind == "" {
			kind = goal.ReviewManual
		}
		reply, state = exec.review(timed, kind)
	} else {
		reply, card, state = exec.run(timed)
	}
	if timed.Err() != nil && op == goal.OperationUpdate && state != "completed" {
		// A check that ran out of time records a failure (design 5.4).
		reply = exec.recordFailure(context.WithoutCancel(ctx), true, "timeout")
		state = "failed"
	}
	exec.maybeQueueReview(context.WithoutCancel(ctx))
	return r.finishGoalRun(ctx, in, route, state, reply, card)
}

func pickText(zh bool, chinese, english string) string {
	if zh {
		return chinese
	}
	return english
}

// finishGoalRun persists the reply, attaches any goal card and completes
// the run. The reply is stored before finishRun saves the final state.
func (r Runtime) finishGoalRun(ctx context.Context, in goalRunInput, route app.RouteDecision, state, reply string, card map[string]any) (Result, error) {
	ctx = context.WithoutCancel(ctx)
	now := time.Now().UTC()
	run := in.run
	if in.emit != nil && reply != "" {
		_ = in.emit(StreamEvent{Type: "text_delta", Text: reply})
	}
	// The reply and its card are stored before the run ends: a client
	// refetches the conversation when the run finishes and must find both.
	message, err := r.store.AddMessage(ctx, app.Message{SessionID: run.SessionID, RunID: run.ID, Role: "assistant", Content: reply, CreatedAt: now})
	if err != nil {
		return Result{}, fmt.Errorf("persist goal reply: %w", err)
	}
	if card != nil && !in.mainChat {
		if raw, err := json.Marshal(card); err == nil {
			_ = r.applyGoalChange(ctx, in.ownerID, in.action.GoalID, func(doc goal.Doc) (goal.Change, error) {
				return goal.AttachCard(doc, run.SessionID, message.ID, raw, time.Now())
			})
		}
	}
	status := app.WorkflowResultSucceeded
	if state != "completed" {
		status = app.WorkflowResultBlocked
	}
	finished, err := r.finishRun(ctx, run, runFinish{
		Label: "goal", State: state, Summary: reply, Now: now, Trail: runTrailNone,
		Result: func(ctx context.Context, run app.AgentRun) (*app.WorkflowResult, error) {
			ownerID, authorization, err := r.workflowResultIdentity(ctx, run)
			if err != nil {
				return nil, err
			}
			return &app.WorkflowResult{
				SchemaVersion: app.WorkflowResultSchemaVersion, ID: "workflow_result_" + run.ID, RunID: run.ID, OwnerID: ownerID, Authorization: authorization,
				Status: status, CapabilityPath: append([]app.CapabilityID(nil), route.CapabilityPath...), Workflow: app.WorkflowContractRef{ID: app.WorkflowGoalManage, Revision: 1},
				Content:     app.MessageContent{Parts: []app.MessagePart{{ID: "result_text", Kind: app.MessagePartText, Disposition: app.MessageDispositionInline, Text: reply}}},
				ReturnRoute: workflowResultReturnRoute(status, in.route),
			}, nil
		},
		AfterMessage: func(ctx context.Context, run app.AgentRun) {
			r.addAudit(ctx, app.AuditEvent{SessionID: run.SessionID, RunID: run.ID, Actor: "goal_workflow", Type: "goal.run.finished", Summary: state,
				Fields: map[string]any{"goal_id": in.action.GoalID, "operation": in.action.Operation, "trigger": in.action.Trigger}})
		},
	})
	if err != nil {
		return Result{}, err
	}
	return Result{Run: finished.Run, Message: message, RouteDecision: &route, WorkflowResult: finished.WorkflowResult, ToolCalls: []app.ToolCall{}, Approvals: []app.Approval{}}, nil
}

// applyGoalChange computes a change from the current document and writes
// it, recomputing on a concurrent write.
func (r Runtime) applyGoalChange(ctx context.Context, ownerID, goalID string, compute func(goal.Doc) (goal.Change, error)) error {
	return UpdateGoal(ctx, r.goals, ownerID, goalID, compute)
}

// UpdateGoal reads the goal, computes a change and writes it; a write
// that lost a race to another writer is recomputed (at most 4 times).
func UpdateGoal(ctx context.Context, repo store.GoalRepository, ownerID, goalID string, compute func(goal.Doc) (goal.Change, error)) error {
	_, err := UpdateGoalDoc(ctx, repo, ownerID, goalID, compute)
	return err
}

// UpdateGoalDoc is UpdateGoal returning the written document.
func UpdateGoalDoc(ctx context.Context, repo store.GoalRepository, ownerID, goalID string, compute func(goal.Doc) (goal.Change, error)) (goal.Doc, error) {
	for attempt := 0; ; attempt++ {
		doc, found, err := repo.GetGoal(ctx, ownerID, goalID, 10)
		if err != nil {
			return goal.Doc{}, err
		}
		if !found {
			return goal.Doc{}, goal.ErrNotFound
		}
		change, err := compute(doc)
		if err != nil {
			return goal.Doc{}, err
		}
		written, err := repo.ApplyGoalChange(ctx, ownerID, change)
		if errors.Is(err, goal.ErrConflict) && attempt < 3 {
			continue
		}
		return written, err
	}
}

// ---------- main chat ----------

// runGoalFromMainChat resolves the goal a main-chat request means and runs
// the same workflow, reading only this one sentence (design 5.3).
func (r Runtime) runGoalFromMainChat(ctx context.Context, run app.AgentRun, route app.RouteDecision, content, ownerID string, returnRoute app.ReturnRoute, emit StreamHandler) (Result, error) {
	op := goalOperationForRoute(route.Slots.Operation)
	zh := textlang.IsChinese(content)
	in := goalRunInput{run: run, ownerID: ownerID, content: content, route: returnRoute, emit: emit, mainChat: true}
	if op == goal.OperationCreate {
		doc, err := r.goals.CreateGoalFromChat(ctx, ownerID, run.SessionID, guessGoalCategory(content), content)
		in.action = GoalAction{GoalID: doc.Goal.ID, Operation: goal.OperationCreate, Trigger: goal.TriggerMainChat}
		if err != nil {
			return r.finishGoalRun(ctx, in, route, "failed", pickText(zh, "目标暂时无法新建，请稍后在「目标」里再试。", "The goal could not be created. Try again later from Goals."), nil)
		}
		return r.finishGoalRun(ctx, in, route, "completed", pickText(zh,
			"已新建目标「"+doc.Goal.Title+"」。到手机的「目标」里完成几项设置后，静思会按节奏跟进。",
			"Created the goal “"+doc.Goal.Title+"”. Finish a few settings in Goals on your phone and JingSi will follow it on schedule."), nil)
	}
	docs, err := r.goals.ListGoals(ctx, ownerID)
	if err != nil {
		return Result{}, err
	}
	candidates := []goal.Doc{}
	for _, d := range docs {
		if d.Goal.State == goal.StateActive || d.Goal.State == goal.StatePaused || d.Goal.State == goal.StateSettingUp {
			candidates = append(candidates, d)
		}
	}
	picked, ambiguous := matchGoal(candidates, content, route.Slots.TargetRef)
	if picked == nil {
		in.action = GoalAction{Operation: op, Trigger: goal.TriggerMainChat}
		text := pickText(zh, "还没有可以对应的目标。可以说“帮我建个目标……”新建一个。", "There is no matching goal yet. Say “set up a goal to …” to create one.")
		if len(ambiguous) > 0 {
			names := []string{}
			for i, d := range ambiguous {
				names = append(names, fmt.Sprintf("%d. %s", i+1, d.Goal.Title))
			}
			text = pickText(zh, "你指的是哪个目标？请带上目标名称再说一次：\n", "Which goal do you mean? Say it again with the goal's name:\n") + strings.Join(names, "\n")
		}
		return r.finishGoalRun(ctx, in, route, "clarification_required", text, nil)
	}
	in.action = GoalAction{GoalID: picked.Goal.ID, Operation: op, Trigger: goal.TriggerMainChat}
	return r.runGoalAction(ctx, in)
}

// matchGoal picks the goal a sentence names: the goal whose title or
// category words it mentions best. Several equally good matches, or no
// match among several goals, are ambiguous.
func matchGoal(candidates []goal.Doc, text, ref string) (*goal.Doc, []goal.Doc) {
	text = strings.ToLower(text + " " + ref)
	best, bestScore := -1, 0
	tie := false
	for i, d := range candidates {
		score := goalMatchScore(d.Goal, text)
		switch {
		case score > bestScore:
			best, bestScore, tie = i, score, false
		case score == bestScore && score > 0:
			tie = true
		}
	}
	if best >= 0 && !tie {
		return &candidates[best], nil
	}
	if len(candidates) == 1 {
		return &candidates[0], nil
	}
	return nil, candidates
}

var goalCategoryWords = map[string][]string{
	goal.CategoryFinance: {"股票", "股市", "大盘", "a股", "基金", "理财", "存钱", "黄金", "stock", "fund", "saving", "gold"},
	goal.CategoryNews:    {"新闻", "资讯", "要闻", "news"},
	goal.CategorySport:   {"跑步", "运动", "健身", "跑", "球", "run", "sport", "workout"},
	goal.CategoryHealth:  {"减重", "减肥", "体重", "喝水", "睡眠", "健康", "weight", "health", "sleep"},
	goal.CategoryStudy:   {"学习", "单词", "论文", "考试", "study", "word", "paper"},
	goal.CategoryLife:    {"门票", "习惯", "生活", "ticket", "habit"},
}

func goalMatchScore(g goal.Goal, text string) int {
	score := 0
	title := strings.ToLower(g.Title)
	if title != "" && strings.Contains(text, title) {
		score += 10
	}
	runes := []rune(title)
	for i := 0; i+1 < len(runes); i++ {
		if pair := string(runes[i : i+2]); strings.TrimSpace(pair) == pair && strings.Contains(text, pair) {
			score++
		}
	}
	for _, word := range strings.Fields(title) {
		if len(word) > 3 && strings.Contains(text, word) {
			score += 2
		}
	}
	for _, word := range goalCategoryWords[g.Category] {
		if strings.Contains(text, word) {
			score += 2
			break
		}
	}
	return score
}

// guessGoalCategory reads the category of a main-chat creation request;
// setup refines everything else. Version 4 goals have no kind.
func guessGoalCategory(text string) string {
	lower := strings.ToLower(text)
	for _, c := range []string{goal.CategoryFinance, goal.CategoryNews, goal.CategoryHealth, goal.CategorySport, goal.CategoryStudy, goal.CategoryLife} {
		for _, word := range goalCategoryWords[c] {
			if strings.Contains(lower, word) {
				return c
			}
		}
	}
	return goal.CategoryOther
}

// writeGoalFiles writes a record's 产出物 under the owner's workspace. Paths
// come from goal.ApplyUpdate (goals/<goal_id>/<record>-<n>.<ext>).
func writeGoalFiles(workspace string, files []goal.FileWrite) error {
	for _, f := range files {
		rel := filepath.Clean(filepath.FromSlash(f.Path))
		if filepath.IsAbs(rel) || strings.HasPrefix(rel, "..") {
			return goal.ErrInvalid
		}
		path := filepath.Join(workspace, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return fmt.Errorf("goal object folder: %w", err)
		}
		if err := os.WriteFile(path, f.Content, 0o600); err != nil {
			return fmt.Errorf("goal object: %w", err)
		}
	}
	return nil
}

// confirmPrompt matches a line that asks the owner to tap 开始跟进 / Start.
var confirmPrompt = regexp.MustCompile(`(?i)((tap|click|press|reply|say)\b.{0,20}开始跟进|(点击|点按|轻点|点|回复|发送).{0,6}[“"「『]?开始跟进|开始跟进\s*/\s*start)`)

// stripConfirmPrompt drops the lines of a reply that ask to confirm the
// setup; the rest is kept as written.
func stripConfirmPrompt(text string) string {
	if !confirmPrompt.MatchString(text) {
		return text
	}
	lines := strings.Split(text, "\n")
	kept := lines[:0]
	for _, line := range lines {
		if !confirmPrompt.MatchString(line) {
			kept = append(kept, line)
		}
	}
	return strings.TrimSpace(strings.Join(kept, "\n"))
}

// sameRecordText reports whether two record summaries say the same thing,
// ignoring case, spacing and punctuation.
func sameRecordText(a, b string) bool {
	norm := func(s string) string {
		var out strings.Builder
		for _, r := range strings.ToLower(s) {
			if unicode.IsLetter(r) || unicode.IsDigit(r) {
				out.WriteRune(r)
			}
		}
		return out.String()
	}
	na := norm(a)
	return na != "" && na == norm(b)
}

// retryIncompleteOutput makes one more call when the model ran on to its
// output budget (finish_reason=length). That happens now and then on an
// ordinary goal request (about 1 in 30 on the product model, after ~73 s);
// the same request almost always succeeds on the second try.
func retryIncompleteOutput(ctx context.Context, call func() (modelrouter.ChatResult, error)) (modelrouter.ChatResult, error) {
	response, err := call()
	var incomplete *modelrouter.IncompleteOutputError
	// Whitespace runaway was already retried once by the model router.
	if err != nil && errors.As(err, &incomplete) && incomplete.FinishReason != modelrouter.FinishWhitespaceRunaway && ctx.Err() == nil {
		response, err = call()
	}
	return response, err
}

// recordKey is what two checks are compared by: the summary, or when there
// is none, the headline and the figures.
func recordKey(summary, headline string, metrics []goal.Metric) string {
	if strings.TrimSpace(summary) != "" {
		return summary
	}
	key := headline
	for _, m := range metrics {
		key += "|" + m.Label + "=" + m.Value
	}
	return key
}

// goalTitleForModel hides the placeholder title (the request cut short) so the
// setup model writes a real one instead of keeping it.
func goalTitleForModel(g goal.Goal) string {
	if g.State == goal.StateSettingUp && goal.CutTitle(g.Title) {
		return ""
	}
	return g.Title
}
