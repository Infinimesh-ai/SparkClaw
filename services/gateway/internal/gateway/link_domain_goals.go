package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"sort"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/goal"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/goals"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/link"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/messagecontrol"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
	"github.com/Chiiz0/SparkClaw/services/link/contract"
)

// The goals domain over the link layer (docs/goals-design.md, JingSi
// repository, sections 4 and 5). The goal rules live in the goals service;
// this file maps the link's goals methods onto it, and its errors and goal
// documents back onto the phone contract.

type linkGoalActionKey struct{}

// goalService is the shared goals service, or nil when the backend has no
// goal store.
func (s *Server) goalService() *goals.Service {
	s.goalsOnce.Do(func() {
		if s.store != nil {
			s.goals = goals.New(s.store, messagecontrol.NewScheduleRegistry(s.store), serverGoalHost{server: s})
		}
	})
	return s.goals
}

// GoalService is the shared goals service, which the goal workflow's
// backend binds to.
func (s *Server) GoalService() *goals.Service { return s.goalService() }

// serverGoalHost runs goal conversations on the Server. It reads the
// Server's fields on every call because tests and goal wiring replace the
// runtime after construction.
type serverGoalHost struct{ server *Server }

func (h serverGoalHost) Running(sessionID string) bool {
	if h.server.link == nil {
		return false
	}
	return h.server.link.runs.running(sessionID)
}

// Send runs the message as the calling device; runs the Gateway starts
// itself run as the goal's phone.
func (h serverGoalHost) Send(ctx context.Context, caller goals.Caller, sessionID, clientMessageID, content string, action agent.GoalAction) (string, error) {
	principal, ok := caller.Entry.(link.Principal)
	if !ok {
		principal = link.Principal{Principal: contract.Principal{OwnerID: caller.OwnerID, DeviceID: caller.DeviceID, Class: contract.ClassPhone}}
	}
	result, err := h.server.goalRunMessage(ctx, principal, sessionID, clientMessageID, content, action)
	return result.RunID, err
}

func (h serverGoalHost) DeleteConversation(ctx context.Context, sessionID string) error {
	return h.server.deleteConversation(ctx, sessionID)
}

func (h serverGoalHost) RunGoalNote(ctx context.Context, ownerID, goalID, sessionID string) error {
	return h.server.runtime.RunGoalNote(ctx, ownerID, goalID, sessionID)
}

func (h serverGoalHost) Go(work func(context.Context)) {
	s := h.server
	s.streamWG.Add(1)
	go func() {
		defer s.streamWG.Done()
		ctx := context.Background()
		if s.lifecycleCtx != nil {
			ctx = context.WithoutCancel(s.lifecycleCtx)
		}
		work(ctx)
	}()
}

func (h serverGoalHost) DefaultWorkspace() string { return h.server.cfg.Workspaces.DefaultRoot }

// goalSessionIndex maps each goal conversation of the owner to its goal.
func (s *Server) goalSessionIndex(ctx context.Context, ownerID string) map[string]string {
	service := s.goalService()
	if service == nil {
		return nil
	}
	return service.SessionIndex(ctx, ownerID)
}

// withGoalID marks a goal conversation's header.
func (s *Server) withGoalID(ctx context.Context, ownerID string, h contract.SessionHeader) contract.SessionHeader {
	if index := s.goalSessionIndex(ctx, ownerID); index != nil {
		h.GoalID = index[h.ID]
	}
	return h
}

// goalSessionLeaving starts note taking for a goal conversation that is
// archived or deleted. handled is false for ordinary conversations.
func (s *Server) goalSessionLeaving(ctx context.Context, ownerID, sessionID string, deleteAfter bool) (bool, error) {
	service := s.goalService()
	if service == nil {
		return false, nil
	}
	return service.SessionLeaving(ctx, ownerID, sessionID, deleteAfter)
}

// goalCards are the goal cards of one goal conversation.
func (s *Server) goalCards(ctx context.Context, ownerID, goalID, sessionID string) goal.SessionLink {
	service := s.goalService()
	if service == nil {
		return goal.SessionLink{}
	}
	return service.Cards(ctx, ownerID, goalID, sessionID)
}

// RunScheduledGoalCheck runs a goal's daily check for the reminder
// scheduler (goals.Service.RunScheduledCheck).
func (s *Server) RunScheduledGoalCheck(ctx context.Context, ownerID, goalID string) error {
	service := s.goalService()
	if service == nil {
		return errors.New("goals are unavailable")
	}
	return service.RunScheduledCheck(ctx, ownerID, goalID)
}

