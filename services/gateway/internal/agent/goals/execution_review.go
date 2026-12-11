package goals

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/goal"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/modelcapacity"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/modelrouter"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
)

// Migrate splits a version 3 goal into the new requirements at its first
// run (design 5.8): the model part, with the rule part as fallback.
func (e *Execution) Migrate(ctx context.Context) {
	g := e.doc.Goal
	rules := []string{}
	for _, r := range g.FocusRules {
		rules = append(rules, r.Text)
	}
	notes := []string{}
	for _, n := range e.doc.LiveNotes() {
		notes = append(notes, n.Text)
	}
	raw, _ := json.Marshal(map[string]any{"request": "GOAL_MIGRATE_REQUEST", "language": g.Language,
		"goal": map[string]any{"title": g.Title, "kind": g.Kind, "category": g.Category, "brief": g.Brief, "focus_rules": rules, "daily_time": g.DailyTime, "status": g.Status, "notes": notes}})
	bounded, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	op := e.op
	e.op = operationMigrate
	out, err := e.callModelWith(bounded, goalMigrateSystem, operationMigrate, raw)
	update := goal.Update{}
	if err == nil {
		update = e.sanitize(out)
	}
	e.op = op
	fallback := goal.MigrationFallback(e.doc)
	if len(update.WatchItems) == 0 {
		update.WatchItems = fallback.WatchItems
	}
	if update.Requirements == nil {
		update.Requirements = fallback.Requirements
	} else {
		if update.Requirements.ReportStyle == nil {
			update.Requirements.ReportStyle = fallback.Requirements.ReportStyle
		}
		if update.Requirements.Boundaries == nil || len(*update.Requirements.Boundaries) == 0 {
			update.Requirements.Boundaries = fallback.Requirements.Boundaries
		}
	}
	source := "model"
	if err != nil {
		source = "rules"
	}
	if werr := e.applyGoalChange(ctx, e.in.OwnerID, g.ID, func(doc goal.Doc) (goal.Change, error) {
		if doc.Goal.Flags.V4Migrated {
			return goal.Base(doc, time.Now()), nil
		}
		change, err := goal.Migrate(doc, update, time.Now())
		if err != nil && source == "model" {
			source = "rules"
			return goal.Migrate(doc, goal.MigrationFallback(doc), time.Now())
		}
		return change, err
	}); werr != nil {
		slog.Warn("goal migration failed", "goal_id", g.ID, "error", werr)
		return
	}
	e.rt.Audit(ctx, app.AuditEvent{SessionID: e.in.Run.SessionID, RunID: e.in.Run.ID, Actor: "goal_workflow", Type: "goal.migrated", Summary: source, Fields: map[string]any{"goal_id": g.ID}})
	e.Reload(ctx)
}

// Review writes a digest of the records since the latest one (design 4.11,
// 5.6). kind is auto, manual or close; a closing review then writes the
// 已结束 record whether or not the digest could be written.
func (e *Execution) Review(ctx context.Context, kind string) (string, string) {
	zh := e.zh()
	finish := func(reviewed bool) {
		if kind != goal.ReviewClose {
			return
		}
		_ = e.applyGoalChange(context.WithoutCancel(ctx), e.in.OwnerID, e.doc.Goal.ID, func(doc goal.Doc) (goal.Change, error) {
			return goal.FinishClose(doc, reviewed, time.Now()), nil
		})
	}
	clearQueued := func() {
		_ = e.applyGoalChange(context.WithoutCancel(ctx), e.in.OwnerID, e.doc.Goal.ID, func(doc goal.Doc) (goal.Change, error) {
			change := goal.Base(doc, time.Now())
			change.Goal.Flags.ReviewQueued = false
			return change, nil
		})
	}
	records, err := e.goals.ListGoalRecords(ctx, e.in.OwnerID, e.doc.Goal.ID, 0, 50)
	if err != nil {
		clearQueued()
		finish(false)
		return PickText(zh, "阶段总结暂时没能生成。", "The summary could not be written."), "failed"
	}
	since := []map[string]any{}
	for i := len(records) - 1; i >= 0; i-- {
		rec := records[i]
		if rec.Seq <= e.doc.Goal.LastReviewSeq || rec.Outcome == goal.OutcomeDigest {
			continue
		}
		since = append(since, map[string]any{"at": rec.StartedAt.Format(time.RFC3339), "trigger": rec.Trigger, "outcome": rec.Outcome, "headline": rec.Headline, "summary": rec.Summary, "metrics": rec.Metrics})
	}
	if len(since) == 0 {
		clearQueued()
		finish(true)
		return PickText(zh, "上次总结之后还没有新的记录。", "No new records since the last summary."), "completed"
	}
	doc := goalDocForModel(e.doc, time.Now())
	delete(doc, "records_since_digest")
	language := e.doc.Goal.Language
	if language == "" {
		language = "zh"
	}
	raw, _ := json.Marshal(map[string]any{"request": "GOAL_WORKFLOW_REQUEST", "operation": goal.OperationReview, "review": kind, "now": e.today(), "language": language,
		"goal": doc, "records": since})
	out, err := e.callModel(ctx, raw)
	if err != nil {
		clearQueued()
		finish(false)
		if ctx.Err() != nil {
			return "", "failed"
		}
		return PickText(zh, "模型暂时不可用", "The model is temporarily unavailable"), "failed"
	}
	update := e.sanitize(out)
	if update.Digest == nil {
		clearQueued()
		finish(false)
		return PickText(zh, "阶段总结暂时没能生成。", "The summary could not be written."), "failed"
	}
	uc := e.uc()
	var written *goal.Record
	err = e.applyGoalChange(ctx, e.in.OwnerID, e.doc.Goal.ID, func(doc goal.Doc) (goal.Change, error) {
		change, record, err := goal.ApplyUpdate(doc, uc, update, time.Now())
		if err != nil {
			return change, err
		}
		change.Goal.Flags.ReviewQueued = false
		written = record
		return change, nil
	})
	if err != nil {
		clearQueued()
		finish(false)
		return PickText(zh, "阶段总结暂时没能保存。", "The summary could not be saved."), "failed"
	}
	e.wrote = true
	finish(true)
	reply := strings.TrimSpace(out.Reply)
	if reply == "" && written != nil {
		reply = written.Body
	}
	return reply, "completed"
}

