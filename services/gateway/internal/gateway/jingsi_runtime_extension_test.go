package gateway

import (
	"cmp"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/config"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/jingsiruntime"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/modelrouter"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/policy"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/trace"
)

type jingSiFixture struct {
	*testing.T
	root          string
	st            *store.MemoryStore
	url           string
	authorization jingsiruntime.Authorization
	executionID   string
	memory        *jingsiruntime.MemoryContext // submitted with the goal
	capabilities  []string                     // declared at submit; nil declares the first four
	goalRun       *jingsiruntime.GoalRunInput
	requestKey    string // of the next submit; empty is the usual one
	placement     *jingsiruntime.BrowserPlacement
	provider      *jingsiruntime.Provider
	budget        int // tool calls; zero is the usual 8
}

func newJingSiFixture(t *testing.T) *jingSiFixture {
	return newJingSiFixtureWith(t, nil, nil)
}

func newJingSiFixtureWith(t *testing.T, customize func(*config.Config), weather toolhub.WeatherInfoAdapter, runtimes ...func(agent.Runtime, *store.MemoryStore) agent.Runtime) *jingSiFixture {
	t.Helper()
	root := t.TempDir()
	cfg := testConfig(root)
	cfg.Gateway.RateLimit.Enabled = false // the tests poll without a pause
	if customize != nil {
		customize(&cfg)
	}
	cfg.JingSiRuntime.Enabled = true
	cfg.JingSiRuntime.StateDir = filepath.Join(root, ".sparkclaw", "runtime-v1")
	cfg.JingSiRuntime.BearerToken = "dedicated-runtime-secret"
	cfg.JingSiRuntime.MaxConcurrent = 1
	st := store.NewMemoryStore()
	tools := toolhub.New(cfg, st)
	if weather != nil {
		tools = tools.WithWeatherInfoAdapter(weather)
	}
	runtime := agent.NewRuntime(st, tools, policy.New(cfg), modelrouter.New(cfg), trace.NewWriter(cfg.Storage.TraceDir))
	for _, change := range runtimes {
		runtime = change(runtime, st)
	}
	provider, err := NewJingSiRuntimeProvider(cfg, runtime, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	server := New(cfg, st, tools, runtime, WithJingSiRuntime(provider))
	lifecycle, stop := context.WithCancel(context.Background())
	server.BindLifecycleContext(lifecycle)
	httpServer := httptest.NewServer(server.Handler())
	t.Cleanup(func() {
		httpServer.Close()
		stop()
		waitCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := server.WaitForBackgroundWork(waitCtx); err != nil {
			t.Errorf("WaitForBackgroundWork() error = %v", err)
		}
		_ = tools.Close()
	})
	return &jingSiFixture{T: t, provider: provider, root: root, st: st, url: httpServer.URL, authorization: jingsiruntime.Authorization{
		SpaceID: "space_demo", TaskID: "task_demo", Purpose: jingsiruntime.Purpose{Name: "task.execute"},
		Grant:     jingsiruntime.OpaqueRef{ID: "grant_demo", Version: "v1"},
		ToolScope: []string{"files.read", "observation.read", "text.replace_text"}, DataScope: []string{"local.read", "workspace.read", "workspace.write"},
		NetworkScope: []string{}, ApprovalPolicy: "ask", DeadlineAt: time.Now().UTC().Add(time.Minute).Truncate(time.Microsecond),
	}}
}

func (f *jingSiFixture) submit(goal string, background *jingsiruntime.ContextPackage) {
	f.Helper()
	response := f.trySubmit(goal, background)
	if response.StatusCode != http.StatusAccepted {
		f.Fatalf("submit = %d %s", response.StatusCode, response.Raw)
	}
	f.executionID = response.Payload["execution"].(map[string]any)["execution_id"].(string)
}

func (f *jingSiFixture) trySubmit(goal string, background *jingsiruntime.ContextPackage) gatewayRuntimeResponse {
	f.Helper()
	capabilities := f.capabilities
	if capabilities == nil {
		capabilities = []string{"delta", "progress", "approval", "clarification"}
	}
	requestKey := cmp.Or(f.requestKey, "task_demo:runtime-submit")
	return gatewayRuntimeCall(f.T, f.url+"/v1/executions:submit", jingsiruntime.SubmitRequest{
		Protocol: jingsiruntime.Protocol, Kind: "execution.submit.request", RequestID: "request_submit", Authorization: f.authorization,
		Payload: jingsiruntime.SubmitPayload{
			RequestKey: requestKey, GoalRun: f.goalRun, Goal: goal, Target: "sparkclaw", ContextPackage: background, MemoryContext: f.memory,
			BrowserPlacement: f.placement,
			Capabilities:     capabilities,
			Budget:           jingsiruntime.Budget{MaxRuntimeMS: 60000, MaxToolCalls: cmp.Or(f.budget, 8), MaxOutputBytes: 8192},
		},
	}, requestKey)
}

func (f *jingSiFixture) wait(want string) map[string]any {
	f.Helper()
	last := ""
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		response := gatewayRuntimeCall(f.T, f.url+"/v1/executions:status", map[string]any{
			"protocol": jingsiruntime.Protocol, "kind": "execution.status.request", "request_id": "request_status",
			"authorization": f.authorization, "payload": map[string]any{"execution_id": f.executionID},
		}, "")
		last = response.Raw
		if response.StatusCode == http.StatusOK && response.Payload["execution"].(map[string]any)["state"] == want {
			return response.Payload
		}
	}
	f.Fatalf("execution did not reach %s: %s", want, last)
	return nil
}

