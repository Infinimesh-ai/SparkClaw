package store

import (
	"context"
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/goal"
)

const goalDocRecordLimit = 10

func validGoalChange(owner string, change goal.Change) error {
	g := change.Goal
	if strings.TrimSpace(owner) == "" || strings.TrimSpace(g.ID) == "" || g.OwnerID != owner {
		return goal.ErrInvalid
	}
	if (g.Kind != "" && !goal.ValidKind(g.Kind)) || !goal.ValidCategory(g.Category) || !goal.ValidDailyTime(g.DailyTime) {
		return goal.ErrInvalid
	}
	if g.Cadence.Kind != "" && !g.Cadence.Valid() {
		return goal.ErrInvalid
	}
	switch g.State {
	case goal.StateSettingUp, goal.StateActive, goal.StatePaused, goal.StateDone, goal.StateDeleted:
	default:
		return goal.ErrInvalid
	}
	for _, r := range change.AppendRecords {
		if r.ID == "" || !goal.ValidTrigger(r.Trigger) || !goal.ValidOutcome(r.Outcome) {
			return goal.ErrInvalid
		}
	}
	for _, n := range change.PutNotes {
		if n.ID == "" || (n.Source != goal.NoteSourceUser && n.Source != goal.NoteSourceWorkflow) || (n.Kind != "" && !goal.ValidNoteKind(n.Kind)) {
			return goal.ErrInvalid
		}
	}
	for _, p := range change.PatchRecords {
		if p.ID == "" || (p.Outcome != "" && !goal.ValidOutcome(p.Outcome)) {
			return goal.ErrInvalid
		}
	}
	for _, w := range change.PutWatchItems {
		if w.ID == "" || strings.TrimSpace(w.Name) == "" || (w.Source != goal.SourceExternal && w.Source != goal.SourceUser && w.Source != goal.SourceDerived) {
			return goal.ErrInvalid
		}
	}
	for _, q := range change.PutQuestions {
		if q.ID == "" || (q.Kind != goal.QuestionAsk && q.Kind != goal.QuestionDecide) || strings.TrimSpace(q.Text) == "" {
			return goal.ErrInvalid
		}
		switch q.State {
		case goal.QuestionOpen, goal.QuestionAnswered, goal.QuestionExpired, goal.QuestionDismissed:
		default:
			return goal.ErrInvalid
		}
	}
	for _, d := range change.AppendDigests {
		if d.ID == "" || d.RecordID == "" {
			return goal.ErrInvalid
		}
	}
	for _, s := range change.PutSessions {
		switch s.State {
		case goal.SessionCurrent, goal.SessionNoting, goal.SessionArchived, goal.SessionDeleted:
		default:
			return goal.ErrInvalid
		}
		if s.SessionID == "" {
			return goal.ErrInvalid
		}
	}
	return nil
}

func goalStoreError(ctx context.Context, operation StoreOperation, err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, goal.ErrConflict), errors.Is(err, goal.ErrStateConflict):
		return storeError(ctx, operation, StoreErrorConflict, err)
	case errors.Is(err, goal.ErrNotFound):
		return storeError(ctx, operation, StoreErrorNotFound, err)
	case errors.Is(err, goal.ErrInvalid):
		return storeError(ctx, operation, StoreErrorInvalid, err)
	}
	return err
}

// ---------- memory ----------

func cloneGoalDocs(rows map[string]goal.Doc) map[string]goal.Doc {
	out := make(map[string]goal.Doc, len(rows))
	for id, doc := range rows {
		out[id] = doc.Clone()
	}
	return out
}

// goalQuestionWindow is how long closed questions stay in the document:
// declined proposals keep quiet that long (design 4.13).
const goalQuestionWindow = goal.ProposalQuietDays * 24 * time.Hour

// countUnreviewed counts the records after the last review that are not
// digests.
func countUnreviewed(doc goal.Doc) int {
	n := 0
	for _, r := range doc.Records {
		if r.Seq > doc.Goal.LastReviewSeq && r.Outcome != goal.OutcomeDigest {
			n++
		}
	}
	return n
}

