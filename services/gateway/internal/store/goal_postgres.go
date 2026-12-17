package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/goal"
	"github.com/jackc/pgx/v5"
)

const goalColumns = `id,owner_id,workspace,created_device_id,device_id,kind,category,title,brief,state,daily_time,timezone,language,reminder_id,focus_rules,status,flags,current_session_id,unread_record_id,parent_id,revision,created_at,updated_at,completed_at,deleted_at,done_criteria,boundaries,cadence,report_style,plan,unread_digest_id,last_review_seq`
const goalRecordColumns = `id,goal_id,seq,trigger,outcome,headline,summary,body,metrics,object_ids,session_id,run_id,error,started_at,finished_at,provenance,completed_at`
const goalWatchItemColumns = `id,goal_id,position,name,need,source,source_id,freshness,value,value_at,provenance,target,focus_rule,removed_at,source_spec`
const goalQuestionColumns = `id,goal_id,kind,text,options,item_id,record_id,origin,proposal,state,answer,created_at,closed_at`
const goalDigestColumns = `id,goal_id,record_id,from_seq,to_seq,period_from,period_to,summary,progress,patterns,body,created_at`

func scanGoal(row onboardingPostgresRow) (goal.Goal, error) {
	var g goal.Goal
	var rules, status, flags, boundaries, cadence, plan []byte
	err := row.Scan(&g.ID, &g.OwnerID, &g.Workspace, &g.CreatedDeviceID, &g.DeviceID, &g.Kind, &g.Category, &g.Title, &g.Brief, &g.State, &g.DailyTime,
		&g.Timezone, &g.Language, &g.ReminderID, &rules, &status, &flags, &g.CurrentSessionID, &g.UnreadRecordID, &g.ParentID, &g.Revision,
		&g.CreatedAt, &g.UpdatedAt, &g.CompletedAt, &g.DeletedAt, &g.DoneCriteria, &boundaries, &cadence, &g.ReportStyle, &plan, &g.UnreadDigestID, &g.LastReviewSeq)
	if err != nil {
		return g, err
	}
	if err := errors.Join(json.Unmarshal(rules, &g.FocusRules), json.Unmarshal(status, &g.Status), json.Unmarshal(flags, &g.Flags),
		json.Unmarshal(boundaries, &g.Boundaries), json.Unmarshal(cadence, &g.Cadence), json.Unmarshal(plan, &g.Plan)); err != nil {
		return g, fmt.Errorf("decode goal: %w", err)
	}
	goalRules(&g)
	return g, nil
}

func scanGoalRecord(row onboardingPostgresRow) (goal.Record, error) {
	var r goal.Record
	var metrics, objects, provenance []byte
	if err := row.Scan(&r.ID, &r.GoalID, &r.Seq, &r.Trigger, &r.Outcome, &r.Headline, &r.Summary, &r.Body, &metrics, &objects, &r.SessionID, &r.RunID, &r.Error, &r.StartedAt, &r.FinishedAt, &provenance, &r.CompletedAt); err != nil {
		return r, err
	}
	if err := errors.Join(json.Unmarshal(metrics, &r.Metrics), json.Unmarshal(objects, &r.ObjectIDs), json.Unmarshal(provenance, &r.Provenance)); err != nil {
		return r, fmt.Errorf("decode goal record: %w", err)
	}
	return r, nil
}

func scanGoalWatchItem(row onboardingPostgresRow) (goal.WatchItem, error) {
	var w goal.WatchItem
	var value, provenance, target, spec []byte
	if err := row.Scan(&w.ID, &w.GoalID, &w.Position, &w.Name, &w.Need, &w.Source, &w.SourceID, &w.Freshness, &value, &w.ValueAt, &provenance, &target, &w.FocusRule, &w.RemovedAt, &spec); err != nil {
		return w, err
	}
	if len(spec) > 0 && string(spec) != "null" {
		var s goal.SourceSpec
		if err := json.Unmarshal(spec, &s); err != nil {
			return w, fmt.Errorf("decode goal watch item source spec: %w", err)
		}
		w.SourceSpec = &s
	}
	if err := errors.Join(json.Unmarshal(value, &w.Value), json.Unmarshal(provenance, &w.Provenance)); err != nil {
		return w, fmt.Errorf("decode goal watch item: %w", err)
	}
	if len(target) > 0 && string(target) != "null" {
		var t goal.Target
		if err := json.Unmarshal(target, &t); err != nil {
			return w, fmt.Errorf("decode goal watch item target: %w", err)
		}
		w.Target = &t
	}
	return w, nil
}