// RunScheduledGoalReview runs a goal's review for its one-off review
// reminder (goals.Service.RunScheduledReview).
func (s *Server) RunScheduledGoalReview(ctx context.Context, ownerID, goalID, trigger string) error {
	service := s.goalService()
	if service == nil {
		return errors.New("goals are unavailable")
	}
	return service.RunScheduledReview(ctx, ownerID, goalID, trigger)
}

// applyGoalRetention purges goals deleted more than goal.DeletedRetention
// ago (goals.Service.ApplyRetention).
func (s *Server) applyGoalRetention(ctx context.Context, now time.Time) {
	if service := s.goalService(); service != nil {
		service.ApplyRetention(ctx, now)
	}
}

// goalRunMessage sends content into a goal conversation as the device's
// message, bound to a typed goal action: the same admission, streaming and
// run status as message.send (design 5.3).
func (s *Server) goalRunMessage(ctx context.Context, principal link.Principal, sessionID, clientMessageID, content string, action agent.GoalAction) (contract.MessageSendResult, error) {
	params, _ := json.Marshal(contract.MessageSendParams{SessionID: sessionID, ClientMessageID: clientMessageID, Content: content})
	principal.Conditions.BrowserSurface = false
	sub := &link.Request{Principal: principal, Op: contract.OpMessageSend, Params: params}
	out, err := s.linkMessageSend(context.WithValue(ctx, linkGoalActionKey{}, action), sub)
	if err != nil {
		return contract.MessageSendResult{}, err
	}
	result, _ := out.(contract.MessageSendResult)
	return result, nil
}

// deleteConversation removes a conversation and its uploads.
func (s *Server) deleteConversation(ctx context.Context, sessionID string) error {
	objects := s.linkSessionUploads(ctx, sessionID)
	if _, err := s.store.DeleteSession(ctx, sessionID); err != nil {
		return err
	}
	for _, path := range objects {
		_ = removeFileQuiet(path)
	}
	if s.link != nil && s.link.push != nil {
		s.link.push.forgetSession(sessionID)
	}
	return nil
}

// ---------- errors ----------

func goalReply(err error) domainReply {
	switch {
	case err == nil:
		return reply(http.StatusOK, map[string]any{})
	case errors.Is(err, goal.ErrNotFound), store.StoreErrorCodeOf(err) == store.StoreErrorNotFound:
		return replyCode(http.StatusNotFound, "goal_not_found")
	case errors.Is(err, goal.ErrRunning):
		return replyCode(http.StatusConflict, "goal_running")
	case errors.Is(err, goal.ErrStateConflict), errors.Is(err, goal.ErrConflict), store.StoreErrorCodeOf(err) == store.StoreErrorConflict:
		return replyCode(http.StatusConflict, "goal_state_conflict")
	case errors.Is(err, goal.ErrInvalid), store.StoreErrorCodeOf(err) == store.StoreErrorInvalid:
		return replyCode(http.StatusBadRequest, "invalid_request")
	}
	var linkErr *contract.Error
	if errors.As(err, &linkErr) {
		switch linkErr.Code {
		case contract.CodeBusy:
			return replyCode(http.StatusConflict, "goal_running")
		case contract.CodeNotFound:
			return replyCode(http.StatusNotFound, "goal_not_found")
		case contract.CodeInvalidRequest, contract.CodeTooLarge:
			return replyCode(http.StatusBadRequest, "invalid_request")
		}
	}
	slog.Warn("goals method failed", "error", err)
	return reply(http.StatusServiceUnavailable, map[string]any{"code": "backend_unavailable", "retryable": true})
}

// ---------- projection ----------

func goalTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

func nonNilMetrics(m []goal.Metric) []goal.Metric {
	if m == nil {
		return []goal.Metric{}
	}
	return m
}

func nonNilStrings(v []string) []string {
	if v == nil {
		return []string{}
	}
	return v
}