// goalRules applies the rule part of the version 4 migration to a goal
// stored before it (design 5.8): the daily time becomes a daily cadence.
func goalRules(g *goal.Goal) {
	if !g.Cadence.Valid() && goal.ValidDailyTime(g.DailyTime) {
		g.Cadence = goal.DailyCadence(g.DailyTime)
	}
	if g.Boundaries == nil {
		g.Boundaries = []string{}
	}
	if g.Plan.Stages == nil {
		g.Plan.Stages = []goal.Stage{}
	}
	if g.Plan.CurrentActions == nil {
		g.Plan.CurrentActions = []goal.PlanAction{}
	}
}

// trimGoalDoc returns a copy with the newest limit records, the live watch
// items, open and recently closed questions and the latest digest.
func trimGoalDoc(doc goal.Doc, limit int) goal.Doc {
	out := doc.Clone()
	goalRules(&out.Goal)
	out.RecordCount = len(doc.Records)
	out.Unreviewed = countUnreviewed(doc)
	if limit >= 0 && len(out.Records) > limit {
		out.Records = out.Records[:limit]
	}
	out.WatchItems = out.LiveWatchItems()
	questions := []goal.Question{}
	cutoff := time.Now().Add(-goalQuestionWindow)
	for _, q := range out.Questions {
		if q.State == goal.QuestionOpen || (q.ClosedAt != nil && q.ClosedAt.After(cutoff)) {
			questions = append(questions, q)
		}
	}
	out.Questions = questions
	if latest, ok := doc.LatestDigest(); ok {
		out.Digests = []goal.Digest{latest}
	} else {
		out.Digests = []goal.Digest{}
	}
	if out.Records == nil {
		out.Records = []goal.Record{}
	}
	if out.Notes == nil {
		out.Notes = []goal.Note{}
	}
	if out.Objects == nil {
		out.Objects = []goal.Object{}
	}
	if out.Sessions == nil {
		out.Sessions = []goal.SessionLink{}
	}
	return out
}

func (s *MemoryStore) goalRead(ctx context.Context, operation StoreOperation) (context.Context, context.CancelFunc, error) {
	ctx, cancel := operationContext(ctx, operation, s.operationTimeouts)
	if err := operationContextError(operation, ctx); err != nil {
		cancel()
		return ctx, func() {}, err
	}
	return ctx, cancel, nil
}

func (s *MemoryStore) ListGoals(ctx context.Context, owner string) ([]goal.Doc, error) {
	ctx, cancel, err := s.goalRead(ctx, OperationGoalList)
	if err != nil {
		return nil, err
	}
	defer cancel()
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := []goal.Doc{}
	for _, doc := range s.goalDocs {
		if doc.Goal.OwnerID == owner && doc.Goal.Live() {
			d := trimGoalDoc(doc, 1)
			d.Notes = []goal.Note{}
			out = append(out, d)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].Goal.UpdatedAt.Equal(out[j].Goal.UpdatedAt) {
			return out[i].Goal.UpdatedAt.After(out[j].Goal.UpdatedAt)
		}
		return out[i].Goal.ID < out[j].Goal.ID
	})
	_ = ctx
	return out, nil
}

func (s *MemoryStore) GetGoal(ctx context.Context, owner, id string, limit int) (goal.Doc, bool, error) {
	_, cancel, err := s.goalRead(ctx, OperationGoalGet)
	if err != nil {
		return goal.Doc{}, false, err
	}
	defer cancel()
	s.mu.RLock()
	defer s.mu.RUnlock()
	doc, ok := s.goalDocs[id]
	if !ok || doc.Goal.OwnerID != owner || !doc.Goal.Live() {
		return goal.Doc{}, false, nil
	}
	if limit <= 0 {
		limit = goalDocRecordLimit
	}
	return trimGoalDoc(doc, limit), true, nil
}