func scanGoalQuestion(row onboardingPostgresRow) (goal.Question, error) {
	var q goal.Question
	var options, proposal []byte
	if err := row.Scan(&q.ID, &q.GoalID, &q.Kind, &q.Text, &options, &q.ItemID, &q.RecordID, &q.Origin, &proposal, &q.State, &q.Answer, &q.CreatedAt, &q.ClosedAt); err != nil {
		return q, err
	}
	if err := json.Unmarshal(options, &q.Options); err != nil {
		return q, fmt.Errorf("decode goal question: %w", err)
	}
	if len(proposal) > 0 && string(proposal) != "null" {
		var p goal.Proposal
		if err := json.Unmarshal(proposal, &p); err != nil {
			return q, fmt.Errorf("decode goal proposal: %w", err)
		}
		q.Proposal = &p
	}
	return q, nil
}

func scanGoalDigest(row onboardingPostgresRow) (goal.Digest, error) {
	var d goal.Digest
	var patterns []byte
	if err := row.Scan(&d.ID, &d.GoalID, &d.RecordID, &d.FromSeq, &d.ToSeq, &d.PeriodFrom, &d.PeriodTo, &d.Summary, &d.Progress, &patterns, &d.Body, &d.CreatedAt); err != nil {
		return d, err
	}
	if err := json.Unmarshal(patterns, &d.Patterns); err != nil {
		return d, fmt.Errorf("decode goal digest: %w", err)
	}
	return d, nil
}

