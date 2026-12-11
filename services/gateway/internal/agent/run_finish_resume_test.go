package agent

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	mailworkflow "github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/mail"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/modelrouter"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/policy"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/storetest"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub"
)

// A resumed workflow that meets a browser login again pauses for the owner,
// as the first execution does (E5).
func TestResumedWorkflowBlockedOnLoginAgainWaitsForOwner(t *testing.T) {
	root := t.TempDir()
	cfg := agentTestConfig()
	cfg.Tools.BrowserAutomation.Enabled = true
	cfg.Security.BrowserReadAllowHosts = []string{"example.com"}
	cfg.Workspaces.DefaultRoot = root
	cfg.Workspaces.Allowlist = []string{root}
	cfg.Storage.TraceDir = filepath.Join(root, ".sparkclaw", "traces")
	cfg.Storage.ArtifactDir = filepath.Join(root, ".sparkclaw", "artifacts")
	st := store.NewMemoryStore()
	session := storetest.MustCreateSession(t, st, "resumed browser login block")
	adapter := &loginBlockBrowserAdapter{openAuthChallenge: true, selectedTabURL: "https://other.example/"}
	tools := toolhub.New(cfg, st).WithBrowserAutomationAdapter(adapter)
	t.Cleanup(func() { _ = tools.Close() })
	runtime := NewRuntime(st, tools, policy.New(cfg), modelrouter.New(cfg), nil)

	const goal = "打开 https://example.com/protected"
	first, err := runtime.HandleMessage(context.Background(), session.ID, goal)
	if err != nil {
		t.Fatal(err)
	}
	if first.Run.State != "browser_login_blocked" || first.Run.Workflow == nil {
		t.Fatalf("first execution did not pause on the login: %#v", first.Run)
	}
	stored, ok := testGetRun(st, first.Run.ID)
	if !ok {
		t.Fatal("paused run was not persisted")
	}

	resumed, handled, err := runtime.resumeMatchedWorkflow(t.Context(), stored, goal, nil, "test.resume_login_again")
	if err != nil || !handled {
		t.Fatalf("resume: handled=%v err=%v", handled, err)
	}
	if resumed.Run.State != "browser_login_blocked" || resumed.Run.CompletedAt != nil {
		t.Fatalf("resumed run blocked on login again = state %q completed_at %v, want browser_login_blocked without completion", resumed.Run.State, resumed.Run.CompletedAt)
	}
	persisted, _ := testGetRun(st, first.Run.ID)
	if persisted.State != "browser_login_blocked" || persisted.CompletedAt != nil {
		t.Fatalf("persisted run = state %q completed_at %v", persisted.State, persisted.CompletedAt)
	}
	if resumed.WorkflowResult == nil || resumed.WorkflowResult.Status != app.WorkflowResultWaiting {
		t.Fatalf("workflow result of a paused run = %#v, want waiting", resumed.WorkflowResult)
	}
	if _, active := storetest.MustFindActiveBrowserLoginBlock(t, st, session.ID); !active {
		t.Fatal("the login handoff of the resumed run is not active")
	}
}

// credentialCancellingEmailLister changes the bound integration credentials
// while a resumed workflow lists mail.
type credentialCancellingEmailLister struct {
	cancel context.CancelCauseFunc
	cause  error
}

func (l credentialCancellingEmailLister) ListMailForOwner(context.Context, string, string, string, int) (app.EmailListPage, error) {
	l.cancel(l.cause)
	return app.EmailListPage{}, l.cause
}

// A resumed workflow whose integration credentials change while it runs is
// recorded as cancelled, as the first execution is (E5).
func TestResumedWorkflowCancelledByCredentialChangeIsCancelled(t *testing.T) {
	runtime, st, session, closeRuntime := newWorkflowE2ERuntime(t, nil)
	defer closeRuntime()
	cause := &app.CodedToolError{Code: app.ToolErrorInfoCredentialsChanged, Err: errors.New("Info credentials changed; the task was stopped")}
	ctx, cancel := context.WithCancelCause(t.Context())
	defer cancel(nil)
	runtime.tools.WithEmailLister(credentialCancellingEmailLister{cancel: cancel, cause: cause})

	const request = "我一共收到过几封 alice@example.com 的邮件"
	route := app.RouteDecision{
		SchemaVersion: app.RouteDecisionSchemaVersion, Status: app.RouteMatched, CatalogRevision: runtime.capabilities.Revision(),
		CapabilityPath: []app.CapabilityID{"email", app.CapabilityEmailQuery},
		Slots:          app.RouteSlots{Operation: app.RouteOperationSearch, Query: request},
	}
	profile := mailworkflow.QueryProfile{}
	intent, plan, err := profile.Resolve(route, "turn-email-credential-change")
	if err != nil {
		t.Fatal(err)
	}
	freezeWorkflowGatherCaps(&plan, runtime.profiles.capacity)
	workflow := newWorkflowState(route, app.ReturnRoute{Mode: app.ReturnToSource}, intent, plan)
	if err := prepareWorkflowState(profile, workflow); err != nil {
		t.Fatal(err)
	}
	run, err := st.SaveRun(t.Context(), app.AgentRun{ID: app.NewID("run"), SessionID: session.ID, State: "approval_pending", StartedAt: time.Now().UTC(), Workflow: workflow})
	if err != nil {
		t.Fatal(err)
	}

	result, handled, err := runtime.resumeMatchedWorkflow(ctx, run, gatherScriptGoal(request,
		`call email.list {"query":"alice@example.com"}`, "final sufficient"), nil, "test.resume_credential_change")
	if err != nil || !handled {
		t.Fatalf("resume: handled=%v err=%v", handled, err)
	}
	if result.Run.State != "cancelled" || result.Run.CompletedAt == nil {
		t.Fatalf("resumed run after a credential change = state %q completed_at %v, want cancelled", result.Run.State, result.Run.CompletedAt)
	}
	persisted, _ := testGetRun(st, run.ID)
	if persisted.State != "cancelled" || persisted.Summary != cause.Error() {
		t.Fatalf("persisted run = state %q summary %q", persisted.State, persisted.Summary)
	}
	if result.WorkflowResult == nil || result.WorkflowResult.Error == nil || result.WorkflowResult.Error.Code != string(app.ToolErrorInfoCredentialsChanged) {
		t.Fatalf("workflow result lost the credential cause: %#v", result.WorkflowResult)
	}
	if countAuditEvents(mustAgentListAudit(t, st, session.ID), "workflow.execution_cancelled") != 1 {
		t.Fatal("the cancelled resumed execution was not audited")
	}
}

// The resumed workflow decides its state from the same typed outcome as the
// first execution for paused and cancelled runs.
func TestResumedWorkflowRunStateKeepsPausedAndCancelledOutcomes(t *testing.T) {
	running := app.AgentRun{Workflow: &app.WorkflowState{Status: app.WorkflowStatusRunning}}
	for _, test := range []struct {
		name      string
		execution workflowprofile.StageResult
		want      string
	}{
		{"login blocked again", workflowprofile.StageResult{BrowserLoginBlock: &app.BrowserLoginBlock{ID: "block"}}, "browser_login_blocked"},
		{"cancelled", workflowprofile.StageResult{Halted: true, Cancelled: true}, "cancelled"},
		{"approval requested", workflowprofile.StageResult{Approvals: []app.Approval{{ID: "approval"}}}, "approval_pending"},
		{"incomplete", workflowprofile.StageResult{Halted: true}, "blocked"},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := resumedWorkflowRunState(running, test.execution); got != test.want {
				t.Fatalf("state = %q, want %q", got, test.want)
			}
		})
	}
}
