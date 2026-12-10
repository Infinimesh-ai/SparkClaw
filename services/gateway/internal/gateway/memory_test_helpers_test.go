package gateway

import (
	"context"
	"testing"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/storetest"
)

func mustAddMemoryCandidate(t testing.TB, repository store.MemoryRepository, candidate app.MemoryCandidate) app.MemoryCandidate {
	t.Helper()
	stored, err := repository.AddMemoryCandidate(t.Context(), candidate)
	if err != nil {
		t.Fatal(err)
	}
	return stored
}

func testResolveMemoryCandidate(t testing.TB, repository store.MemoryRepository, id, status string) (app.MemoryCandidate, *app.Memory, error) {
	t.Helper()
	return repository.ResolveMemoryCandidate(t.Context(), id, status)
}

func mustSearchMemories(t testing.TB, repository store.MemoryRepository, query string) []app.Memory {
	t.Helper()
	memories, err := repository.SearchMemories(t.Context(), query)
	if err != nil {
		t.Fatal(err)
	}
	return memories
}

func testUpdateMemory(t testing.TB, repository store.MemoryRepository, id, kind, content string) (app.Memory, error) {
	t.Helper()
	return repository.UpdateMemory(t.Context(), id, kind, content)
}

func mustListMemoryCandidates(t testing.TB, repository store.MemoryRepository, status string) []app.MemoryCandidate {
	t.Helper()
	candidates, err := repository.ListMemoryCandidates(t.Context(), status)
	if err != nil {
		t.Fatal(err)
	}
	return candidates
}

// The store stamps accepted memories with the current time, so retention
// tests observe the cutoff the Gateway hands to the store; the store's own
// pruning of older records is covered by the store contract tests.
type memoryPruneRecorder struct {
	*store.MemoryStore
	cutoffs []time.Time
}

func (r *memoryPruneRecorder) PruneMemories(ctx context.Context, cutoff time.Time) ([]app.Memory, error) {
	r.cutoffs = append(r.cutoffs, cutoff)
	return r.MemoryStore.PruneMemories(ctx, cutoff)
}

func (r *memoryPruneRecorder) assertRetentionCutoff(t testing.TB, start time.Time, retentionDays int) {
	t.Helper()
	earliest := start.AddDate(0, 0, -retentionDays).Add(-time.Second)
	latest := time.Now().UTC().AddDate(0, 0, -retentionDays).Add(time.Second)
	if len(r.cutoffs) != 1 || r.cutoffs[0].Before(earliest) || r.cutoffs[0].After(latest) {
		t.Fatalf("memory retention cutoffs = %v, want one within [%s, %s]", r.cutoffs, earliest, latest)
	}
}

// mustSeedAcceptedMemory records an owner-visible memory accepted from a
// completed run of a default-owner session.
func mustSeedAcceptedMemory(t testing.TB, st *store.MemoryStore, runID, content string) app.Memory {
	t.Helper()
	session := storetest.MustCreateSession(t, st, "Memory retention")
	if _, err := st.SaveRun(t.Context(), app.AgentRun{ID: runID, SessionID: session.ID, State: "completed", ModelLane: "fast", Risk: app.RiskRead, StartedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	candidate, err := st.AddMemoryCandidate(t.Context(), app.MemoryCandidate{SessionID: session.ID, RunID: runID, Kind: "profile", Content: content})
	if err != nil {
		t.Fatal(err)
	}
	_, memory, err := st.ResolveMemoryCandidate(t.Context(), candidate.ID, "accepted")
	if err != nil || memory == nil {
		t.Fatalf("accept memory candidate = %#v, %v", memory, err)
	}
	return *memory
}