func (f *jingSiFixture) resolve(approvalID, decision string) {
	f.Helper()
	response := gatewayRuntimeCall(f.T, f.url+"/v1/execution-approvals:resolve", map[string]any{
		"protocol": jingsiruntime.Protocol, "kind": "execution.approval.resolve.request", "request_id": "request_resolve", "authorization": f.authorization,
		"payload": map[string]any{"execution_id": f.executionID, "approval_id": approvalID, "idempotency_key": "resolve_1", "decision": decision},
	}, "resolve_1")
	if response.StatusCode != http.StatusOK {
		f.Fatalf("resolve = %d %s", response.StatusCode, response.Raw)
	}
}

func (f *jingSiFixture) events() []jingsiruntime.ExecutionEvent {
	f.Helper()
	response := gatewayRuntimeCall(f.T, f.url+"/v1/execution-events:list", map[string]any{
		"protocol": jingsiruntime.Protocol, "kind": "execution.events.request", "request_id": "request_events",
		"authorization": f.authorization, "payload": map[string]any{"execution_id": f.executionID, "after_sequence": 0, "limit": 100},
	}, "")
	var page struct {
		Payload struct {
			Events []jingsiruntime.ExecutionEvent `json:"events"`
		} `json:"payload"`
	}
	if err := json.Unmarshal([]byte(response.Raw), &page); err != nil || response.StatusCode != http.StatusOK {
		f.Fatalf("events = %d %s", response.StatusCode, response.Raw)
	}
	return page.Payload.Events
}

func (f *jingSiFixture) streamed() (text string, progress []string) {
	for _, event := range f.events() {
		switch event.Type {
		case "delta":
			if event.Reset {
				text = ""
			}
			text += event.Text
		case "progress":
			progress = append(progress, event.ToolName+":"+event.ToolStatus)
		}
	}
	return text, progress
}

func TestJingSiExecutionStreamsItsAnswer(t *testing.T) {
	f := newJingSiFixture(t)
	f.submit("What is the capital of France?", &jingsiruntime.ContextPackage{
		ClientTimezone: "Asia/Shanghai", SessionRef: "session_ref_1",
		RecentMessages: []jingsiruntime.ContextMessage{{Role: "user", Content: "MOCK_CONVERSATION_RESPONSE:Paris is the capital.", At: time.Now().UTC()}},
	})
	summary := f.wait("succeeded")["result"].(map[string]any)["summary"]
	if text, _ := f.streamed(); text != "Paris is the capital." || summary != text {
		t.Fatalf("streamed %q, summary %q", text, summary)
	}
	run, found, err := f.st.GetRun(t.Context(), f.executionID)
	if err != nil || !found || run.MessageContext.ClientTimezone != "Asia/Shanghai" || run.MessageContext.Source.NativeThreadRef != "session_ref_1" {
		t.Fatalf("run context = %#v, %v", run.MessageContext, err)
	}
}

func TestJingSiExecutionAsksForClarification(t *testing.T) {
	f := newJingSiFixture(t)
	f.submit("Replace the text in the document", nil)
	status := f.wait("clarification_required")
	question, _ := status["clarification"].(map[string]any)["question"].(string)
	if question == "" || status["result"].(map[string]any)["summary"] != question {
		t.Fatalf("status = %v", status)
	}
}

