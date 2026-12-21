package agent

import (
	"context"
	"testing"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/modelrouter"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/policy"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/storetest"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub"
)

func TestFailInterruptedRunsTerminatesOnlyOpenRuns(t *testing.T) {
	st := store.NewMemoryStore()
	session, err := st.CreateSession(t.Context(), "restart")
	if err != nil {
		t.Fatal(err)
	}
	started := time.Now().UTC().Add(-time.Minute)
	for _, state := range []string{"received", "routing", "executing", "workflow_step", "approval_pending", "completed", "browser_login_blocked"} {
		if _, err := st.SaveRun(t.Context(), app.AgentRun{ID: "run-" + state, SessionID: session.ID, State: state, StartedAt: started}); err != nil {
			t.Fatal(err)
		}
	}
	runtime := Runtime{store: st}
	failed, err := runtime.FailInterruptedRuns(t.Context())
	if err != nil || failed != 4 {
		t.Fatalf("FailInterruptedRuns = %d, %v; want 4 runs failed", failed, err)
	}
	runs, err := st.ListRuns(t.Context(), session.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, run := range runs {
		switch run.ID {
		case "run-received", "run-routing", "run-executing", "run-workflow_step":
			if run.State != "failed" || run.CompletedAt == nil || run.Summary != runInterruptedSummary {
				t.Fatalf("interrupted run was not failed: %#v", run)
			}
		default:
			if run.State != run.ID[len("run-"):] || run.CompletedAt != nil {
				t.Fatalf("waiting or finished run was touched: %#v", run)
			}
		}
	}
	again, err := runtime.FailInterruptedRuns(t.Context())
	if err != nil || again != 0 {
		t.Fatalf("second sweep = %d, %v; want nothing to do", again, err)
	}
}

type recentMessagesFailingRepository struct {
	Repository
}

func (r recentMessagesFailingRepository) ListRecentMessages(context.Context, string, time.Time, string, int) ([]app.Message, error) {
	return nil, context.Canceled
}

// A run that handling saved and then abandoned with an error must not stay
// in progress: the conversation would refuse new messages until a restart.
func TestHandleMessageErrorFailsTheRunItSaved(t *testing.T) {
	cfg := agentTestConfig()
	base := store.NewMemoryStore()
	session := storetest.MustCreateSession(t, base, "abandoned run")
	tools := toolhub.New(cfg, base)
	defer tools.Close()
	runtime := NewRuntime(base, tools, policy.New(cfg), modelrouter.New(cfg), nil)
	runtime.store = recentMessagesFailingRepository{Repository: runtime.store}

	if _, err := runtime.HandleMessage(t.Context(), session.ID, "解释一下机会成本"); err == nil {
		t.Fatal("handling succeeded without its history")
	}
	runs, err := base.ListRuns(t.Context(), session.ID)
	if err != nil || len(runs) != 1 {
		t.Fatalf("runs = %#v, %v", runs, err)
	}
	if run := runs[0]; run.State != "failed" || run.CompletedAt == nil || run.Summary != workflowFailureFallback.zh {
		t.Fatalf("abandoned run left open: %#v", run)
	}
}