// goalStatusJSON is the status. next_steps, actions and needs_input are
// derived from the open decisions, asks and plan for phones that predate
// version 4 (design 5.8).
func goalStatusJSON(doc goal.Doc) map[string]any {
	st := doc.Goal.Status
	out := map[string]any{
		"headline": st.Headline, "summary": st.Summary, "metrics": nonNilMetrics(st.Metrics), "next_steps": nonNilStrings(doc.DerivedNextSteps()),
		"needs_input": doc.NeedsInput(), "focus_hits": nonNilStrings(st.FocusHits), "as_of": st.AsOf,
	}
	out["actions"] = doc.DerivedActions()
	if st.Progress != nil {
		out["progress"] = st.Progress
	}
	return out
}

// goalObjectJSON is a goal-owned object. Its object_id is the owner
// workspace object that object.read serves to the owner's devices.
func goalObjectJSON(o goal.Object) map[string]any {
	return map[string]any{"object_id": linkWorkspaceObjectID("", o.Path), "title": o.Title, "media_type": o.Kind, "updated_at": goalTime(o.UpdatedAt)}
}

func goalRecordJSON(r goal.Record, objects []goal.Object, deleted map[string]bool) map[string]any {
	recordObjects := []map[string]any{}
	for _, id := range r.ObjectIDs {
		for _, o := range objects {
			if o.ID == id {
				recordObjects = append(recordObjects, goalObjectJSON(o))
			}
		}
	}
	provenance := r.Provenance
	if provenance == nil {
		provenance = []goal.Provenance{}
	}
	out := map[string]any{
		"id": r.ID, "seq": r.Seq, "trigger": r.Trigger, "outcome": r.Outcome, "headline": r.Headline, "summary": r.Summary, "body": goal.StripDisclaimer(r.Body),
		"metrics": nonNilMetrics(r.Metrics), "objects": recordObjects, "session_id": r.SessionID, "session_deleted": r.SessionID != "" && deleted[r.SessionID],
		"error": r.Error, "started_at": goalTime(r.StartedAt), "finished_at": goalTime(r.FinishedAt), "provenance": provenance, "completed_at": "",
	}
	if r.CompletedAt != nil {
		out["completed_at"] = goalTime(*r.CompletedAt)
	}
	return out
}

func goalDigestJSON(d goal.Digest) map[string]any {
	return map[string]any{"id": d.ID, "record_id": d.RecordID, "period_from": d.PeriodFrom, "period_to": d.PeriodTo, "summary": d.Summary,
		"progress": d.Progress, "patterns": nonNilStrings(d.Patterns), "body": d.Body, "created_at": goalTime(d.CreatedAt)}
}