const jingSiEditGoal = `Replace Original reflection in notes.md
MOCK_STEP_RESPONSE:{"type":"action","tool":"text.replace_text","arguments":{"path":"notes.md","expected_replacements":1,"replacements":[{"find":"Original reflection","replace":"Improved reflection"}]}}`

func (f *jingSiFixture) submitEdit() string {
	f.Helper()
	if err := os.WriteFile(filepath.Join(f.root, "notes.md"), []byte("# Notes\nOriginal reflection"), 0o640); err != nil {
		f.Fatal(err)
	}
	f.submit(jingSiEditGoal, nil)
	status := f.wait("approval_required")
	items := status["approvals"].([]any)
	if len(items) != 1 {
		f.Fatalf("approvals = %v", items)
	}
	item := items[0].(map[string]any)
	detail := item["detail"].(map[string]any)
	if item["tool_name"] != "text.replace_text" || item["title"] == "" || detail["arguments"] == nil {
		f.Fatalf("approval = %v", item)
	}
	raw, _ := json.Marshal(item)
	for _, internal := range []string{"session_id", "run_id", "tool_call_id", "policy_context", "_verifier", f.root} {
		if strings.Contains(string(raw), internal) {
			f.Fatalf("approval exposes %s: %s", internal, raw)
		}
	}
	return item["id"].(string)
}

func TestJingSiApprovalContinuesTheExecution(t *testing.T) {
	f := newJingSiFixture(t)
	f.resolve(f.submitEdit(), "approve")
	status := f.wait("succeeded")
	var edited bool
	err := filepath.WalkDir(f.root, func(path string, entry os.DirEntry, err error) error {
		if err == nil && !entry.IsDir() && strings.HasSuffix(path, ".md") {
			raw, _ := os.ReadFile(path)
			edited = edited || strings.Contains(string(raw), "Improved reflection")
		}
		return nil
	})
	if err != nil || !edited {
		t.Fatalf("approved edit was not applied: %v", err)
	}
	text, progress := f.streamed()
	if summary := status["result"].(map[string]any)["summary"]; text != "" && !strings.HasPrefix(summary.(string), text) {
		t.Fatalf("streamed %q, summary %q", text, summary)
	}
	for _, want := range []string{"files.read:started", "files.read:completed", "text.replace_text:started", "text.replace_text:completed"} {
		if !slices.Contains(progress, want) {
			t.Fatalf("progress = %v, want %s", progress, want)
		}
	}
}

func TestJingSiRejectedApprovalEndsTheExecution(t *testing.T) {
	f := newJingSiFixture(t)
	f.resolve(f.submitEdit(), "reject")
	result := f.wait("failed")["result"].(map[string]any)
	if result["summary_code"] != "approval_rejected" {
		t.Fatalf("result = %v", result)
	}
	if raw, _ := os.ReadFile(filepath.Join(f.root, "notes.md")); !strings.Contains(string(raw), "Original reflection") {
		t.Fatalf("rejected edit was applied: %s", raw)
	}
}

func TestJingSiCancelWithdrawsPendingApprovals(t *testing.T) {
	f := newJingSiFixture(t)
	id := f.submitEdit()
	gatewayRuntimeCall(t, f.url+"/v1/executions:cancel", map[string]any{
		"protocol": jingsiruntime.Protocol, "kind": "execution.cancel.request", "request_id": "request_cancel",
		"authorization": f.authorization, "payload": map[string]any{"execution_id": f.executionID, "reason_code": "user_cancel"},
	}, "")
	f.wait("canceled")
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		item, _, err := f.st.GetApproval(t.Context(), id)
		run, _, runErr := f.st.GetRun(t.Context(), f.executionID)
		if err != nil || runErr != nil {
			t.Fatal(err, runErr)
		}
		if item.Status == app.ApprovalStatusResolvedElsewhere && run.State == "cancelled" {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("approval = %s, run = %s", item.Status, run.State)
		}
	}
}

