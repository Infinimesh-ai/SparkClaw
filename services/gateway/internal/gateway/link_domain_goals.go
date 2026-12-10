package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/goal"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/link"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/messagecontrol"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/websearch"
	"github.com/Chiiz0/SparkClaw/services/link/contract"
)

// The goals domain over the link layer (docs/goals-design.md, JingSi
// repository, sections 4 and 5): long-running goals whose goal document is
// the source of truth. Conversations are only a channel: each goal owns its
// conversations, which desktops do not list.

type linkGoalActionKey struct{}

// goalRepo is the goal store, when the backend has one.
func (s *Server) goalRepo() store.GoalRepository {
	if s.store == nil {
		return nil
	}
	return s.store
}

// goalSessionIndex maps each goal conversation of the owner to its goal.
func (s *Server) goalSessionIndex(ctx context.Context, ownerID string) map[string]string {
	repo := s.goalRepo()
	if repo == nil {
		return nil
	}
	links, err := repo.ListGoalSessions(ctx, ownerID)
	if err != nil {
		return nil
	}
	out := make(map[string]string, len(links))
	for _, l := range links {
		out[l.SessionID] = l.GoalID
	}
	return out
}

// withGoalID marks a goal conversation's header.
func (s *Server) withGoalID(ctx context.Context, ownerID string, h contract.SessionHeader) contract.SessionHeader {
	if index := s.goalSessionIndex(ctx, ownerID); index != nil {
		h.GoalID = index[h.ID]
	}
	return h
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

// goalWorkspace is the owner's workspace, where goal objects are kept.
func (s *Server) goalWorkspace(ctx context.Context, ownerID string) string {
	if profile, found, err := s.store.GetOwnerProfileByID(ctx, ownerID); err == nil && found && strings.TrimSpace(profile.WorkspaceRoot) != "" {
		return strings.TrimSpace(profile.WorkspaceRoot)
	}
	return strings.TrimSpace(s.cfg.Workspaces.DefaultRoot)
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

func goalCadence(g goal.Goal) goal.Cadence {
	if g.Cadence.Valid() {
		return g.Cadence
	}
	return goal.DailyCadence(g.DailyTime)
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
	cadence := goalCadence(g)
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

// ---------- method plumbing ----------

type goalIDArgs struct {
	ID string `json:"id"`
}

type goalCall struct {
	s     *Server
	req   *link.Request
	owner string
	repo  store.GoalRepository
}

// goalMethod is a goals domain method answered as {status, body}.
func goalMethod[T any](mutation bool, call func(ctx context.Context, c goalCall, args T) domainReply) linkDomainMethod {
	return linkDomainMethod{Mutation: mutation, Call: func(ctx context.Context, s *Server, req *link.Request, raw json.RawMessage) (any, error) {
		args, err := linkArgs[T](raw)
		if err != nil {
			return nil, err
		}
		repo := s.goalRepo()
		if repo == nil {
			return nil, link.Errorf(contract.CodeUnsupportedCapability, "goals are unavailable")
		}
		connected, release, err := s.clientConnectionContext(ctx, req.Principal.ClientID)
		if err != nil {
			return nil, link.Errorf(contract.CodeRevoked, "this device was revoked")
		}
		defer release()
		principal := linkRequestPrincipal(req)
		connected = context.WithValue(connected, requestPrincipalContextKey{}, principal)
		answer := call(connected, goalCall{s: s, req: req, owner: req.Principal.OwnerID, repo: repo}, args)
		if mutation && (answer.Unknown || connected.Err() != nil) {
			return nil, errLinkOutcomeUnknown()
		}
		return s.linkDomainResult(req.Principal.DeviceID, answer)
	}}
}

func (c goalCall) get(ctx context.Context, id string) (goal.Doc, error) {
	doc, found, err := c.repo.GetGoal(ctx, c.owner, strings.TrimSpace(id), 10)
	if err != nil {
		return goal.Doc{}, err
	}
	if !found {
		return goal.Doc{}, goal.ErrNotFound
	}
	return doc, nil
}

func (c goalCall) apply(ctx context.Context, id string, compute func(goal.Doc) (goal.Change, error)) (goal.Doc, error) {
	return agent.UpdateGoalDoc(ctx, c.repo, c.owner, strings.TrimSpace(id), compute)
}

func (c goalCall) goalReply(ctx context.Context, doc goal.Doc) domainReply {
	return reply(http.StatusOK, map[string]any{"goal": c.s.goalJSON(ctx, doc, true)})
}

// running reports whether a run is in progress in one of the goal's
// conversations.
func (s *Server) goalRunning(doc goal.Doc) bool {
	if s.link == nil {
		return false
	}
	for _, l := range doc.Sessions {
		if l.State != goal.SessionDeleted && s.link.runs.running(l.SessionID) {
			return true
		}
	}
	return false
}

// ---------- conversations and runs ----------

// goalSession returns the goal's current conversation, creating one on the
// goal's device when there is none or fresh is asked.
func (s *Server) goalSession(ctx context.Context, repo store.GoalRepository, ownerID, deviceID string, doc goal.Doc, fresh bool) (string, goal.Doc, error) {
	if deviceID == "" {
		deviceID = doc.Goal.DeviceID
	}
	if !fresh && doc.Goal.CurrentSessionID != "" {
		if sess, ok, err := s.store.GetSession(ctx, doc.Goal.CurrentSessionID); err == nil && ok && !sess.Hidden {
			// A conversation is seen only by the device it was created on;
			// after the phone is bound again the goal moves to the new one.
			if header, found, err := s.store.SessionHeader(ctx, sess.ID); err != nil || !found || header.OriginDeviceID == deviceID || deviceID == "" {
				return sess.ID, doc, nil
			}
		}
	}
	workspace := doc.Goal.Workspace
	if workspace == "" {
		if profile, found, err := s.store.GetOwnerProfileByID(ctx, ownerID); err == nil && found {
			workspace = profile.WorkspaceRoot
		}
	}
	sess, err := s.store.CreateDeviceSession(ctx, goal.Truncate(doc.Goal.Title, 40), ownerID, workspace, deviceID)
	if err != nil {
		return "", doc, err
	}
	doc, err = agent.UpdateGoalDoc(ctx, repo, ownerID, doc.Goal.ID, func(d goal.Doc) (goal.Change, error) {
		change := goal.LinkSession(d, sess.ID, time.Now())
		change.Goal.DeviceID = deviceID
		return change, nil
	})
	return sess.ID, doc, err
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

// goalTriggerRun starts a check or setup turn that has no owner text: its
// trigger label is written as the owner's message (5.2).
func (s *Server) goalTriggerRun(ctx context.Context, principal link.Principal, repo store.GoalRepository, doc goal.Doc, operation, trigger, content string) (contract.MessageSendResult, string, error) {
	if s.goalRunning(doc) {
		return contract.MessageSendResult{}, "", goal.ErrRunning
	}
	sessionID, doc, err := s.goalSession(ctx, repo, principal.OwnerID, principal.DeviceID, doc, false)
	if err != nil {
		return contract.MessageSendResult{}, "", err
	}
	if content == "" {
		content = goal.TriggerLabel(trigger, doc.Goal.Language, goalLocalNow(doc.Goal))
	}
	result, err := s.goalRunMessage(ctx, principal, sessionID, goal.NewID("goalmsg"), content, agent.GoalAction{GoalID: doc.Goal.ID, Operation: operation, Trigger: trigger})
	return result, sessionID, err
}

// goalActionRun starts a goal action with content as the owner's message.
func (s *Server) goalActionRun(ctx context.Context, principal link.Principal, repo store.GoalRepository, doc goal.Doc, action agent.GoalAction, content string) (contract.MessageSendResult, string, error) {
	if s.goalRunning(doc) {
		return contract.MessageSendResult{}, "", goal.ErrRunning
	}
	sessionID, doc, err := s.goalSession(ctx, repo, principal.OwnerID, principal.DeviceID, doc, false)
	if err != nil {
		return contract.MessageSendResult{}, "", err
	}
	action.GoalID = doc.Goal.ID
	result, err := s.goalRunMessage(ctx, principal, sessionID, goal.NewID("goalmsg"), content, action)
	return result, sessionID, err
}

func goalLocalNow(g goal.Goal) time.Time {
	loc, err := time.LoadLocation(g.Timezone)
	if err != nil {
		loc = time.UTC
	}
	return time.Now().In(loc)
}

// RunScheduledGoalCheck runs a goal's daily check for the reminder
// scheduler: GoalAction{update, schedule} in the goal's current
// conversation, on the goal's device. Paused, finished and deleted goals
// are skipped.
func (s *Server) RunScheduledGoalCheck(ctx context.Context, ownerID, goalID string) error {
	repo := s.goalRepo()
	if repo == nil {
		return errors.New("goals are unavailable")
	}
	doc, found, err := repo.GetGoal(ctx, ownerID, goalID, 1)
	if err != nil {
		return err
	}
	if !found || doc.Goal.State != goal.StateActive {
		return nil
	}
	principal := link.Principal{Principal: contract.Principal{OwnerID: ownerID, DeviceID: doc.Goal.DeviceID, Class: contract.ClassPhone}}
	_, _, err = s.goalTriggerRun(ctx, principal, repo, doc, goal.OperationUpdate, goal.TriggerSchedule, "")
	if errors.Is(err, goal.ErrRunning) {
		return nil
	}
	return err
}

// RunScheduledGoalReview runs a goal's review for its one-off review
// reminder (design 5.6): GoalAction{review} in the goal's current
// conversation. A review that finds the goal busy is put off two minutes.
func (s *Server) RunScheduledGoalReview(ctx context.Context, ownerID, goalID, trigger string) error {
	repo := s.goalRepo()
	if repo == nil {
		return errors.New("goals are unavailable")
	}
	doc, found, err := repo.GetGoal(ctx, ownerID, goalID, 1)
	if err != nil {
		return err
	}
	if !found || !doc.Goal.Live() || doc.Goal.State == goal.StateSettingUp {
		return nil
	}
	principal := link.Principal{Principal: contract.Principal{OwnerID: ownerID, DeviceID: doc.Goal.DeviceID, Class: contract.ClassPhone}}
	content := goal.TriggerLabel(goal.TriggerReview, doc.Goal.Language, goalLocalNow(doc.Goal))
	_, _, err = s.goalActionRun(ctx, principal, repo, doc, agent.GoalAction{Operation: goal.OperationReview, Trigger: goal.TriggerReview, Review: trigger}, content)
	if errors.Is(err, goal.ErrRunning) {
		return s.saveGoalReviewReminder(ctx, repo, ownerID, doc, trigger, time.Now().UTC().Add(2*time.Minute))
	}
	return err
}

// queueGoalReview queues one review of the goal: the review flag and a
// hidden one-off reminder due now. A review already queued is not queued
// again, except a closing review.
func (s *Server) queueGoalReview(ctx context.Context, repo store.GoalRepository, ownerID, goalID, trigger string) error {
	already := false
	doc, err := agent.UpdateGoalDoc(ctx, repo, ownerID, goalID, func(d goal.Doc) (goal.Change, error) {
		change := goal.Base(d, time.Now())
		already = d.Goal.Flags.ReviewQueued
		change.Goal.Flags.ReviewQueued = true
		return change, nil
	})
	if err != nil {
		return err
	}
	if already && trigger != goal.ReviewClose {
		return nil
	}
	if err := s.saveGoalReviewReminder(ctx, repo, ownerID, doc, trigger, time.Now().UTC()); err != nil {
		_ = agent.UpdateGoal(context.WithoutCancel(ctx), repo, ownerID, goalID, func(d goal.Doc) (goal.Change, error) {
			change := goal.Base(d, time.Now())
			change.Goal.Flags.ReviewQueued = false
			return change, nil
		})
		return err
	}
	return nil
}

func (s *Server) saveGoalReviewReminder(ctx context.Context, repo store.GoalRepository, ownerID string, doc goal.Doc, trigger string, due time.Time) error {
	sessionID, doc, err := s.goalSession(ctx, repo, ownerID, "", doc, false)
	if err != nil {
		return err
	}
	g := doc.Goal
	now := time.Now().UTC()
	_, err = messagecontrol.NewScheduleRegistry(s.store).Save(ctx, app.MessageSchedule{
		ID: app.ScheduleID(goal.NewID("goalrev")), SessionID: sessionID,
		Spec: app.ScheduleSpec{SchemaVersion: app.ScheduleSpecSchemaVersion, OwnerID: ownerID, ActorID: ownerID,
			Payload:       app.SchedulePayload{Content: app.MessageContent{Parts: []app.MessagePart{{ID: "goal_review", Kind: app.MessagePartText, Disposition: app.MessageDispositionInline, Text: goal.ReviewText(g.ID, trigger)}}}},
			ReturnRoute:   app.ReturnRoute{Mode: app.ReturnNowhere},
			Authorization: app.MessageAuthorization{PrincipalID: ownerID}},
		DueTime: due, Timezone: g.Timezone,
		DedupeKey: "goal-review:" + g.ID + ":" + now.Format("20060102150405.000"), Status: "pending", CreatedAt: now, UpdatedAt: now,
	})
	return err
}

// goalReviewQueue is the review queue of repo.
func (s *Server) goalReviewQueue(repo store.GoalRepository) func(context.Context, string, string, string) error {
	return func(ctx context.Context, ownerID, goalID, trigger string) error {
		return s.queueGoalReview(ctx, repo, ownerID, goalID, trigger)
	}
}

// ---------- check reminder ----------

// syncGoalReminder keeps one reminder for an active goal on its cadence and
// none otherwise (design 5.4); the recurrence is derived from the cadence. The reminder only names the
// goal; the check reads the goal document when it fires.
func (s *Server) syncGoalReminder(ctx context.Context, repo store.GoalRepository, ownerID string, doc goal.Doc) (goal.Doc, error) {
	registry := messagecontrol.NewScheduleRegistry(s.store)
	g := doc.Goal
	cadence := goalCadence(g)
	if g.ReminderID != "" {
		if existing, ok, err := registry.Get(ctx, app.ScheduleID(g.ReminderID)); err == nil && ok && existing.Status == "pending" {
			same := g.State == goal.StateActive && existing.Recurrence == cadence.Recurrence() && existing.Timezone == g.Timezone &&
				existing.DueTime.In(goalLocation(g)).Format("15:04") == cadence.Time && existing.SessionID != ""
			if same {
				return doc, nil
			}
			if _, err := registry.CancelPending(ctx, existing.ID, ownerID, ownerID, existing.UpdatedAt); err != nil {
				return doc, err
			}
		}
	}
	reminderID := ""
	if g.State == goal.StateActive {
		sessionID, current, err := s.goalSession(ctx, repo, ownerID, "", doc, false)
		if err != nil {
			return doc, err
		}
		doc, g = current, current.Goal
		cadence = goalCadence(g)
		now := time.Now().UTC()
		saved, err := registry.Save(ctx, app.MessageSchedule{
			ID: app.ScheduleID(goal.NewID("goalrem")), SessionID: sessionID,
			Spec: app.ScheduleSpec{SchemaVersion: app.ScheduleSpecSchemaVersion, OwnerID: ownerID, ActorID: ownerID,
				Payload:       app.SchedulePayload{Content: app.MessageContent{Parts: []app.MessagePart{{ID: "goal_check", Kind: app.MessagePartText, Disposition: app.MessageDispositionInline, Text: goal.ScheduleText(g.ID)}}}},
				ReturnRoute:   app.ReturnRoute{Mode: app.ReturnNowhere},
				Authorization: app.MessageAuthorization{PrincipalID: ownerID}},
			DueTime: cadence.NextDue(g.Timezone, now), Timezone: g.Timezone, Recurrence: cadence.Recurrence(),
			DedupeKey: "goal:" + g.ID + ":" + now.Format("20060102150405.000"), Status: "pending", CreatedAt: now, UpdatedAt: now,
		})
		if err != nil {
			return doc, err
		}
		reminderID = string(saved.ID)
	}
	if reminderID == g.ReminderID {
		return doc, nil
	}
	return agent.UpdateGoalDoc(ctx, repo, ownerID, g.ID, func(d goal.Doc) (goal.Change, error) {
		change := goal.Base(d, time.Now())
		change.Goal.ReminderID = reminderID
		return change, nil
	})
}

func goalLocation(g goal.Goal) *time.Location {
	loc, err := time.LoadLocation(g.Timezone)
	if err != nil {
		return time.UTC
	}
	return loc
}

// ---------- notes before a conversation leaves (5.5) ----------

// goalNoteTimeout bounds the background model call that takes a goal
// conversation's notes; on timeout the conversation is archived instead of
// deleted, so nothing is lost.
const goalNoteTimeout = 5 * time.Minute

func goalNoteContext(parent context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(parent, goalNoteTimeout)
}

// goalNoteThen takes the notes of a goal conversation in the background,
// then archives or deletes it. When the notes cannot be taken, deletion
// becomes archiving so nothing is lost.
func (s *Server) goalNoteThen(ownerID, goalID, sessionID string, deleteAfter bool) {
	repo := s.goalRepo()
	if repo == nil {
		return
	}
	s.streamWG.Add(1)
	go func() {
		defer s.streamWG.Done()
		ctx := context.Background()
		if s.lifecycleCtx != nil {
			ctx = context.WithoutCancel(s.lifecycleCtx)
		}
		noteCtx, cancel := goalNoteContext(ctx)
		noteErr := s.runtime.RunGoalNote(noteCtx, ownerID, goalID, sessionID)
		cancel()
		state := goal.SessionArchived
		if noteErr == nil && deleteAfter {
			state = goal.SessionDeleted
		}
		_ = agent.UpdateGoal(ctx, repo, ownerID, goalID, func(d goal.Doc) (goal.Change, error) {
			return goal.SetSessionState(d, sessionID, state, 0, time.Now())
		})
		if state == goal.SessionDeleted {
			_ = s.deleteConversation(ctx, sessionID)
			// The daily reminder lived on that conversation; an active goal
			// gets it back on a new one.
			if doc, found, err := repo.GetGoal(ctx, ownerID, goalID, 1); err == nil && found && doc.Goal.State == goal.StateActive {
				if _, err := s.syncGoalReminder(ctx, repo, ownerID, doc); err != nil {
					slog.Warn("goal reminder was not restored", "goal_id", goalID, "error", err)
				}
			}
		} else if _, err := s.store.SetSessionArchived(ctx, sessionID, true); err != nil {
			slog.Warn("goal conversation was not archived", "goal_id", goalID, "error", err)
		}
	}()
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

// goalSessionLeaving starts note taking for a goal conversation that is
// archived or deleted. handled is false for ordinary conversations.
func (s *Server) goalSessionLeaving(ctx context.Context, ownerID, sessionID string, deleteAfter bool) (bool, error) {
	repo := s.goalRepo()
	if repo == nil {
		return false, nil
	}
	goalID := s.goalSessionIndex(ctx, ownerID)[sessionID]
	if goalID == "" {
		return false, nil
	}
	doc, found, err := repo.GetGoal(ctx, ownerID, goalID, 1)
	if err != nil {
		return true, err
	}
	if !found {
		// The goal is gone; the conversation is an ordinary one now.
		return false, nil
	}
	link, _ := doc.Session(sessionID)
	if link.State == goal.SessionNoting {
		return true, nil
	}
	if err := agent.UpdateGoal(ctx, repo, ownerID, goalID, func(d goal.Doc) (goal.Change, error) {
		return goal.SetSessionState(d, sessionID, goal.SessionNoting, 0, time.Now())
	}); err != nil {
		return true, err
	}
	s.goalNoteThen(ownerID, goalID, sessionID, deleteAfter)
	return true, nil
}

// ---------- activity ----------

// annotateGoalActivity names goal runs in projection.activity after their
// goal (design 4.7).
func (s *Server) annotateGoalActivity(ctx context.Context, ownerID string, result any) any {
	repo := s.goalRepo()
	index := s.goalSessionIndex(ctx, ownerID)
	if repo == nil || len(index) == 0 {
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
			if d, found, err := repo.GetGoal(ctx, ownerID, goalID, 30); err == nil && found {
				doc = &d
			}
			docs[goalID] = doc
		}
		if doc == nil {
			continue
		}
		m["goal_id"], m["goal_title"], m["goal_category"] = goalID, doc.Goal.Title, doc.Goal.Category
		runID, _ := m["run_id"].(string)
		trigger := goal.TriggerDiscuss
		for _, r := range doc.Records {
			if runID != "" && r.RunID == runID {
				trigger = r.Trigger
				break
			}
		}
		m["goal_trigger"] = trigger
	}
	return body
}

// ---------- methods ----------

type goalCreateArgs struct {
	Kind     string `json:"kind"`
	Category string `json:"category"`
	Request  string `json:"request"`
	ParentID string `json:"parent_id"`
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

func goalLimit(limit, fallback, max int) int {
	if limit <= 0 {
		return fallback
	}
	if limit > max {
		return max
	}
	return limit
}

func init() {
	transition := func(to string, reminder bool) linkDomainMethod {
		return goalMethod(true, func(ctx context.Context, c goalCall, a goalIDArgs) domainReply {
			doc, err := c.apply(ctx, a.ID, func(d goal.Doc) (goal.Change, error) { return goal.Transition(d, to, time.Now()) })
			if err != nil {
				return goalReply(err)
			}
			if reminder {
				if doc, err = c.s.syncGoalReminder(ctx, c.repo, c.owner, doc); err != nil {
					return goalReply(err)
				}
			}
			return c.goalReply(ctx, doc)
		})
	}
	complete := goalMethod(true, func(ctx context.Context, c goalCall, a goalIDArgs) domainReply {
		// Every goal can end; the closing review writes the digest, then the
		// 已结束 record (design 4.8).
		doc, err := c.apply(ctx, a.ID, func(d goal.Doc) (goal.Change, error) {
			change, err := goal.BeginClose(d, time.Now())
			if err != nil || d.Unreviewed > 0 {
				return change, err
			}
			// Nothing to summarise: finish at once.
			return goal.FinishCloseOn(change, d, true, time.Now()), nil
		})
		if err != nil {
			return goalReply(err)
		}
		if doc.Goal.Flags.Closing {
			if err := c.s.queueGoalReview(ctx, c.repo, c.owner, doc.Goal.ID, goal.ReviewClose); err != nil {
				if doc, err = c.apply(ctx, doc.Goal.ID, func(d goal.Doc) (goal.Change, error) { return goal.FinishClose(d, false, time.Now()), nil }); err != nil {
					return goalReply(err)
				}
			} else if fresh, err := c.get(ctx, doc.Goal.ID); err == nil {
				doc = fresh
			}
		}
		if doc, err = c.s.syncGoalReminder(ctx, c.repo, c.owner, doc); err != nil {
			return goalReply(err)
		}
		return c.goalReply(ctx, doc)
	})
	registerLinkDomain("goals", map[string]linkDomainMethod{
		"goals.list": goalMethod(false, func(ctx context.Context, c goalCall, _ struct{}) domainReply {
			docs, err := c.repo.ListGoals(ctx, c.owner)
			if err != nil {
				return goalReply(err)
			}
			goals := []map[string]any{}
			var revision int64
			for _, d := range docs {
				goals = append(goals, c.s.goalJSON(ctx, d, false))
				revision += d.Goal.Revision
			}
			return reply(http.StatusOK, map[string]any{"goals": goals, "revision": revision})
		}),
		"goals.updates": goalMethod(false, func(ctx context.Context, c goalCall, _ struct{}) domainReply {
			docs, err := c.repo.ListGoals(ctx, c.owner)
			if err != nil {
				return goalReply(err)
			}
			goals := []map[string]any{}
			for _, d := range docs {
				g := d.Goal
				if g.UnreadRecordID != "" || g.UnreadDigestID != "" || d.NeedsInput() || d.Awaiting() || g.Flags.QuotaExhausted {
					goals = append(goals, c.s.goalJSON(ctx, d, false))
				}
			}
			return reply(http.StatusOK, map[string]any{"goals": goals})
		}),
		"goals.get": goalMethod(false, func(ctx context.Context, c goalCall, a goalIDArgs) domainReply {
			doc, err := c.get(ctx, a.ID)
			if err != nil {
				return goalReply(err)
			}
			return c.goalReply(ctx, doc)
		}),
		"goals.records": goalMethod(false, func(ctx context.Context, c goalCall, a goalRecordArgs) domainReply {
			doc, err := c.get(ctx, a.ID)
			if err != nil {
				return goalReply(err)
			}
			// Newest first, before_seq is the cursor (design 5.7).
			limit := goalLimit(a.Limit, 20, 50)
			records, err := c.repo.ListGoalRecords(ctx, c.owner, doc.Goal.ID, a.BeforeSeq, limit+1)
			if err != nil {
				return goalReply(err)
			}
			var next int64
			if len(records) > limit {
				records = records[:limit]
				next = records[limit-1].Seq
			}
			deleted := map[string]bool{}
			for _, l := range doc.Sessions {
				if l.State == goal.SessionDeleted {
					deleted[l.SessionID] = true
				}
			}
			out := []map[string]any{}
			for _, r := range records {
				out = append(out, goalRecordJSON(r, doc.Objects, deleted))
			}
			body := map[string]any{"records": out}
			if next > 0 {
				body["next_before_seq"] = next
			}
			return reply(http.StatusOK, body)
		}),
		"goals.digests": goalMethod(false, func(ctx context.Context, c goalCall, a goalDigestArgs) domainReply {
			doc, err := c.get(ctx, a.ID)
			if err != nil {
				return goalReply(err)
			}
			// Newest first; before is the to_seq of the last digest seen.
			limit := goalLimit(a.Limit, 10, 50)
			digests, err := c.repo.ListGoalDigests(ctx, c.owner, doc.Goal.ID, a.Before, limit+1)
			if err != nil {
				return goalReply(err)
			}
			var next int64
			if len(digests) > limit {
				digests = digests[:limit]
				next = digests[limit-1].ToSeq
			}
			out := []map[string]any{}
			for _, d := range digests {
				out = append(out, goalDigestJSON(d))
			}
			body := map[string]any{"digests": out}
			if next > 0 {
				body["next_before"] = next
			}
			return reply(http.StatusOK, body)
		}),
		"goals.answer": goalMethod(true, func(ctx context.Context, c goalCall, a goalAnswerArgs) domainReply {
			doc, err := c.get(ctx, a.ID)
			if err != nil {
				return goalReply(err)
			}
			q, ok := doc.Question(strings.TrimSpace(a.QuestionID))
			if !ok {
				return goalReply(goal.ErrNotFound)
			}
			if q.State != goal.QuestionOpen {
				return goalReply(goal.ErrStateConflict)
			}
			answer := strings.TrimSpace(a.Text)
			if answer == "" {
				answer = strings.TrimSpace(a.Option)
			}
			if answer == "" || len([]rune(answer)) > 500 {
				return goalReply(goal.ErrInvalid)
			}
			if q.Proposal != nil {
				// A proposal is answered without the model (design 4.13).
				if _, err := agent.AnswerGoalProposal(ctx, c.repo, c.s.goalReviewQueue(c.repo), c.owner, doc.Goal.ID, q.ID, answer, ""); err != nil {
					return goalReply(err)
				}
				if doc, err = c.get(ctx, doc.Goal.ID); err != nil {
					return goalReply(err)
				}
				if doc, err = c.s.syncGoalReminder(ctx, c.repo, c.owner, doc); err != nil {
					return goalReply(err)
				}
				return c.goalReply(ctx, doc)
			}
			action := agent.GoalAction{Operation: goal.OperationAnswer, Trigger: goal.TriggerAnswer, QuestionID: q.ID, Answer: answer}
			result, sessionID, err := c.s.goalActionRun(ctx, c.req.Principal, c.repo, doc, action, answer)
			if err != nil {
				return goalReply(err)
			}
			return reply(http.StatusOK, map[string]any{"run_id": result.RunID, "session_id": sessionID})
		}),
		"goals.dismiss": goalMethod(true, func(ctx context.Context, c goalCall, a goalAnswerArgs) domainReply {
			doc, err := c.apply(ctx, a.ID, func(d goal.Doc) (goal.Change, error) {
				return goal.Dismiss(d, strings.TrimSpace(a.QuestionID), time.Now())
			})
			if err != nil {
				return goalReply(err)
			}
			return c.goalReply(ctx, doc)
		}),
		"goals.review": goalMethod(true, func(ctx context.Context, c goalCall, a goalIDArgs) domainReply {
			doc, err := c.get(ctx, a.ID)
			if err != nil {
				return goalReply(err)
			}
			if doc.Goal.State == goal.StateSettingUp {
				return goalReply(goal.ErrStateConflict)
			}
			if err := c.s.queueGoalReview(ctx, c.repo, c.owner, doc.Goal.ID, goal.ReviewManual); err != nil {
				return goalReply(err)
			}
			return reply(http.StatusOK, map[string]any{"queued": true})
		}),
		"goals.export": goalMethod(false, func(ctx context.Context, c goalCall, a goalIDArgs) domainReply {
			doc, err := c.get(ctx, a.ID)
			if err != nil {
				return goalReply(err)
			}
			records, err := c.repo.ListGoalRecords(ctx, c.owner, doc.Goal.ID, 0, 1000)
			if err != nil {
				return goalReply(err)
			}
			return reply(http.StatusOK, map[string]any{"markdown": goal.ExportMarkdown(doc, records, goalLocation(doc.Goal))})
		}),
		"goals.templates": goalMethod(false, func(ctx context.Context, c goalCall, a struct {
			Category string `json:"category"`
			Language string `json:"language"`
		}) domainReply {
			language := a.Language
			if language == "" {
				language = "zh"
			}
			return reply(http.StatusOK, map[string]any{"templates": goal.Templates(a.Category, language)})
		}),
		"goals.metrics": goalMethod(false, func(ctx context.Context, c goalCall, a goalRecordArgs) domainReply {
			doc, err := c.get(ctx, a.ID)
			if err != nil {
				return goalReply(err)
			}
			records, err := c.repo.ListGoalRecords(ctx, c.owner, doc.Goal.ID, 0, goalLimit(a.Limit, 30, 365))
			if err != nil {
				return goalReply(err)
			}
			return reply(http.StatusOK, map[string]any{"series": goal.MetricSeries(records)})
		}),
		"goals.create": goalMethod(true, func(ctx context.Context, c goalCall, a goalCreateArgs) domainReply {
			if a.ParentID != "" {
				if _, err := c.get(ctx, a.ParentID); err != nil {
					return goalReply(err)
				}
			}
			workspace := c.s.goalWorkspace(ctx, c.owner)
			g, err := goal.NewGoal(goal.NewGoalInput{OwnerID: c.owner, Workspace: workspace, DeviceID: c.req.Principal.DeviceID, Category: a.Category, Request: a.Request, ParentID: a.ParentID}, time.Now())
			if err != nil {
				return goalReply(err)
			}
			doc, err := c.repo.ApplyGoalChange(ctx, c.owner, goal.Change{Create: true, Goal: g})
			if err != nil {
				return goalReply(err)
			}
			// Setup starts at once: the owner's request is the first message
			// of the goal conversation (design 4.2).
			result, sessionID, err := c.s.goalTriggerRun(ctx, c.req.Principal, c.repo, doc, goal.OperationCreate, goal.TriggerSetup, a.Request)
			if err != nil {
				return goalReply(err)
			}
			if fresh, found, err := c.repo.GetGoal(ctx, c.owner, doc.Goal.ID, 10); err == nil && found {
				doc = fresh
			}
			return reply(http.StatusOK, map[string]any{"goal": c.s.goalJSON(ctx, doc, true), "session_id": sessionID, "run_id": result.RunID})
		}),
		"goals.confirm": goalMethod(true, func(ctx context.Context, c goalCall, a goalIDArgs) domainReply {
			doc, err := c.get(ctx, a.ID)
			if err != nil {
				return goalReply(err)
			}
			if doc.Goal.State != goal.StateSettingUp {
				return goalReply(goal.ErrStateConflict)
			}
			sessionID, doc, err := c.s.goalSession(ctx, c.repo, c.owner, c.req.Principal.DeviceID, doc, false)
			if err != nil {
				return goalReply(err)
			}
			if doc, err = c.apply(ctx, doc.Goal.ID, func(d goal.Doc) (goal.Change, error) { return goal.Transition(d, goal.StateActive, time.Now()) }); err != nil {
				return goalReply(err)
			}
			if doc, err = c.s.syncGoalReminder(ctx, c.repo, c.owner, doc); err != nil {
				return goalReply(err)
			}
			// The first check runs now (design 4.2).
			result, _, err := c.s.goalTriggerRun(ctx, c.req.Principal, c.repo, doc, goal.OperationUpdate, goal.TriggerSetup, "")
			if err != nil && !errors.Is(err, goal.ErrRunning) {
				return goalReply(err)
			}
			return reply(http.StatusOK, map[string]any{"goal": c.s.goalJSON(ctx, doc, true), "session_id": sessionID, "run_id": result.RunID})
		}),
		"goals.patch": goalMethod(true, func(ctx context.Context, c goalCall, a goalPatchArgs) domainReply {
			doc, err := c.apply(ctx, a.ID, func(d goal.Doc) (goal.Change, error) { return goal.Patch(d, a.PatchInput, "", time.Now()) })
			if err != nil {
				return goalReply(err)
			}
			// goals.patch writes directly with an adjusted record (design 4.12).
			if a.DailyTime != nil || a.Cadence != nil {
				if doc, err = c.s.syncGoalReminder(ctx, c.repo, c.owner, doc); err != nil {
					return goalReply(err)
				}
			}
			return c.goalReply(ctx, doc)
		}),
		"goals.notes.put": goalMethod(true, func(ctx context.Context, c goalCall, a goalNoteArgs) domainReply {
			var note goal.Note
			doc, err := c.apply(ctx, a.ID, func(d goal.Doc) (goal.Change, error) {
				change, n, err := goal.PutNote(d, a.NoteID, a.Text, a.Kind, time.Now())
				note = n
				return change, err
			})
			if err != nil {
				return goalReply(err)
			}
			return reply(http.StatusOK, map[string]any{"goal": c.s.goalJSON(ctx, doc, true), "note": goalNoteJSON(note)})
		}),
		"goals.notes.delete": goalMethod(true, func(ctx context.Context, c goalCall, a goalNoteArgs) domainReply {
			doc, err := c.apply(ctx, a.ID, func(d goal.Doc) (goal.Change, error) { return goal.DeleteNote(d, a.NoteID, time.Now()) })
			if err != nil {
				return goalReply(err)
			}
			return c.goalReply(ctx, doc)
		}),
		"goals.records.delete": goalMethod(true, func(ctx context.Context, c goalCall, a goalRecordArgs) domainReply {
			records, err := c.repo.ListGoalRecords(ctx, c.owner, strings.TrimSpace(a.ID), 0, 1000)
			if err != nil {
				return goalReply(err)
			}
			exists := false
			for _, r := range records {
				exists = exists || r.ID == a.RecordID
			}
			doc, err := c.apply(ctx, a.ID, func(d goal.Doc) (goal.Change, error) { return goal.DeleteRecord(d, a.RecordID, exists, time.Now()) })
			if err != nil {
				return goalReply(err)
			}
			return c.goalReply(ctx, doc)
		}),
		"goals.discuss": goalMethod(true, func(ctx context.Context, c goalCall, a goalDiscussArgs) domainReply {
			doc, err := c.get(ctx, a.ID)
			if err != nil {
				return goalReply(err)
			}
			if strings.TrimSpace(a.Content) == "" || strings.TrimSpace(a.ClientMessageID) == "" {
				return goalReply(goal.ErrInvalid)
			}
			sessionID, doc, err := c.s.goalSession(ctx, c.repo, c.owner, c.req.Principal.DeviceID, doc, false)
			if err != nil {
				return goalReply(err)
			}
			operation := goal.OperationDiscuss
			if doc.Goal.State == goal.StateSettingUp {
				operation = goal.OperationCreate
			}
			result, err := c.s.goalRunMessage(ctx, c.req.Principal, sessionID, a.ClientMessageID, a.Content, agent.GoalAction{GoalID: doc.Goal.ID, Operation: operation, Trigger: goal.TriggerDiscuss})
			if err != nil {
				return goalReply(err)
			}
			return reply(http.StatusOK, map[string]any{"session_id": sessionID, "run_id": result.RunID})
		}),
		"goals.session": goalMethod(true, func(ctx context.Context, c goalCall, a goalSessionArgs) domainReply {
			doc, err := c.get(ctx, a.ID)
			if err != nil {
				return goalReply(err)
			}
			previous := doc.Goal.CurrentSessionID
			if a.Fresh && c.s.goalRunning(doc) {
				return goalReply(goal.ErrRunning)
			}
			sessionID, _, err := c.s.goalSession(ctx, c.repo, c.owner, c.req.Principal.DeviceID, doc, a.Fresh)
			if err != nil {
				return goalReply(err)
			}
			if a.Fresh && previous != "" && previous != sessionID {
				// The old conversation's points are kept in the notes.
				_, _ = c.s.goalSessionLeaving(ctx, c.owner, previous, false)
			}
			return reply(http.StatusOK, map[string]any{"session_id": sessionID})
		}),
		"goals.run_now": goalMethod(true, func(ctx context.Context, c goalCall, a goalIDArgs) domainReply {
			doc, err := c.get(ctx, a.ID)
			if err != nil {
				return goalReply(err)
			}
			if doc.Goal.State != goal.StateActive {
				return goalReply(goal.ErrStateConflict)
			}
			result, sessionID, err := c.s.goalTriggerRun(ctx, c.req.Principal, c.repo, doc, goal.OperationUpdate, goal.TriggerManual, "")
			if err != nil {
				return goalReply(err)
			}
			return reply(http.StatusOK, map[string]any{"run_id": result.RunID, "session_id": sessionID})
		}),
		"goals.pause":    transition(goal.StatePaused, true),
		"goals.resume":   transition(goal.StateActive, true),
		"goals.complete": complete,
		"goals.reopen":   transition(goal.StateActive, true),
		"goals.read": goalMethod(true, func(ctx context.Context, c goalCall, a goalRecordArgs) domainReply {
			doc, err := c.apply(ctx, a.ID, func(d goal.Doc) (goal.Change, error) {
				change, _ := goal.MarkRead(d, a.RecordID, time.Now())
				return change, nil
			})
			if err != nil {
				return goalReply(err)
			}
			return c.goalReply(ctx, doc)
		}),
		"goals.delete": goalMethod(true, func(ctx context.Context, c goalCall, a goalDeleteArgs) domainReply {
			doc, err := c.get(ctx, a.ID)
			if err != nil {
				return goalReply(err)
			}
			if c.s.goalRunning(doc) {
				return goalReply(goal.ErrRunning)
			}
			sessions := doc.Sessions
			if doc, err = c.apply(ctx, doc.Goal.ID, func(d goal.Doc) (goal.Change, error) { return goal.Delete(d, a.DeleteSessions, time.Now()) }); err != nil {
				return goalReply(err)
			}
			if doc.Goal.ReminderID != "" {
				registry := messagecontrol.NewScheduleRegistry(c.s.store)
				if existing, ok, err := registry.Get(ctx, app.ScheduleID(doc.Goal.ReminderID)); err == nil && ok && existing.Status == "pending" {
					_, _ = registry.CancelPending(ctx, existing.ID, c.owner, c.owner, existing.UpdatedAt)
				}
			}
			if a.DeleteSessions {
				for _, l := range sessions {
					if l.State != goal.SessionDeleted {
						_ = c.s.deleteConversation(ctx, l.SessionID)
					}
				}
			}
			return reply(http.StatusOK, map[string]any{"id": doc.Goal.ID, "deleted": true})
		}),
	})
}

// goalCards are the goal cards of one goal conversation.
func (s *Server) goalCards(ctx context.Context, ownerID, goalID, sessionID string) goal.SessionLink {
	repo := s.goalRepo()
	if repo == nil || goalID == "" {
		return goal.SessionLink{}
	}
	doc, found, err := repo.GetGoal(ctx, ownerID, goalID, 1)
	if err != nil || !found {
		return goal.SessionLink{}
	}
	link, _ := doc.Session(sessionID)
	return link
}

// GoalAgentBackend is the goal workflow's backend (agent.GoalBackend): the
// goal store, Info search, and creating a goal from the main chat, which
// needs the Server bound once it exists.
type GoalAgentBackend struct {
	store.GoalRepository
	search func(context.Context, string) (websearch.Result, error)
	server atomic.Pointer[Server]
}

// NewGoalAgentBackend returns the goal workflow backend over repo and an
// Info search function.
func NewGoalAgentBackend(repo store.GoalRepository, search func(context.Context, string) (websearch.Result, error)) *GoalAgentBackend {
	return &GoalAgentBackend{GoalRepository: repo, search: search}
}

// Bind gives the backend the Server that runs goal conversations.
func (b *GoalAgentBackend) Bind(s *Server) { b.server.Store(s) }

func (b *GoalAgentBackend) SearchInfo(ctx context.Context, query string) (websearch.Result, error) {
	if b.search == nil {
		return websearch.Result{}, errors.New("Info search is not configured")
	}
	return b.search(ctx, query)
}

// QueueGoalReview queues one hidden review run of the goal.
func (b *GoalAgentBackend) QueueGoalReview(ctx context.Context, ownerID, goalID, trigger string) error {
	s := b.server.Load()
	if s == nil {
		return errors.New("goals are not ready")
	}
	return s.queueGoalReview(ctx, b, ownerID, goalID, trigger)
}

func (b *GoalAgentBackend) CreateGoalFromChat(ctx context.Context, ownerID, sessionID, category, request string) (goal.Doc, error) {
	s := b.server.Load()
	if s == nil {
		return goal.Doc{}, errors.New("goals are not ready")
	}
	deviceID := ""
	if header, found, err := s.store.SessionHeader(ctx, sessionID); err == nil && found {
		deviceID = header.OriginDeviceID
	}
	workspace := s.goalWorkspace(ctx, ownerID)
	g, err := goal.NewGoal(goal.NewGoalInput{OwnerID: ownerID, Workspace: workspace, DeviceID: deviceID, Category: category, Request: request}, time.Now())
	if err != nil {
		return goal.Doc{}, err
	}
	doc, err := b.ApplyGoalChange(ctx, ownerID, goal.Change{Create: true, Goal: g})
	if err != nil {
		return goal.Doc{}, err
	}
	principal := link.Principal{Principal: contract.Principal{OwnerID: ownerID, DeviceID: deviceID, Class: contract.ClassPhone}}
	if _, _, err := s.goalTriggerRun(context.WithoutCancel(ctx), principal, b, doc, goal.OperationCreate, goal.TriggerSetup, request); err != nil {
		return doc, nil
	}
	if fresh, found, err := b.GetGoal(ctx, ownerID, doc.Goal.ID, 1); err == nil && found {
		doc = fresh
	}
	return doc, nil
}