// MaybeQueueReview queues an automatic review once the thresholds are met
// (design 4.11); a review never queues another.
func (e *Execution) MaybeQueueReview(ctx context.Context) {
	if !e.wrote || e.op == goal.OperationReview || e.op == goal.OperationCreate {
		return
	}
	doc, found, err := e.goals.GetGoal(ctx, e.in.OwnerID, e.doc.Goal.ID, 1)
	if err != nil || !found || doc.Goal.State == goal.StateSettingUp || !goal.ReviewDue(doc, time.Now()) {
		return
	}
	if err := e.goals.QueueGoalReview(ctx, e.in.OwnerID, doc.Goal.ID, goal.ReviewAuto); err != nil {
		slog.Warn("goal review not queued", "goal_id", doc.Goal.ID, "error", err)
	}
}

const goalNoteSystem = `You keep the notes of one of the owner's long-running goals. Read the goal conversation and the existing notes, and return JSON in the schema with notes.add listing only facts, preferences or decisions from this conversation that are worth remembering long-term for this goal and are not in the notes yet (short, self-contained sentences in the goal's language, each with its kind: fact, preference, decision, or unverified for claims nobody checked). Use empty lists when there is nothing new. reply is a one-line summary.`

// RunNote takes the points of a goal conversation into the goal's notes
// (design 5.5). It skips the model when nothing was said since the last
// note taking and never searches.
func RunNote(ctx context.Context, rt workflowprofile.StageRuntime, backend Backend, ownerID, goalID, sessionID string) error {
	doc, found, err := backend.GetGoal(ctx, ownerID, goalID, 1)
	if err != nil {
		return err
	}
	if !found {
		return goal.ErrNotFound
	}
	link, _ := doc.Session(sessionID)
	messages, err := rt.Store().ListMessages(ctx, sessionID)
	if err != nil {
		return err
	}
	var last int64
	fresh := []app.Message{}
	for i, m := range messages {
		seq := m.Seq
		if seq == 0 {
			seq = int64(i + 1)
		}
		if seq > last {
			last = seq
		}
		if seq > link.NotedSeq {
			fresh = append(fresh, m)
		}
	}
	if len(fresh) == 0 {
		return nil
	}
	notes := []map[string]string{}
	for _, n := range doc.LiveNotes() {
		notes = append(notes, map[string]string{"kind": n.Kind, "text": n.Text})
	}
	raw, _ := json.Marshal(map[string]any{"request": "GOAL_WORKFLOW_REQUEST", "operation": goal.OperationNote, "language": doc.Goal.Language,
		"goal": map[string]any{"title": doc.Goal.Title, "brief": doc.Goal.Brief, "notes": notes}, "conversation": recentTurns(fresh, 40, 2000)})
	options := modelrouter.ChatOptions{StrictJSONSchema: &modelrouter.StrictJSONSchema{Name: "goal_doc_update", Schema: goalOutputSchemaFor(goal.OperationNote)}}
	started := time.Now().UTC()
	response, err := rt.ChatWithProfileOptions(ctx, modelcapacity.OperationWorkflowStep, "fast", goalNoteSystem, string(raw), options)
	if _, saveErr := rt.Store().SaveModelCall(context.WithoutCancel(ctx), modelCallFromChat(sessionID, "", "goal_note", response, err, started, time.Now().UTC())); saveErr != nil {
		slog.Warn("goal model call unavailable", "code", store.StoreErrorCodeOf(saveErr))
	}
	if err != nil {
		return err
	}
	var out goalModelOutput
	if err := json.Unmarshal([]byte(response.Content), &out); err != nil {
		return err
	}
	update := goal.Update{Notes: goal.NotesPatch{Add: noteDrafts(out.Notes.Add)}}
	return UpdateGoal(ctx, backend, ownerID, goalID, func(doc goal.Doc) (goal.Change, error) {
		change, _, err := goal.ApplyUpdate(doc, goal.UpdateContext{Operation: goal.OperationNote, Trigger: goal.TriggerDiscuss, SessionID: sessionID}, update, time.Now())
		if err != nil {
			return goal.Change{}, err
		}
		if link, ok := doc.Session(sessionID); ok && last > link.NotedSeq {
			link.NotedSeq = last
			change.PutSessions = append(change.PutSessions, link)
		}
		return change, nil
	})
}
