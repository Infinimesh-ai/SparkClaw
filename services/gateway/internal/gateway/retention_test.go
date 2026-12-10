package gateway

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/artifact"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/modelrouter"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/policy"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/trace"
)

func testPassiveNotificationForRetention(id string, createdAt time.Time) app.PassiveNotification {
	return app.PassiveNotification{
		ID:             id,
		OwnerID:        app.DefaultOwnerID,
		EndpointID:     "endpoint-retention",
		IdempotencyKey: "delivery-" + id,
		Fingerprint:    "fingerprint-" + id,
		NotificationID: "external-" + id,
		Source:         "webchat",
		Kind:           "message",
		OccurredAt:     createdAt,
		CreatedAt:      createdAt,
		UpdatedAt:      createdAt,
	}
}

func mustListRetentionNotifications(t testing.TB, repository store.PassiveNotificationRepository) []app.PassiveNotification {
	t.Helper()
	notifications, err := repository.ListPassiveNotifications(t.Context(), app.DefaultOwnerID, "", 10)
	if err != nil {
		t.Fatal(err)
	}
	return notifications
}

func TestRetentionSweepPrunesExpiredMemoriesAndNotifications(t *testing.T) {
	root := t.TempDir()
	cfg := testConfig(root)
	cfg.Memory.RetentionDays = 7
	cfg.PassiveNotifications.RetentionDays = 7

	now := time.Now().UTC().Truncate(time.Microsecond)
	st := store.NewMemoryStore()
	repository := &memoryPruneRecorder{MemoryStore: st}
	freshMemory := mustSeedAcceptedMemory(t, st, "run_retention_sweep", "SparkClaw fresh sweep memory")
	oldNotification := testPassiveNotificationForRetention("sweep-old", now.AddDate(0, 0, -30))
	freshNotification := testPassiveNotificationForRetention("sweep-fresh", now)
	for _, notification := range []app.PassiveNotification{oldNotification, freshNotification} {
		if _, inserted, err := st.CreatePassiveNotification(t.Context(), notification); err != nil || !inserted {
			t.Fatalf("seed notification = %v, %v", inserted, err)
		}
	}

	tools := toolhub.New(cfg, st)
	runtime := agent.NewRuntime(st, tools, policy.New(cfg), modelrouter.New(cfg), trace.NewWriter(cfg.Storage.TraceDir))
	server := New(cfg, repository, tools, runtime)

	server.runRetentionSweep(t.Context())

	repository.assertRetentionCutoff(t, now, cfg.Memory.RetentionDays)
	memories := mustSearchMemories(t, st, "sweep")
	if len(memories) != 1 || memories[0].ID != freshMemory.ID {
		t.Fatalf("sweep pruned a fresh memory: %#v", memories)
	}
	notifications := mustListRetentionNotifications(t, st)
	if len(notifications) != 1 || notifications[0].ID != freshNotification.ID {
		t.Fatalf("sweep did not prune old notification: %#v", notifications)
	}
}

func TestStartRetentionSweepsRunsImmediatelyAndStopsWithContext(t *testing.T) {
	root := t.TempDir()
	cfg := testConfig(root)
	cfg.PassiveNotifications.RetentionDays = 7

	st := store.NewMemoryStore()
	expired := testPassiveNotificationForRetention("start-old", time.Now().UTC().AddDate(0, 0, -30))
	if _, inserted, err := st.CreatePassiveNotification(t.Context(), expired); err != nil || !inserted {
		t.Fatalf("seed notification = %v, %v", inserted, err)
	}

	tools := toolhub.New(cfg, st)
	runtime := agent.NewRuntime(st, tools, policy.New(cfg), modelrouter.New(cfg), trace.NewWriter(cfg.Storage.TraceDir))
	server := New(cfg, st, tools, runtime)

	ctx, cancel := context.WithCancel(context.Background())
	server.StartRetentionSweeps(ctx)

	deadline := time.Now().Add(5 * time.Second)
	for len(mustListRetentionNotifications(t, st)) != 0 {
		if time.Now().After(deadline) {
			t.Fatalf("initial sweep never pruned expired notification: %#v", mustListRetentionNotifications(t, st))
		}
		time.Sleep(10 * time.Millisecond)
	}

	cancel()
	waitCtx, cancelWait := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancelWait()
	if err := server.WaitForBackgroundWork(waitCtx); err != nil {
		t.Fatalf("retention coordinator did not stop with lifecycle context: %v", err)
	}
}