func queryGoalRows[T any](ctx context.Context, tx onboardingPostgresTx, scan func(onboardingPostgresRow) (T, error), sql string, args ...any) ([]T, error) {
	rows, err := tx.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []T{}
	for rows.Next() {
		v, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func scanGoalNote(row onboardingPostgresRow) (goal.Note, error) {
	var n goal.Note
	err := row.Scan(&n.ID, &n.GoalID, &n.Text, &n.Source, &n.Kind, &n.SupersededBy, &n.SessionID, &n.CreatedAt, &n.UpdatedAt, &n.DeletedAt)
	return n, err
}

func scanGoalObject(row onboardingPostgresRow) (goal.Object, error) {
	var o goal.Object
	err := row.Scan(&o.ID, &o.GoalID, &o.Title, &o.Kind, &o.Path, &o.SourceObjectID, &o.CreatedAt, &o.UpdatedAt)
	return o, err
}

func scanGoalSession(row onboardingPostgresRow) (goal.SessionLink, error) {
	var s goal.SessionLink
	var cards []byte
	if err := row.Scan(&s.GoalID, &s.SessionID, &s.State, &s.NotedSeq, &cards, &s.CreatedAt, &s.UpdatedAt); err != nil {
		return s, err
	}
	if err := json.Unmarshal(cards, &s.Cards); err != nil {
		return s, fmt.Errorf("decode goal cards: %w", err)
	}
	return s, nil
}

const goalSessionColumns = `goal_id,session_id,state,noted_seq,cards,created_at,updated_at`

// loadGoalDoc reads one goal and its parts inside tx.
func loadGoalDoc(ctx context.Context, tx onboardingPostgresTx, owner, id string, limit int, lock bool) (goal.Doc, bool, error) {
	suffix := ""
	if lock {
		suffix = " FOR UPDATE"
	}
	g, err := scanGoal(tx.QueryRow(ctx, `SELECT `+goalColumns+` FROM goals WHERE id=$1 AND owner_id=$2`+suffix, id, owner))
	if errors.Is(err, pgx.ErrNoRows) {
		return goal.Doc{}, false, nil
	}
	if err != nil {
		return goal.Doc{}, false, err
	}
	doc := goal.Doc{Goal: g}
	if doc.Records, err = queryGoalRows(ctx, tx, scanGoalRecord, `SELECT `+goalRecordColumns+` FROM goal_records WHERE goal_id=$1 ORDER BY seq DESC LIMIT $2`, id, limit); err != nil {
		return doc, false, err
	}
	if err = tx.QueryRow(ctx, `SELECT count(*) FROM goal_records WHERE goal_id=$1`, id).Scan(&doc.RecordCount); err != nil {
		return doc, false, err
	}
	if err = tx.QueryRow(ctx, `SELECT count(*) FROM goal_records WHERE goal_id=$1 AND seq>$2 AND outcome<>'digest'`, id, g.LastReviewSeq).Scan(&doc.Unreviewed); err != nil {
		return doc, false, err
	}
	if doc.Notes, err = queryGoalRows(ctx, tx, scanGoalNote, `SELECT id,goal_id,text,source,kind,superseded_by,session_id,created_at,updated_at,deleted_at FROM goal_notes WHERE goal_id=$1 AND deleted_at IS NULL ORDER BY created_at, id`, id); err != nil {
		return doc, false, err
	}
	if doc.WatchItems, err = queryGoalRows(ctx, tx, scanGoalWatchItem, `SELECT `+goalWatchItemColumns+` FROM goal_watch_items WHERE goal_id=$1 AND removed_at IS NULL ORDER BY position, id`, id); err != nil {
		return doc, false, err
	}
	if doc.Questions, err = queryGoalRows(ctx, tx, scanGoalQuestion, `SELECT `+goalQuestionColumns+` FROM goal_questions WHERE goal_id=$1 AND (state='open' OR closed_at > $2) ORDER BY created_at, id`, id, time.Now().Add(-goalQuestionWindow)); err != nil {
		return doc, false, err
	}
	if doc.Digests, err = queryGoalRows(ctx, tx, scanGoalDigest, `SELECT `+goalDigestColumns+` FROM goal_digests WHERE goal_id=$1 ORDER BY to_seq DESC, created_at DESC LIMIT 1`, id); err != nil {
		return doc, false, err
	}
	if doc.Objects, err = queryGoalRows(ctx, tx, scanGoalObject, `SELECT id,goal_id,title,kind,path,source_object_id,created_at,updated_at FROM goal_objects WHERE goal_id=$1 ORDER BY created_at, id`, id); err != nil {
		return doc, false, err
	}
	if doc.Sessions, err = queryGoalRows(ctx, tx, scanGoalSession, `SELECT `+goalSessionColumns+` FROM goal_sessions WHERE goal_id=$1 ORDER BY created_at, session_id`, id); err != nil {
		return doc, false, err
	}
	return doc, true, nil
}

// goalPostgresRead runs read inside one read transaction.
func goalPostgresRead[T any](s *PostgresStore, ctx context.Context, operation StoreOperation, read func(context.Context, onboardingPostgresTx) (T, error)) (T, error) {
	var zero T
	ctx, cancel := operationContext(ctx, operation, s.operationTimeouts)
	defer cancel()
	session, tx, release, err := beginPostgresTransaction(ctx, operation, s.goalPostgres)
	if err != nil {
		return zero, err
	}
	defer releasePostgresSession(session, release)
	out, err := read(ctx, tx)
	if rollbackErr := rollbackPostgresTransaction(ctx, session, tx, release, err); rollbackErr != nil {
		if code := StoreErrorCodeOf(rollbackErr); code != "" {
			return zero, rollbackErr
		}
		return zero, classifyPostgresReadError(operation, ctx, rollbackErr)
	}
	return out, nil
}

func (s *PostgresStore) ListGoals(ctx context.Context, owner string) ([]goal.Doc, error) {
	return goalPostgresRead(s, ctx, OperationGoalList, func(ctx context.Context, tx onboardingPostgresTx) ([]goal.Doc, error) {
		ids, err := queryGoalRows(ctx, tx, func(row onboardingPostgresRow) (string, error) {
			var id string
			return id, row.Scan(&id)
		}, `SELECT id FROM goals WHERE owner_id=$1 AND deleted_at IS NULL AND state<>'deleted' ORDER BY updated_at DESC, id`, owner)
		if err != nil {
			return nil, err
		}
		out := []goal.Doc{}
		for _, id := range ids {
			doc, ok, err := loadGoalDoc(ctx, tx, owner, id, 1, false)
			if err != nil {
				return nil, err
			}
			if ok {
				doc.Notes = []goal.Note{}
				out = append(out, doc)
			}
		}
		return out, nil
	})
}

type goalLookup struct {
	doc   goal.Doc
	found bool
}

func (s *PostgresStore) GetGoal(ctx context.Context, owner, id string, limit int) (goal.Doc, bool, error) {
	if limit <= 0 {
		limit = goalDocRecordLimit
	}
	out, err := goalPostgresRead(s, ctx, OperationGoalGet, func(ctx context.Context, tx onboardingPostgresTx) (goalLookup, error) {
		doc, ok, err := loadGoalDoc(ctx, tx, owner, id, limit, false)
		return goalLookup{doc, ok && doc.Goal.Live()}, err
	})
	return out.doc, out.found, err
}

func goalLive(ctx context.Context, tx onboardingPostgresTx, operation StoreOperation, owner, id string) error {
	var live bool
	err := tx.QueryRow(ctx, `SELECT deleted_at IS NULL AND state<>'deleted' FROM goals WHERE id=$1 AND owner_id=$2`, id, owner).Scan(&live)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !live) {
		return storeError(ctx, operation, StoreErrorNotFound, goal.ErrNotFound)
	}
	return err
}

func (s *PostgresStore) ListGoalRecords(ctx context.Context, owner, id string, beforeSeq int64, limit int) ([]goal.Record, error) {
	if limit <= 0 {
		limit = 1000
	}
	if beforeSeq <= 0 {
		beforeSeq = 1 << 62
	}
	return goalPostgresRead(s, ctx, OperationGoalRecords, func(ctx context.Context, tx onboardingPostgresTx) ([]goal.Record, error) {
		if err := goalLive(ctx, tx, OperationGoalRecords, owner, id); err != nil {
			return nil, err
		}
		return queryGoalRows(ctx, tx, scanGoalRecord, `SELECT `+goalRecordColumns+` FROM goal_records WHERE goal_id=$1 AND seq<$2 ORDER BY seq DESC LIMIT $3`, id, beforeSeq, limit)
	})
}

func (s *PostgresStore) ListGoalDigests(ctx context.Context, owner, id string, beforeSeq int64, limit int) ([]goal.Digest, error) {
	if limit <= 0 {
		limit = 20
	}
	if beforeSeq <= 0 {
		beforeSeq = 1 << 62
	}
	return goalPostgresRead(s, ctx, OperationGoalDigests, func(ctx context.Context, tx onboardingPostgresTx) ([]goal.Digest, error) {
		if err := goalLive(ctx, tx, OperationGoalDigests, owner, id); err != nil {
			return nil, err
		}
		return queryGoalRows(ctx, tx, scanGoalDigest, `SELECT `+goalDigestColumns+` FROM goal_digests WHERE goal_id=$1 AND to_seq<$2 ORDER BY to_seq DESC, created_at DESC LIMIT $3`, id, beforeSeq, limit)
	})
}

func (s *PostgresStore) ListGoalSessions(ctx context.Context, owner string) ([]goal.SessionLink, error) {
	return goalPostgresRead(s, ctx, OperationGoalSessionList, func(ctx context.Context, tx onboardingPostgresTx) ([]goal.SessionLink, error) {
		return queryGoalRows(ctx, tx, scanGoalSession, `SELECT gs.goal_id,gs.session_id,gs.state,gs.noted_seq,gs.cards,gs.created_at,gs.updated_at
			FROM goal_sessions gs JOIN goals g ON g.id=gs.goal_id WHERE g.owner_id=$1`, owner)
	})
}

func (s *PostgresStore) ApplyGoalChange(ctx context.Context, owner string, change goal.Change) (goal.Doc, error) {
	ctx, cancel := operationContext(ctx, OperationGoalApply, s.operationTimeouts)
	defer cancel()
	if err := validGoalChange(owner, change); err != nil {
		return goal.Doc{}, goalStoreError(ctx, OperationGoalApply, err)
	}
	session, tx, release, err := beginPostgresTransaction(ctx, OperationGoalApply, s.goalPostgres)
	if err != nil {
		return goal.Doc{}, err
	}
	defer releasePostgresSession(session, release)
	fail := func(err error) (goal.Doc, error) {
		err = rollbackPostgresTransaction(ctx, session, tx, release, err)
		if errors.Is(err, goal.ErrConflict) || errors.Is(err, goal.ErrNotFound) || errors.Is(err, goal.ErrInvalid) {
			return goal.Doc{}, goalStoreError(ctx, OperationGoalApply, err)
		}
		return goal.Doc{}, classifyPostgresReadError(OperationGoalApply, ctx, err)
	}
	g := change.Goal
	if change.Create {
		g.Revision = 1
		tag, err := tx.Exec(ctx, `INSERT INTO goals(`+goalColumns+`) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,$24,$25,$26,$27,$28,$29,$30,$31,$32) ON CONFLICT (id) DO NOTHING`,
			g.ID, owner, g.Workspace, g.CreatedDeviceID, g.DeviceID, g.Kind, g.Category, g.Title, g.Brief, g.State, g.DailyTime, g.Timezone, g.Language, g.ReminderID,
			mustJSON(nonNilRules(g.FocusRules)), mustJSON(g.Status), mustJSON(g.Flags), g.CurrentSessionID, g.UnreadRecordID, g.ParentID, g.Revision, g.CreatedAt, g.UpdatedAt, g.CompletedAt, g.DeletedAt,
			g.DoneCriteria, mustJSON(nonNil(g.Boundaries)), mustJSON(g.Cadence), g.ReportStyle, mustJSON(goalPlanJSON(g.Plan)), g.UnreadDigestID, g.LastReviewSeq)
		if err != nil {
			return fail(err)
		}
		if tag.RowsAffected() != 1 {
			return fail(goal.ErrConflict)
		}
	} else {
		var revision int64
		err := tx.QueryRow(ctx, `SELECT revision FROM goals WHERE id=$1 AND owner_id=$2 FOR UPDATE`, g.ID, owner).Scan(&revision)
		if errors.Is(err, pgx.ErrNoRows) {
			return fail(goal.ErrNotFound)
		}
		if err != nil {
			return fail(err)
		}
		if revision != change.ExpectedRevision {
			return fail(goal.ErrConflict)
		}
		g.Revision = revision + 1
		if g.UpdatedAt.IsZero() {
			g.UpdatedAt = time.Now().UTC()
		}
		_, err = tx.Exec(ctx, `UPDATE goals SET workspace=$3,created_device_id=$4,device_id=$5,kind=$6,category=$7,title=$8,brief=$9,state=$10,daily_time=$11,timezone=$12,language=$13,
			reminder_id=$14,focus_rules=$15,status=$16,flags=$17,current_session_id=$18,unread_record_id=$19,parent_id=$20,revision=$21,updated_at=$22,completed_at=$23,deleted_at=$24,
			done_criteria=$25,boundaries=$26,cadence=$27,report_style=$28,plan=$29,unread_digest_id=$30,last_review_seq=$31
			WHERE id=$1 AND owner_id=$2`,
			g.ID, owner, g.Workspace, g.CreatedDeviceID, g.DeviceID, g.Kind, g.Category, g.Title, g.Brief, g.State, g.DailyTime, g.Timezone, g.Language, g.ReminderID,
			mustJSON(nonNilRules(g.FocusRules)), mustJSON(g.Status), mustJSON(g.Flags), g.CurrentSessionID, g.UnreadRecordID, g.ParentID, g.Revision, g.UpdatedAt, g.CompletedAt, g.DeletedAt,
			g.DoneCriteria, mustJSON(nonNil(g.Boundaries)), mustJSON(g.Cadence), g.ReportStyle, mustJSON(goalPlanJSON(g.Plan)), g.UnreadDigestID, g.LastReviewSeq)
		if err != nil {
			return fail(err)
		}
	}
	if err := persistGoalParts(ctx, tx, g.ID, change); err != nil {
		return fail(err)
	}
	if err := appendRunEvent(tx, ctx, "goal.changed", "", "", map[string]any{"owner_id": owner, "goal_id": g.ID, "revision": g.Revision}); err != nil {
		return fail(err)
	}
	doc, _, err := loadGoalDoc(ctx, tx, owner, g.ID, goalDocRecordLimit, false)
	if err != nil {
		return fail(err)
	}
	if err := tx.Commit(ctx); err != nil {
		*release = false
		return goal.Doc{}, storeError(ctx, OperationGoalApply, StoreErrorUnknownOutcome, errors.Join(err, session.Terminate(ctx)))
	}
	return doc, nil
}

func nonNilRules(rules []goal.FocusRule) []goal.FocusRule {
	if rules == nil {
		return []goal.FocusRule{}
	}
	return rules
}

func goalPlanJSON(p goal.Plan) goal.Plan {
	p.Stages, p.CurrentActions = nonNil(p.Stages), nonNil(p.CurrentActions)
	return p
}

func nonNil[T any](values []T) []T {
	if values == nil {
		return []T{}
	}
	return values
}

func persistGoalParts(ctx context.Context, tx onboardingPostgresTx, goalID string, change goal.Change) error {
	if len(change.AppendRecords) > 0 {
		var seq int64
		if err := tx.QueryRow(ctx, `SELECT coalesce(max(seq),0) FROM goal_records WHERE goal_id=$1`, goalID).Scan(&seq); err != nil {
			return err
		}
		for i, r := range change.AppendRecords {
			if _, err := tx.Exec(ctx, `INSERT INTO goal_records(`+goalRecordColumns+`) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17)`,
				r.ID, goalID, seq+int64(i)+1, r.Trigger, r.Outcome, r.Headline, r.Summary, r.Body, mustJSON(nonNil(r.Metrics)), mustJSON(nonNil(r.ObjectIDs)),
				r.SessionID, r.RunID, r.Error, r.StartedAt, r.FinishedAt, mustJSON(nonNil(r.Provenance)), r.CompletedAt); err != nil {
				return err
			}
		}
	}
	for _, p := range change.PatchRecords {
		var metrics any
		if p.Metrics != nil {
			metrics = mustJSON(p.Metrics)
		}
		if _, err := tx.Exec(ctx, `UPDATE goal_records SET outcome=coalesce(nullif($3,''),outcome),headline=coalesce(nullif($4,''),headline),
			summary=coalesce(nullif($5,''),summary),body=coalesce(nullif($6,''),body),metrics=coalesce($7::jsonb,metrics),completed_at=coalesce($8,completed_at)
			WHERE goal_id=$1 AND id=$2`, goalID, p.ID, p.Outcome, p.Headline, p.Summary, p.Body, metrics, p.CompletedAt); err != nil {
			return err
		}
	}
	for _, id := range change.DeleteRecordIDs {
		if _, err := tx.Exec(ctx, `DELETE FROM goal_records WHERE goal_id=$1 AND id=$2`, goalID, id); err != nil {
			return err
		}
	}
	for _, w := range change.PutWatchItems {
		var target, spec any
		if w.Target != nil {
			target = mustJSON(w.Target)
		}
		if w.SourceSpec != nil {
			spec = mustJSON(w.SourceSpec)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO goal_watch_items(`+goalWatchItemColumns+`) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)
			ON CONFLICT (id) DO UPDATE SET position=EXCLUDED.position,name=EXCLUDED.name,need=EXCLUDED.need,source=EXCLUDED.source,source_id=EXCLUDED.source_id,
			freshness=EXCLUDED.freshness,value=EXCLUDED.value,value_at=EXCLUDED.value_at,provenance=EXCLUDED.provenance,target=EXCLUDED.target,
			focus_rule=EXCLUDED.focus_rule,removed_at=EXCLUDED.removed_at,source_spec=EXCLUDED.source_spec WHERE goal_watch_items.goal_id=EXCLUDED.goal_id`,
			w.ID, goalID, w.Position, w.Name, w.Need, w.Source, w.SourceID, w.Freshness, mustJSON(w.Value), w.ValueAt, mustJSON(nonNil(w.Provenance)), target, w.FocusRule, w.RemovedAt, spec); err != nil {
			return err
		}
	}
	// Closed questions first: a new ask may replace one closed in the same
	// change (one open ask per item).
	questions := append([]goal.Question(nil), change.PutQuestions...)
	sort.SliceStable(questions, func(i, j int) bool {
		return questions[i].State != goal.QuestionOpen && questions[j].State == goal.QuestionOpen
	})
	for _, q := range questions {
		var proposal any
		if q.Proposal != nil {
			proposal = mustJSON(q.Proposal)
		}
		origin := q.Origin
		if origin == "" {
			origin = goal.OriginUpdate
		}
		if _, err := tx.Exec(ctx, `INSERT INTO goal_questions(`+goalQuestionColumns+`) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)
			ON CONFLICT (id) DO UPDATE SET text=EXCLUDED.text,options=EXCLUDED.options,proposal=EXCLUDED.proposal,state=EXCLUDED.state,answer=EXCLUDED.answer,closed_at=EXCLUDED.closed_at
			WHERE goal_questions.goal_id=EXCLUDED.goal_id`,
			q.ID, goalID, q.Kind, q.Text, mustJSON(nonNil(q.Options)), q.ItemID, q.RecordID, origin, proposal, q.State, q.Answer, q.CreatedAt, q.ClosedAt); err != nil {
			return err
		}
	}
	for _, d := range change.AppendDigests {
		if _, err := tx.Exec(ctx, `INSERT INTO goal_digests(`+goalDigestColumns+`) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)`,
			d.ID, goalID, d.RecordID, d.FromSeq, d.ToSeq, d.PeriodFrom, d.PeriodTo, d.Summary, d.Progress, mustJSON(nonNil(d.Patterns)), d.Body, d.CreatedAt); err != nil {
			return err
		}
	}
	for _, n := range change.PutNotes {
		kind := n.Kind
		if kind == "" {
			kind = goal.NoteFact
		}
		if _, err := tx.Exec(ctx, `INSERT INTO goal_notes(id,goal_id,text,source,kind,superseded_by,session_id,created_at,updated_at,deleted_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)
			ON CONFLICT (id) DO UPDATE SET text=EXCLUDED.text,kind=EXCLUDED.kind,superseded_by=EXCLUDED.superseded_by,updated_at=EXCLUDED.updated_at,deleted_at=EXCLUDED.deleted_at WHERE goal_notes.goal_id=EXCLUDED.goal_id`,
			n.ID, goalID, n.Text, n.Source, kind, n.SupersededBy, n.SessionID, n.CreatedAt, n.UpdatedAt, n.DeletedAt); err != nil {
			return err
		}
	}
	for _, id := range change.DeleteNoteIDs {
		if _, err := tx.Exec(ctx, `DELETE FROM goal_notes WHERE goal_id=$1 AND id=$2`, goalID, id); err != nil {
			return err
		}
	}
	for _, o := range change.PutObjects {
		if _, err := tx.Exec(ctx, `INSERT INTO goal_objects(id,goal_id,title,kind,path,source_object_id,created_at,updated_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8)
			ON CONFLICT (id) DO UPDATE SET title=EXCLUDED.title,updated_at=EXCLUDED.updated_at WHERE goal_objects.goal_id=EXCLUDED.goal_id`,
			o.ID, goalID, o.Title, o.Kind, o.Path, o.SourceObjectID, o.CreatedAt, o.UpdatedAt); err != nil {
			return err
		}
	}
	for _, link := range change.PutSessions {
		if _, err := tx.Exec(ctx, `INSERT INTO goal_sessions(`+goalSessionColumns+`) VALUES($1,$2,$3,$4,$5,$6,$7)
			ON CONFLICT (goal_id,session_id) DO UPDATE SET state=EXCLUDED.state,noted_seq=EXCLUDED.noted_seq,cards=EXCLUDED.cards,updated_at=EXCLUDED.updated_at`,
			goalID, link.SessionID, link.State, link.NotedSeq, mustJSON(nonNil(link.Cards)), link.CreatedAt, link.UpdatedAt); err != nil {
			return err
		}
	}
	return nil
}

func (s *PostgresStore) ListExpiredGoals(ctx context.Context, before time.Time, limit int) ([]goal.Doc, error) {
	if limit <= 0 {
		limit = 100
	}
	return goalPostgresRead(s, ctx, OperationGoalExpiredList, func(ctx context.Context, tx onboardingPostgresTx) ([]goal.Doc, error) {
		type ref struct{ id, owner string }
		refs, err := queryGoalRows(ctx, tx, func(row onboardingPostgresRow) (ref, error) {
			var r ref
			return r, row.Scan(&r.id, &r.owner)
		}, `SELECT id,owner_id FROM goals WHERE deleted_at IS NOT NULL AND deleted_at < $1 ORDER BY deleted_at, id LIMIT $2`, before, limit)
		if err != nil {
			return nil, err
		}
		out := []goal.Doc{}
		for _, r := range refs {
			doc, ok, err := loadGoalDoc(ctx, tx, r.owner, r.id, 100000, false)
			if err != nil {
				return nil, err
			}
			if ok {
				out = append(out, doc)
			}
		}
		return out, nil
	})
}

func (s *PostgresStore) PurgeGoal(ctx context.Context, owner, id string) error {
	ctx, cancel := operationContext(ctx, OperationGoalPurge, s.operationTimeouts)
	defer cancel()
	session, tx, release, err := beginPostgresTransaction(ctx, OperationGoalPurge, s.goalPostgres)
	if err != nil {
		return err
	}
	defer releasePostgresSession(session, release)
	fail := func(err error) error {
		err = rollbackPostgresTransaction(ctx, session, tx, release, err)
		if errors.Is(err, goal.ErrNotFound) || errors.Is(err, goal.ErrStateConflict) {
			return goalStoreError(ctx, OperationGoalPurge, err)
		}
		return classifyPostgresReadError(OperationGoalPurge, ctx, err)
	}
	var deleted bool
	err = tx.QueryRow(ctx, `SELECT deleted_at IS NOT NULL FROM goals WHERE id=$1 AND owner_id=$2 FOR UPDATE`, id, owner).Scan(&deleted)
	if errors.Is(err, pgx.ErrNoRows) {
		return fail(goal.ErrNotFound)
	}
	if err != nil {
		return fail(err)
	}
	if !deleted {
		return fail(goal.ErrStateConflict)
	}
	// Records, notes, objects and conversation links cascade with the goal.
	if _, err := tx.Exec(ctx, `DELETE FROM goals WHERE id=$1 AND owner_id=$2`, id, owner); err != nil {
		return fail(err)
	}
	if err := appendRunEvent(tx, ctx, "goal.purged", "", "", map[string]any{"owner_id": owner, "goal_id": id}); err != nil {
		return fail(err)
	}
	if err := tx.Commit(ctx); err != nil {
		*release = false
		return storeError(ctx, OperationGoalPurge, StoreErrorUnknownOutcome, errors.Join(err, session.Terminate(ctx)))
	}
	return nil
}