// goalJSON is the goal object of the phone contract. full adds the whole
// document: records, notes, objects and conversations.
func (s *Server) goalJSON(ctx context.Context, doc goal.Doc, full bool) map[string]any {
	g := doc.Goal
	rules := []map[string]string{}
	for _, r := range doc.AllFocusRules() {
		rules = append(rules, map[string]string{"text": r.Text})
	}
	deleted := map[string]bool{}
	sessions := []map[string]any{}
	for _, l := range doc.Sessions {
		if l.State == goal.SessionDeleted {
			deleted[l.SessionID] = true
			continue
		}
		if !full {
			continue
		}
		title := ""
		updated := l.UpdatedAt
		if sess, ok, err := s.store.GetSession(ctx, l.SessionID); err == nil && ok {
			title = sess.Title
			if sess.UpdatedAt.After(updated) {
				updated = sess.UpdatedAt
			}
		} else if err == nil && !ok {
			deleted[l.SessionID] = true
			continue
		}
		sessions = append(sessions, map[string]any{"session_id": l.SessionID, "state": l.State, "title": title, "updated_at": goalTime(updated)})
	}
	sort.SliceStable(sessions, func(i, j int) bool { return sessions[i]["updated_at"].(string) > sessions[j]["updated_at"].(string) })
	var last any
	if len(doc.Records) > 0 {
		last = goalRecordJSON(doc.Records[0], doc.Objects, deleted)
	}
	cadence := goals.Cadence(g)
	var awaiting any
	if asks := doc.OpenQuestions(goal.QuestionAsk); len(asks) > 0 {
		q := asks[0]
		awaiting = map[string]any{"id": q.ID, "text": q.Text, "options": nonNilStrings(q.Options), "item_id": q.ItemID, "record_id": q.RecordID, "created_at": goalTime(q.CreatedAt)}
	}
	out := map[string]any{
		// kind is derived for phones that predate version 4 (design 5.8).
		"id": g.ID, "kind": doc.DerivedKind(), "category": g.Category, "disclaimer": goal.Disclaimer(g.Category, g.Language), "title": g.Title, "brief": g.Brief, "state": g.State, "daily_time": cadence.Time,
		"cadence": cadence, "done_criteria": g.DoneCriteria, "boundaries": nonNilStrings(g.Boundaries), "report_style": g.ReportStyle,
		"awaiting": awaiting, "unread_digest": g.UnreadDigestID != "",
		"focus_rules": rules, "status": goalStatusJSON(doc), "quota_exhausted": g.Flags.QuotaExhausted, "needs_input": doc.NeedsInput(),
		"focus_hit": len(g.Status.FocusHits) > 0, "unread": g.UnreadRecordID != "", "unread_record_id": g.UnreadRecordID, "headline": g.Status.Headline,
		"last_record": last, "record_count": doc.RecordCount, "current_session_id": g.CurrentSessionID, "parent_id": g.ParentID,
		"updated_at": goalTime(g.UpdatedAt), "completed_at": "", "revision": g.Revision,
	}
	if g.CompletedAt != nil {
		out["completed_at"] = goalTime(*g.CompletedAt)
	}
	if full {
		// The newest 3 records; goals.records pages the rest (design 5.7).
		records := []map[string]any{}
		for i, r := range doc.Records {
			if i >= 3 {
				break
			}
			records = append(records, goalRecordJSON(r, doc.Objects, deleted))
		}
		notes := []map[string]any{}
		for _, n := range doc.LiveNotes() {
			notes = append(notes, goalNoteJSON(n))
		}
		asks, decisions := []map[string]any{}, []map[string]any{}
		for _, q := range doc.OpenQuestions(goal.QuestionAsk) {
			asks = append(asks, map[string]any{"id": q.ID, "text": q.Text, "options": nonNilStrings(q.Options), "created_at": goalTime(q.CreatedAt)})
		}
		for _, q := range doc.OpenQuestions(goal.QuestionDecide) {
			decisions = append(decisions, map[string]any{"id": q.ID, "text": q.Text, "options": nonNilStrings(q.Options), "origin": q.Origin, "proposal": q.Proposal != nil, "created_at": goalTime(q.CreatedAt)})
		}
		plan := g.Plan
		if plan.Stages == nil {
			plan.Stages = []goal.Stage{}
		}
		if plan.CurrentActions == nil {
			plan.CurrentActions = []goal.PlanAction{}
		}
		out["requirements"], out["plan"], out["asks"], out["decisions"] = doc.Requirements(), plan, asks, decisions
		if dg, ok := doc.LatestDigest(); ok {
			out["latest_digest"] = goalDigestJSON(dg)
		}
		objects := []map[string]any{}
		for _, o := range doc.Objects {
			objects = append(objects, goalObjectJSON(o))
		}
		out["records"], out["notes"], out["objects"], out["sessions"] = records, notes, objects, sessions
	}
	return out
}

func goalNoteJSON(n goal.Note) map[string]any {
	kind := n.Kind
	if kind == "" {
		kind = goal.NoteFact
	}
	return map[string]any{"id": n.ID, "text": n.Text, "source": n.Source, "kind": kind, "updated_at": goalTime(n.UpdatedAt)}
}

// ---------- activity ----------

// annotateGoalActivity names goal runs in projection.activity after their
// goal (design 4.7).
func (s *Server) annotateGoalActivity(ctx context.Context, ownerID string, result any) any {
	service := s.goalService()
	index := s.goalSessionIndex(ctx, ownerID)
	if service == nil || len(index) == 0 {
		return result
	}
	raw, err := json.Marshal(result)
	if err != nil {
		return result
	}
	var body map[string]any
	if json.Unmarshal(raw, &body) != nil {
		return result
	}
	items, _ := body["activities"].([]any)
	docs := map[string]*goal.Doc{}
	for _, item := range items {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		sessionID, _ := m["session_id"].(string)
		goalID := index[sessionID]
		if goalID == "" {
			continue
		}
		doc, seen := docs[goalID]
		if !seen {
			if d, found, err := service.Find(ctx, ownerID, goalID, 30); err == nil && found {
				doc = &d
			}
			docs[goalID] = doc
		}
		if doc == nil {
			continue
		}
		m["goal_id"], m["goal_title"], m["goal_category"] = goalID, doc.Goal.Title, doc.Goal.Category
		runID, _ := m["run_id"].(string)
		m["goal_trigger"] = goals.RunTrigger(*doc, runID)
	}
	return body
}

// ---------- method plumbing ----------