func TestRetentionSweepRemovesExpiredSealedPPTXCandidatesWithinBound(t *testing.T) {
	root := t.TempDir()
	cfg := testConfig(root)
	st := store.NewMemoryStore()
	tools := toolhub.New(cfg, st)
	runtime := agent.NewRuntime(st, tools, policy.New(cfg), modelrouter.New(cfg), trace.NewWriter(cfg.Storage.TraceDir))
	server := New(cfg, st, tools, runtime)
	files, ok := server.artifacts.(artifact.FileStore)
	if !ok {
		t.Fatalf("expected file-backed artifacts, got %T", server.artifacts)
	}

	// One sweep-bound plus a partial page of expired objects, and one fresh
	// candidate pair that must survive every sweep.
	expired := time.Now().Add(-25 * time.Hour)
	expiredKeys := make([]string, 0, pptxSealedSweepLimit+50)
	for index := 0; index < pptxSealedSweepLimit+50; index++ {
		key := fmt.Sprintf("pptx/sealed/rejected%03d/%s.json", index/2, []string{"candidate", "manifest"}[index%2])
		if _, err := server.artifacts.Put(t.Context(), key, "application/json", []byte("{}")); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(filepath.Join(files.Root, files.Bucket, filepath.FromSlash(key)), expired, expired); err != nil {
			t.Fatal(err)
		}
		expiredKeys = append(expiredKeys, key)
	}
	for _, key := range []string{"pptx/sealed/zfresh/candidate.pptx", "pptx/sealed/zfresh/manifest.json"} {
		if _, err := server.artifacts.Put(t.Context(), key, "application/octet-stream", []byte("fresh")); err != nil {
			t.Fatal(err)
		}
	}
	countSealed := func() int {
		objects, err := server.artifacts.List(t.Context(), "pptx/sealed/", "", 1000)
		if err != nil {
			t.Fatal(err)
		}
		return len(objects)
	}

	server.runRetentionSweep(t.Context())
	if remaining := countSealed(); remaining != len(expiredKeys)+2-pptxSealedSweepLimit {
		t.Fatalf("first sweep left %d sealed objects, want exactly the bound removed", remaining)
	}
	if server.pptxSealedSweepCursor == "" {
		t.Fatal("full sweep page did not record a resume cursor")
	}
	server.runRetentionSweep(t.Context())
	if remaining := countSealed(); remaining != 2 {
		t.Fatalf("second sweep left %d sealed objects, want only the fresh pair", remaining)
	}
	if server.pptxSealedSweepCursor != "" {
		t.Fatalf("exhausted sweep kept a cursor: %q", server.pptxSealedSweepCursor)
	}
	server.runRetentionSweep(t.Context())
	if remaining := countSealed(); remaining != 2 {
		t.Fatalf("idle sweep touched the fresh candidate pair: %d objects remain", remaining)
	}
	events, err := st.ListAudit(t.Context(), "")
	if err != nil {
		t.Fatal(err)
	}
	audited := 0
	for _, event := range events {
		if event.Type == "document.pptx.candidate_expired" {
			audited++
		}
	}
	if audited != 2 {
		t.Fatalf("expected one expiry audit per sweep that deleted, got %d", audited)
	}
}

func TestRetentionSweepSurvivesArtifactBackendWithoutListing(t *testing.T) {
	root := t.TempDir()
	cfg := testConfig(root)
	st := store.NewMemoryStore()
	tools := toolhub.New(cfg, st).WithArtifactStore(artifact.NotImplementedStore{Backend: "gcs"})
	runtime := agent.NewRuntime(st, tools, policy.New(cfg), modelrouter.New(cfg), trace.NewWriter(cfg.Storage.TraceDir))
	server := New(cfg, st, tools, runtime)
	server.pptxSealedSweepCursor = "pptx/sealed/stale"
	server.runRetentionSweep(t.Context())
	if server.pptxSealedSweepCursor != "" {
		t.Fatalf("failed listing kept a stale cursor: %q", server.pptxSealedSweepCursor)
	}
}

func TestLedgerRetentionSweepAgesOutLedgerRows(t *testing.T) {
	root := t.TempDir()
	cfg := testConfig(root)
	st := store.NewMemoryStore()
	finished := time.Now().UTC()
	if _, err := st.SaveEvalRun(t.Context(), app.EvalRun{ID: "eval-ledger", Profile: "smoke", Status: "passed", StartedAt: finished, CompletedAt: &finished}); err != nil {
		t.Fatal(err)
	}
	tools := toolhub.New(cfg, st)
	runtime := agent.NewRuntime(st, tools, policy.New(cfg), modelrouter.New(cfg), trace.NewWriter(cfg.Storage.TraceDir))
	server := New(cfg, st, tools, runtime)

	server.runRetentionSweep(t.Context())
	if _, found, err := st.GetEvalRun(t.Context(), "eval-ledger"); err != nil || !found {
		t.Fatalf("sweep removed a recent eval run: found=%v err=%v", found, err)
	}
	server.applyLedgerRetention(t.Context(), time.Now().Add(store.EvalRunRetention+time.Hour))
	if _, found, err := st.GetEvalRun(t.Context(), "eval-ledger"); err != nil || found {
		t.Fatalf("ledger sweep kept an aged-out eval run: found=%v err=%v", found, err)
	}
}
