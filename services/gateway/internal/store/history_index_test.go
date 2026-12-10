package store

import (
	"fmt"
	"math/rand/v2"
	"testing"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

// TestHistoryIndexesStayOrderedUnderOutOfOrderWritesAndResaves pins the
// per-session derived ordering that ListRecentToolCalls and
// ListRecentEpisodeSummaries walk. Records arrive in shuffled order, every
// tool call is saved twice (started, then completed) as the runtime does, one
// record moves to a new StartedAt on re-save, and episodes tie on CreatedAt so
// the ID tie-break is exercised.
func TestHistoryIndexesStayOrderedUnderOutOfOrderWritesAndResaves(t *testing.T) {
	const count = 3000
	repository := NewMemoryStore()
	session := mustCreateSession(t, repository, "history index")
	moved := writeShuffledHistory(t, repository, session.ID, count)
	assertHistoryIndexOrder(t, repository, session.ID, count, moved)
}

func writeShuffledHistory(t testing.TB, repository testBackend, sessionID string, count int) app.ToolCall {
	t.Helper()
	ctx := t.Context()
	rng := rand.New(rand.NewPCG(7, 11))
	for _, n := range rng.Perm(count) {
		started := recentHistoryBase.Add(time.Duration(n) * time.Second)
		call := app.ToolCall{
			ID: fmt.Sprintf("tool-%05d", n), SessionID: sessionID, RunID: fmt.Sprintf("run-%05d", n),
			Tool: "files.read", Status: app.ToolCallStatusStarted, StartedAt: started,
		}
		if _, err := repository.SaveToolCall(ctx, call); err != nil {
			t.Fatal(err)
		}
		completed := started.Add(time.Second)
		call.Status, call.CompletedAt = app.ToolCallStatusCompleted, &completed
		if _, err := repository.SaveToolCall(ctx, call); err != nil {
			t.Fatal(err)
		}
		if _, err := repository.SaveEpisodeSummary(ctx, app.EpisodeSummary{
			ID: fmt.Sprintf("episode-%05d", n), SessionID: sessionID, RunID: call.RunID,
			Goal: call.ID, Outcome: "completed", CreatedAt: started,
		}); err != nil {
			t.Fatal(err)
		}
	}
	tied := recentHistoryBase.Add(time.Duration(count/2) * time.Second)
	if _, err := repository.SaveEpisodeSummary(ctx, app.EpisodeSummary{
		ID: "episode-00000-tie", SessionID: sessionID, RunID: "run-tie", Goal: "tie", Outcome: "completed", CreatedAt: tied,
	}); err != nil {
		t.Fatal(err)
	}
	moved := app.ToolCall{
		ID: "tool-00010", SessionID: sessionID, RunID: "run-00010", Tool: "files.read",
		Status: app.ToolCallStatusCompleted, StartedAt: recentHistoryBase.Add(time.Duration(count+5) * time.Second),
	}
	movedDone := moved.StartedAt.Add(time.Second)
	moved.CompletedAt = &movedDone
	if _, err := repository.SaveToolCall(ctx, moved); err != nil {
		t.Fatal(err)
	}
	return moved
}

func assertHistoryIndexOrder(t testing.TB, repository testBackend, sessionID string, count int, moved app.ToolCall) {
	t.Helper()
	cutoff := recentHistoryBase.Add(24 * time.Hour)
	tools, err := repository.ListRecentToolCalls(t.Context(), sessionID, cutoff, "", count+10)
	if err != nil || len(tools) != count {
		t.Fatalf("recent tools len=%d err=%v", len(tools), err)
	}
	if tools[0].ID != moved.ID || !tools[0].StartedAt.Equal(moved.StartedAt) {
		t.Fatalf("re-saved tool call did not move to its new position: %#v", tools[0])
	}
	seen := map[string]struct{}{}
	for index, call := range tools {
		if _, duplicate := seen[call.ID]; duplicate {
			t.Fatalf("tool call %s appears twice in recent history", call.ID)
		}
		seen[call.ID] = struct{}{}
		if index == 0 {
			continue
		}
		previous := tools[index-1]
		if call.StartedAt.After(previous.StartedAt) || (call.StartedAt.Equal(previous.StartedAt) && call.ID > previous.ID) {
			t.Fatalf("recent tools out of order at %d: %s@%s after %s@%s", index, call.ID, call.StartedAt, previous.ID, previous.StartedAt)
		}
	}
	episodes, err := repository.ListRecentEpisodeSummaries(t.Context(), sessionID, cutoff, count+10)
	if err != nil || len(episodes) != count+1 {
		t.Fatalf("recent episodes len=%d err=%v", len(episodes), err)
	}
	for index := 1; index < len(episodes); index++ {
		previous, current := episodes[index-1], episodes[index]
		if current.CreatedAt.After(previous.CreatedAt) || (current.CreatedAt.Equal(previous.CreatedAt) && current.ID < previous.ID) {
			t.Fatalf("recent episodes out of order at %d: %s@%s after %s@%s", index, current.ID, current.CreatedAt, previous.ID, previous.CreatedAt)
		}
	}
}

// BenchmarkMemoryStoreSaveToolCallLongSession measures the per-save cost of
// maintaining the per-session tool-call index as one session grows. Each
// iteration saves a started record and then its completed re-save.
func BenchmarkMemoryStoreSaveToolCallLongSession(b *testing.B) {
	repository := NewMemoryStore()
	session := mustCreateSession(b, repository, "benchmark")
	ctx := b.Context()
	for index := 0; b.Loop(); index++ {
		started := recentHistoryBase.Add(time.Duration(index) * time.Second)
		call := app.ToolCall{
			ID: fmt.Sprintf("tool-%08d", index), SessionID: session.ID, RunID: fmt.Sprintf("run-%08d", index),
			Tool: "files.read", Status: app.ToolCallStatusStarted, StartedAt: started,
		}
		if _, err := repository.SaveToolCall(ctx, call); err != nil {
			b.Fatal(err)
		}
		completed := started.Add(time.Second)
		call.Status, call.CompletedAt = app.ToolCallStatusCompleted, &completed
		if _, err := repository.SaveToolCall(ctx, call); err != nil {
			b.Fatal(err)
		}
	}
}
