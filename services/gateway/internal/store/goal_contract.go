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
	if !goal.ValidKind(g.Kind) || !goal.ValidCategory(g.Category) || !goal.ValidDailyTime(g.DailyTime) {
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
		if n.ID == "" || (n.Source != goal.NoteSourceUser && n.Source != goal.NoteSourceWorkflow) {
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

// trimGoalDoc returns a copy with the newest limit records.
func trimGoalDoc(doc goal.Doc, limit int) goal.Doc {
	out := doc.Clone()
	out.RecordCount = len(doc.Records)
	if limit >= 0 && len(out.Records) > limit {
		out.Records = out.Records[:limit]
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

func (s *MemoryStore) ListGoalRecords(ctx context.Context, owner, id string, limit int) ([]goal.Record, error) {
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
	return trimGoalDoc(doc, limit).Records, nil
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
	doc.Records = records
	doc.RecordCount = len(records)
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

func (s *FileStore) ListGoalRecords(ctx context.Context, owner, id string, limit int) ([]goal.Record, error) {
	ctx, release, err := s.admitMigrated(ctx, OperationGoalRecords, 1)
	if err != nil {
		return nil, err
	}
	defer release()
	return s.inner.ListGoalRecords(ctx, owner, id, limit)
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