func (s *MemoryStore) ListGoalRecords(ctx context.Context, owner, id string, beforeSeq int64, limit int) ([]goal.Record, error) {
	_, cancel, err := s.goalRead(ctx, OperationGoalRecords)
	if err != nil {
		return nil, err
	}
	defer cancel()
	s.mu.RLock()
	defer s.mu.RUnlock()
	doc, ok := s.goalDocs[id]
	if !ok || doc.Goal.OwnerID != owner || !doc.Goal.Live() {
		return nil, storeError(ctx, OperationGoalRecords, StoreErrorNotFound, goal.ErrNotFound)
	}
	if limit <= 0 {
		limit = 1000
	}
	out := []goal.Record{}
	for _, r := range doc.Clone().Records {
		if beforeSeq > 0 && r.Seq >= beforeSeq {
			continue
		}
		if len(out) >= limit {
			break
		}
		out = append(out, r)
	}
	return out, nil
}

func (s *MemoryStore) ListGoalDigests(ctx context.Context, owner, id string, beforeSeq int64, limit int) ([]goal.Digest, error) {
	_, cancel, err := s.goalRead(ctx, OperationGoalDigests)
	if err != nil {
		return nil, err
	}
	defer cancel()
	s.mu.RLock()
	defer s.mu.RUnlock()
	doc, ok := s.goalDocs[id]
	if !ok || doc.Goal.OwnerID != owner || !doc.Goal.Live() {
		return nil, storeError(ctx, OperationGoalDigests, StoreErrorNotFound, goal.ErrNotFound)
	}
	if limit <= 0 {
		limit = 20
	}
	digests := doc.Clone().Digests
	sort.SliceStable(digests, func(i, j int) bool { return digests[i].ToSeq > digests[j].ToSeq })
	out := []goal.Digest{}
	for _, d := range digests {
		if beforeSeq > 0 && d.ToSeq >= beforeSeq {
			continue
		}
		if len(out) >= limit {
			break
		}
		out = append(out, d)
	}
	return out, nil
}

func (s *MemoryStore) ListGoalSessions(ctx context.Context, owner string) ([]goal.SessionLink, error) {
	_, cancel, err := s.goalRead(ctx, OperationGoalSessionList)
	if err != nil {
		return nil, err
	}
	defer cancel()
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := []goal.SessionLink{}
	for _, doc := range s.goalDocs {
		if doc.Goal.OwnerID == owner {
			out = append(out, doc.Clone().Sessions...)
		}
	}
	return out, nil
}