type goalIDArgs struct {
	ID string `json:"id"`
}

type goalCall struct {
	s       *Server
	req     *link.Request
	owner   string
	service *goals.Service
}

// caller is the requesting device.
func (c goalCall) caller() goals.Caller {
	return goals.Caller{OwnerID: c.owner, DeviceID: c.req.Principal.DeviceID, Entry: c.req.Principal}
}

// goalMethod is a goals domain method answered as {status, body}.
func goalMethod[T any](mutation bool, call func(ctx context.Context, c goalCall, args T) domainReply) linkDomainMethod {
	return linkDomainMethod{Mutation: mutation, Call: func(ctx context.Context, s *Server, req *link.Request, raw json.RawMessage) (any, error) {
		args, err := linkArgs[T](raw)
		if err != nil {
			return nil, err
		}
		service := s.goalService()
		if service == nil {
			return nil, link.Errorf(contract.CodeUnsupportedCapability, "goals are unavailable")
		}
		connected, release, err := s.clientConnectionContext(ctx, req.Principal.ClientID)
		if err != nil {
			return nil, link.Errorf(contract.CodeRevoked, "this device was revoked")
		}
		defer release()
		principal := linkRequestPrincipal(req)
		connected = context.WithValue(connected, requestPrincipalContextKey{}, principal)
		answer := call(connected, goalCall{s: s, req: req, owner: req.Principal.OwnerID, service: service}, args)
		if mutation && (answer.Unknown || connected.Err() != nil) {
			return nil, errLinkOutcomeUnknown()
		}
		return s.linkDomainResult(req.Principal.DeviceID, answer)
	}}
}

// goalReply answers with the whole goal, or the error.
func (c goalCall) goalReply(ctx context.Context, doc goal.Doc, err error) domainReply {
	if err != nil {
		return goalReply(err)
	}
	return reply(http.StatusOK, map[string]any{"goal": c.s.goalJSON(ctx, doc, true)})
}

// runReply answers with a started run, or the error.
func runReply(run goals.Run, err error) domainReply {
	if err != nil {
		return goalReply(err)
	}
	return reply(http.StatusOK, map[string]any{"run_id": run.RunID, "session_id": run.SessionID})
}

// ---------- methods ----------

type goalCreateArgs struct {
	Kind     string `json:"kind"`
	Category string `json:"category"`
	// CategoryChosen: the owner picked the category capsule. Phones that do
	// not send it sent "other" when no capsule was picked.
	CategoryChosen *bool  `json:"category_chosen"`
	Request        string `json:"request"`
	ParentID       string `json:"parent_id"`
}

// categoryAuto reports whether setup should classify the goal.
func (a goalCreateArgs) categoryAuto() bool {
	if a.Category == "" {
		return true
	}
	if a.CategoryChosen != nil {
		return !*a.CategoryChosen
	}
	return a.Category == goal.CategoryOther
}

type goalPatchArgs struct {
	ID string `json:"id"`
	goal.PatchInput
}

type goalNoteArgs struct {
	ID     string `json:"id"`
	NoteID string `json:"note_id"`
	Text   string `json:"text"`
	Kind   string `json:"kind"`
}

type goalRecordArgs struct {
	ID        string `json:"id"`
	RecordID  string `json:"record_id"`
	Limit     int    `json:"limit"`
	BeforeSeq int64  `json:"before_seq"`
}

type goalDigestArgs struct {
	ID     string `json:"id"`
	Before int64  `json:"before"`
	Limit  int    `json:"limit"`
}

type goalAnswerArgs struct {
	ID         string `json:"id"`
	QuestionID string `json:"question_id"`
	Option     string `json:"option"`
	Text       string `json:"text"`
}

type goalDiscussArgs struct {
	ID              string `json:"id"`
	ClientMessageID string `json:"client_message_id"`
	Content         string `json:"content"`
}

type goalSessionArgs struct {
	ID    string `json:"id"`
	Fresh bool   `json:"fresh"`
}

type goalDeleteArgs struct {
	ID             string `json:"id"`
	DeleteSessions bool   `json:"delete_sessions"`
}