func TestJingSiAttachmentsResolveOnlyRegisteredObjects(t *testing.T) {
	f := newJingSiFixture(t)
	upload := func(relPath string, register bool) string {
		path := filepath.Join(f.root, relPath)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("report body"), 0o640); err != nil {
			t.Fatal(err)
		}
		if register {
			if _, err := f.st.SaveArtifactObject(t.Context(), app.ArtifactObject{
				ID: "obj_" + filepath.Base(relPath), Kind: "document_upload", Backend: "workspace", Key: relPath,
				URI: "workspace://" + relPath, Path: path, ContentType: "text/markdown", Bytes: 11, CreatedAt: time.Now().UTC(),
			}); err != nil {
				t.Fatal(err)
			}
		}
		return linkWorkspaceObjectID("", relPath)
	}
	executor := jingSiAgentExecutor{repository: f.st, defaultRoot: f.root}
	resolve := func(ref string) ([]agent.MessageAttachment, string, error) {
		return executor.resolveAttachments(t.Context(), []jingsiruntime.ContextAttachment{{ObjectRef: ref, Name: "x", MediaType: "text/plain"}})
	}
	registered := upload("uploads/report.md", true)
	attachments, root, err := resolve(registered)
	if err != nil || root != f.root || len(attachments) != 1 || attachments[0].RelPath != "uploads/report.md" ||
		attachments[0].ArtifactID != "obj_report.md" || attachments[0].SHA256 == "" || attachments[0].ContentType != "text/markdown" {
		t.Fatalf("attachment = %#v, %q, %v", attachments, root, err)
	}
	for name, ref := range map[string]string{
		"unregistered file": upload("uploads/other.md", false), "missing file": linkWorkspaceObjectID("", "uploads/gone.md"),
		"outside path": linkWorkspaceObjectID("", "../secret"), "unknown session": linkWorkspaceObjectID("sess_unknown", "uploads/report.md"),
		"foreign id": "0f9a0c7e-0000-4000-8000-000000000000",
	} {
		if _, _, err := resolve(ref); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}

	f.submit("Summarize the attached file", &jingsiruntime.ContextPackage{Attachments: []jingsiruntime.ContextAttachment{{ObjectRef: registered}}})
	deadline := time.Now().Add(10 * time.Second)
	for {
		run, found, err := f.st.GetRun(t.Context(), f.executionID)
		if err != nil {
			t.Fatal(err)
		}
		if found {
			messages, err := f.st.ListMessages(t.Context(), run.SessionID)
			if err != nil || len(messages) == 0 || len(messages[0].Attachments) != 1 || messages[0].Attachments[0].ArtifactID != "obj_report.md" {
				t.Fatalf("messages = %#v, %v", messages, err)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("run did not start")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestJingSiUnavailableAttachmentFailsTheExecution(t *testing.T) {
	f := newJingSiFixture(t)
	f.submit("Summarize the attached file", &jingsiruntime.ContextPackage{
		Attachments: []jingsiruntime.ContextAttachment{{ObjectRef: linkWorkspaceObjectID("", "uploads/gone.md")}},
	})
	if result := f.wait("failed")["result"].(map[string]any); result["summary_code"] != "attachment_unavailable" {
		t.Fatalf("result = %v", result)
	}
	sessions, err := f.st.ListSessions(t.Context())
	if err != nil || len(sessions) != 0 {
		t.Fatalf("sessions = %v, %v", sessions, err)
	}
}

func TestJingSiCleanupDeletesOnlyItsHiddenSession(t *testing.T) {
	f := newJingSiFixture(t)
	f.submit("What is the capital of France?", nil)
	f.wait("succeeded")
	run, found, err := f.st.GetRun(t.Context(), f.executionID)
	if err != nil || !found {
		t.Fatal(found, err)
	}
	owner, err := f.st.CreateSession(t.Context(), "owner conversation")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.st.SaveRun(t.Context(), app.AgentRun{ID: "run_owner", SessionID: owner.ID, State: "completed", StartedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	executor := jingSiAgentExecutor{repository: f.st}
	for _, id := range []string{f.executionID, f.executionID, "run_owner"} {
		if err := executor.CleanupExecution(t.Context(), id); err != nil {
			t.Fatal(err)
		}
	}
	if _, found, _ := f.st.GetSession(t.Context(), run.SessionID); found {
		t.Fatal("hidden session remains")
	}
	if _, found, _ := f.st.GetRun(t.Context(), f.executionID); found {
		t.Fatal("run remains")
	}
	if _, found, _ := f.st.GetSession(t.Context(), owner.ID); !found {
		t.Fatal("the owner's conversation was deleted")
	}
}