func (s *MemoryStore) ApplyGoalChange(ctx context.Context, owner string, change goal.Change) (goal.Doc, error) {
	ctx, cancel := operationContext(ctx, OperationGoalApply, s.operationTimeouts)
	defer cancel()
	if err := operationContextError(OperationGoalApply, ctx); err != nil {
		return goal.Doc{}, err
	}
	if err := validGoalChange(owner, change); err != nil {
		return goal.Doc{}, goalStoreError(ctx, OperationGoalApply, err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	current, exists := s.goalDocs[change.Goal.ID]
	switch {
	case change.Create && exists:
		return goal.Doc{}, goalStoreError(ctx, OperationGoalApply, goal.ErrConflict)
	case !change.Create && (!exists || current.Goal.OwnerID != owner):
		return goal.Doc{}, goalStoreError(ctx, OperationGoalApply, goal.ErrNotFound)
	case !change.Create && current.Goal.Revision != change.ExpectedRevision:
		return goal.Doc{}, goalStoreError(ctx, OperationGoalApply, goal.ErrConflict)
	}
	next := current.Clone()
	next.Goal = goal.CloneGoal(change.Goal)
	next.Goal.Revision = current.Goal.Revision + 1
	if next.Goal.UpdatedAt.IsZero() {
		next.Goal.UpdatedAt = time.Now().UTC()
	}
	applyGoalChangeParts(&next, change)
	s.goalDocs[next.Goal.ID] = next
	s.appendEventLocked("goal.changed", "", "", map[string]any{"owner_id": owner, "goal_id": next.Goal.ID, "revision": next.Goal.Revision})
	return trimGoalDoc(next, goalDocRecordLimit), nil
}

// applyGoalChangeParts applies the record, note, object and session parts
// to a full in-memory document (all records, newest first).
func applyGoalChangeParts(doc *goal.Doc, change goal.Change) {
	var seq int64
	for _, r := range doc.Records {
		if r.Seq > seq {
			seq = r.Seq
		}
	}
	deleted := map[string]bool{}
	for _, id := range change.DeleteRecordIDs {
		deleted[id] = true
	}
	records := []goal.Record{}
	for i := len(change.AppendRecords) - 1; i >= 0; i-- {
		r := change.AppendRecords[i]
		r.GoalID, r.Seq = doc.Goal.ID, seq+int64(i)+1
		records = append(records, r)
	}
	for _, r := range doc.Records {
		if !deleted[r.ID] {
			records = append(records, r)
		}
	}
	for _, p := range change.PatchRecords {
		for i := range records {
			if records[i].ID == p.ID {
				records[i] = patchGoalRecord(records[i], p)
			}
		}
	}
	doc.Records = records
	doc.RecordCount = len(records)
	for _, w := range change.PutWatchItems {
		w.GoalID = doc.Goal.ID
		replaced := false
		for i := range doc.WatchItems {
			if doc.WatchItems[i].ID == w.ID {
				doc.WatchItems[i], replaced = w, true
			}
		}
		if !replaced {
			doc.WatchItems = append(doc.WatchItems, w)
		}
	}
	for _, q := range change.PutQuestions {
		q.GoalID = doc.Goal.ID
		replaced := false
		for i := range doc.Questions {
			if doc.Questions[i].ID == q.ID {
				doc.Questions[i], replaced = q, true
			}
		}
		if !replaced {
			doc.Questions = append(doc.Questions, q)
		}
	}
	for _, d := range change.AppendDigests {
		d.GoalID = doc.Goal.ID
		doc.Digests = append([]goal.Digest{d}, doc.Digests...)
	}
	notes := map[string]int{}
	for i, n := range doc.Notes {
		notes[n.ID] = i
	}
	for _, n := range change.PutNotes {
		n.GoalID = doc.Goal.ID
		if i, ok := notes[n.ID]; ok {
			doc.Notes[i] = n
		} else {
			notes[n.ID] = len(doc.Notes)
			doc.Notes = append(doc.Notes, n)
		}
	}
	if len(change.DeleteNoteIDs) > 0 {
		drop := map[string]bool{}
		for _, id := range change.DeleteNoteIDs {
			drop[id] = true
		}
		kept := []goal.Note{}
		for _, n := range doc.Notes {
			if !drop[n.ID] {
				kept = append(kept, n)
			}
		}
		doc.Notes = kept
	}
	for _, o := range change.PutObjects {
		o.GoalID = doc.Goal.ID
		replaced := false
		for i := range doc.Objects {
			if doc.Objects[i].ID == o.ID {
				doc.Objects[i], replaced = o, true
			}
		}
		if !replaced {
			doc.Objects = append(doc.Objects, o)
		}
	}
	for _, link := range change.PutSessions {
		link.GoalID = doc.Goal.ID
		replaced := false
		for i := range doc.Sessions {
			if doc.Sessions[i].SessionID == link.SessionID {
				doc.Sessions[i], replaced = link, true
			}
		}
		if !replaced {
			doc.Sessions = append(doc.Sessions, link)
		}
	}
}

// patchGoalRecord applies a record patch; empty fields are kept.
func patchGoalRecord(r goal.Record, p goal.RecordPatch) goal.Record {
	if p.Outcome != "" {
		r.Outcome = p.Outcome
	}
	if p.Headline != "" {
		r.Headline = p.Headline
	}
	if p.Summary != "" {
		r.Summary = p.Summary
	}
	if p.Body != "" {
		r.Body = p.Body
	}
	if p.Metrics != nil {
		r.Metrics = p.Metrics
	}
	if p.CompletedAt != nil {
		t := *p.CompletedAt
		r.CompletedAt = &t
	}
	return r
}

func (s *MemoryStore) ListExpiredGoals(ctx context.Context, before time.Time, limit int) ([]goal.Doc, error) {
	_, cancel, err := s.goalRead(ctx, OperationGoalExpiredList)
	if err != nil {
		return nil, err
	}
	defer cancel()
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := []goal.Doc{}
	for _, doc := range s.goalDocs {
		if doc.Goal.DeletedAt != nil && doc.Goal.DeletedAt.Before(before) {
			out = append(out, trimGoalDoc(doc, -1))
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Goal.DeletedAt.Before(*out[j].Goal.DeletedAt) })
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (s *MemoryStore) PurgeGoal(ctx context.Context, owner, id string) error {
	ctx, cancel := operationContext(ctx, OperationGoalPurge, s.operationTimeouts)
	defer cancel()
	if err := operationContextError(OperationGoalPurge, ctx); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	doc, ok := s.goalDocs[id]
	if !ok || doc.Goal.OwnerID != owner {
		return goalStoreError(ctx, OperationGoalPurge, goal.ErrNotFound)
	}
	if doc.Goal.DeletedAt == nil {
		return goalStoreError(ctx, OperationGoalPurge, goal.ErrStateConflict)
	}
	delete(s.goalDocs, id)
	s.appendEventLocked("goal.purged", "", "", map[string]any{"owner_id": owner, "goal_id": id})
	return nil
}

// ---------- file ----------

func (s *FileStore) ListGoals(ctx context.Context, owner string) ([]goal.Doc, error) {
	ctx, release, err := s.admitMigrated(ctx, OperationGoalList, 1)
	if err != nil {
		return nil, err
	}
	defer release()
	return s.inner.ListGoals(ctx, owner)
}

func (s *FileStore) GetGoal(ctx context.Context, owner, id string, limit int) (goal.Doc, bool, error) {
	ctx, release, err := s.admitMigrated(ctx, OperationGoalGet, 1)
	if err != nil {
		return goal.Doc{}, false, err
	}
	defer release()
	return s.inner.GetGoal(ctx, owner, id, limit)
}

func (s *FileStore) ListGoalRecords(ctx context.Context, owner, id string, beforeSeq int64, limit int) ([]goal.Record, error) {
	ctx, release, err := s.admitMigrated(ctx, OperationGoalRecords, 1)
	if err != nil {
		return nil, err
	}
	defer release()
	return s.inner.ListGoalRecords(ctx, owner, id, beforeSeq, limit)
}

func (s *FileStore) ListGoalDigests(ctx context.Context, owner, id string, beforeSeq int64, limit int) ([]goal.Digest, error) {
	ctx, release, err := s.admitMigrated(ctx, OperationGoalDigests, 1)
	if err != nil {
		return nil, err
	}
	defer release()
	return s.inner.ListGoalDigests(ctx, owner, id, beforeSeq, limit)
}

func (s *FileStore) ListGoalSessions(ctx context.Context, owner string) ([]goal.SessionLink, error) {
	ctx, release, err := s.admitMigrated(ctx, OperationGoalSessionList, 1)
	if err != nil {
		return nil, err
	}
	defer release()
	return s.inner.ListGoalSessions(ctx, owner)
}

func (s *FileStore) ApplyGoalChange(ctx context.Context, owner string, change goal.Change) (goal.Doc, error) {
	ctx, release, err := s.admitMigrated(ctx, OperationGoalApply, fileAdmissionCapacity)
	if err != nil {
		return goal.Doc{}, err
	}
	defer release()
	return runFileCommand(s, ctx, OperationGoalApply, func(ctx context.Context) (goal.Doc, error) {
		return s.inner.ApplyGoalChange(ctx, owner, change)
	})
}

func (s *FileStore) ListExpiredGoals(ctx context.Context, before time.Time, limit int) ([]goal.Doc, error) {
	ctx, release, err := s.admitMigrated(ctx, OperationGoalExpiredList, 1)
	if err != nil {
		return nil, err
	}
	defer release()
	return s.inner.ListExpiredGoals(ctx, before, limit)
}

func (s *FileStore) PurgeGoal(ctx context.Context, owner, id string) error {
	ctx, release, err := s.admitMigrated(ctx, OperationGoalPurge, fileAdmissionCapacity)
	if err != nil {
		return err
	}
	defer release()
	_, err = runFileCommand(s, ctx, OperationGoalPurge, func(ctx context.Context) (struct{}, error) {
		return struct{}{}, s.inner.PurgeGoal(ctx, owner, id)
	})
	return err
}

var (
	_ GoalRepository = (*MemoryStore)(nil)
	_ GoalRepository = (*FileStore)(nil)
	_ GoalRepository = (*PostgresStore)(nil)
)