func init() {
	transition := func(to string) linkDomainMethod {
		return goalMethod(true, func(ctx context.Context, c goalCall, a goalIDArgs) domainReply {
			doc, err := c.service.Transition(ctx, c.owner, a.ID, to)
			return c.goalReply(ctx, doc, err)
		})
	}
	registerLinkDomain("goals", map[string]linkDomainMethod{
		"goals.list": goalMethod(false, func(ctx context.Context, c goalCall, _ struct{}) domainReply {
			docs, err := c.service.List(ctx, c.owner)
			if err != nil {
				return goalReply(err)
			}
			list := []map[string]any{}
			var revision int64
			for _, d := range docs {
				list = append(list, c.s.goalJSON(ctx, d, false))
				revision += d.Goal.Revision
			}
			return reply(http.StatusOK, map[string]any{"goals": list, "revision": revision})
		}),
		"goals.updates": goalMethod(false, func(ctx context.Context, c goalCall, _ struct{}) domainReply {
			docs, err := c.service.Updates(ctx, c.owner)
			if err != nil {
				return goalReply(err)
			}
			list := []map[string]any{}
			for _, d := range docs {
				list = append(list, c.s.goalJSON(ctx, d, false))
			}
			return reply(http.StatusOK, map[string]any{"goals": list})
		}),
		"goals.get": goalMethod(false, func(ctx context.Context, c goalCall, a goalIDArgs) domainReply {
			doc, err := c.service.Get(ctx, c.owner, a.ID)
			return c.goalReply(ctx, doc, err)
		}),
		"goals.records": goalMethod(false, func(ctx context.Context, c goalCall, a goalRecordArgs) domainReply {
			page, err := c.service.Records(ctx, c.owner, a.ID, a.BeforeSeq, a.Limit)
			if err != nil {
				return goalReply(err)
			}
			deleted := map[string]bool{}
			for _, l := range page.Doc.Sessions {
				if l.State == goal.SessionDeleted {
					deleted[l.SessionID] = true
				}
			}
			out := []map[string]any{}
			for _, r := range page.Records {
				out = append(out, goalRecordJSON(r, page.Doc.Objects, deleted))
			}
			body := map[string]any{"records": out}
			if page.NextBeforeSeq > 0 {
				body["next_before_seq"] = page.NextBeforeSeq
			}
			return reply(http.StatusOK, body)
		}),
		"goals.digests": goalMethod(false, func(ctx context.Context, c goalCall, a goalDigestArgs) domainReply {
			page, err := c.service.Digests(ctx, c.owner, a.ID, a.Before, a.Limit)
			if err != nil {
				return goalReply(err)
			}
			out := []map[string]any{}
			for _, d := range page.Digests {
				out = append(out, goalDigestJSON(d))
			}
			body := map[string]any{"digests": out}
			if page.NextBefore > 0 {
				body["next_before"] = page.NextBefore
			}
			return reply(http.StatusOK, body)
		}),
		"goals.answer": goalMethod(true, func(ctx context.Context, c goalCall, a goalAnswerArgs) domainReply {
			answered, err := c.service.Answer(ctx, c.caller(), a.ID, a.QuestionID, a.Option, a.Text)
			if err != nil {
				return goalReply(err)
			}
			if answered.Doc != nil {
				return c.goalReply(ctx, *answered.Doc, nil)
			}
			return runReply(answered.Run, nil)
		}),
		"goals.dismiss": goalMethod(true, func(ctx context.Context, c goalCall, a goalAnswerArgs) domainReply {
			doc, err := c.service.Dismiss(ctx, c.owner, a.ID, a.QuestionID)
			return c.goalReply(ctx, doc, err)
		}),
		"goals.review": goalMethod(true, func(ctx context.Context, c goalCall, a goalIDArgs) domainReply {
			if err := c.service.Review(ctx, c.owner, a.ID); err != nil {
				return goalReply(err)
			}
			return reply(http.StatusOK, map[string]any{"queued": true})
		}),
		"goals.export": goalMethod(false, func(ctx context.Context, c goalCall, a goalIDArgs) domainReply {
			markdown, err := c.service.Export(ctx, c.owner, a.ID)
			if err != nil {
				return goalReply(err)
			}
			return reply(http.StatusOK, map[string]any{"markdown": markdown})
		}),
		"goals.templates": goalMethod(false, func(ctx context.Context, c goalCall, a struct {
			Category string `json:"category"`
			Language string `json:"language"`
		}) domainReply {
			return reply(http.StatusOK, map[string]any{"templates": goals.Templates(a.Category, a.Language)})
		}),
		"goals.metrics": goalMethod(false, func(ctx context.Context, c goalCall, a goalRecordArgs) domainReply {
			series, err := c.service.Metrics(ctx, c.owner, a.ID, a.Limit)
			if err != nil {
				return goalReply(err)
			}
			return reply(http.StatusOK, map[string]any{"series": series})
		}),
		"goals.create": goalMethod(true, func(ctx context.Context, c goalCall, a goalCreateArgs) domainReply {
			doc, run, err := c.service.Create(ctx, c.caller(), goals.CreateInput{Category: a.Category, CategoryAuto: a.categoryAuto(), Request: a.Request, ParentID: a.ParentID})
			if err != nil {
				return goalReply(err)
			}
			return reply(http.StatusOK, map[string]any{"goal": c.s.goalJSON(ctx, doc, true), "session_id": run.SessionID, "run_id": run.RunID})
		}),
		"goals.confirm": goalMethod(true, func(ctx context.Context, c goalCall, a goalIDArgs) domainReply {
			doc, run, err := c.service.Confirm(ctx, c.caller(), a.ID)
			if err != nil {
				return goalReply(err)
			}
			return reply(http.StatusOK, map[string]any{"goal": c.s.goalJSON(ctx, doc, true), "session_id": run.SessionID, "run_id": run.RunID})
		}),
		"goals.patch": goalMethod(true, func(ctx context.Context, c goalCall, a goalPatchArgs) domainReply {
			doc, err := c.service.Patch(ctx, c.owner, a.ID, a.PatchInput)
			return c.goalReply(ctx, doc, err)
		}),
		"goals.notes.put": goalMethod(true, func(ctx context.Context, c goalCall, a goalNoteArgs) domainReply {
			doc, note, err := c.service.PutNote(ctx, c.owner, a.ID, a.NoteID, a.Text, a.Kind)
			if err != nil {
				return goalReply(err)
			}
			return reply(http.StatusOK, map[string]any{"goal": c.s.goalJSON(ctx, doc, true), "note": goalNoteJSON(note)})
		}),
		"goals.notes.delete": goalMethod(true, func(ctx context.Context, c goalCall, a goalNoteArgs) domainReply {
			doc, err := c.service.DeleteNote(ctx, c.owner, a.ID, a.NoteID)
			return c.goalReply(ctx, doc, err)
		}),
		"goals.records.delete": goalMethod(true, func(ctx context.Context, c goalCall, a goalRecordArgs) domainReply {
			doc, err := c.service.DeleteRecord(ctx, c.owner, a.ID, a.RecordID)
			return c.goalReply(ctx, doc, err)
		}),
		"goals.discuss": goalMethod(true, func(ctx context.Context, c goalCall, a goalDiscussArgs) domainReply {
			return runReply(c.service.Discuss(ctx, c.caller(), a.ID, a.ClientMessageID, a.Content))
		}),
		"goals.session": goalMethod(true, func(ctx context.Context, c goalCall, a goalSessionArgs) domainReply {
			sessionID, err := c.service.Session(ctx, c.caller(), a.ID, a.Fresh)
			if err != nil {
				return goalReply(err)
			}
			return reply(http.StatusOK, map[string]any{"session_id": sessionID})
		}),
		"goals.run_now": goalMethod(true, func(ctx context.Context, c goalCall, a goalIDArgs) domainReply {
			return runReply(c.service.RunNow(ctx, c.caller(), a.ID))
		}),
		"goals.pause":  transition(goal.StatePaused),
		"goals.resume": transition(goal.StateActive),
		"goals.complete": goalMethod(true, func(ctx context.Context, c goalCall, a goalIDArgs) domainReply {
			doc, err := c.service.Complete(ctx, c.owner, a.ID)
			return c.goalReply(ctx, doc, err)
		}),
		"goals.reopen": transition(goal.StateActive),
		"goals.read": goalMethod(true, func(ctx context.Context, c goalCall, a goalRecordArgs) domainReply {
			doc, err := c.service.MarkRead(ctx, c.owner, a.ID, a.RecordID)
			return c.goalReply(ctx, doc, err)
		}),
		"goals.delete": goalMethod(true, func(ctx context.Context, c goalCall, a goalDeleteArgs) domainReply {
			doc, err := c.service.Delete(ctx, c.owner, a.ID, a.DeleteSessions)
			if err != nil {
				return goalReply(err)
			}
			return reply(http.StatusOK, map[string]any{"id": doc.Goal.ID, "deleted": true})
		}),
	})
}
