package agent

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/net/webdav"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/nasdrive"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/storetest"
)

// newTestNASDrive serves dir as a WebDAV share and returns a drive over it.
// down makes the share answer 503.
func newTestNASDrive(t *testing.T, dir string, down *atomic.Bool) *nasdrive.Drive {
	t.Helper()
	handler := &webdav.Handler{Prefix: "/share", FileSystem: webdav.Dir(dir), LockSystem: webdav.NewMemLS()}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if down != nil && down.Load() {
			http.Error(w, "down", http.StatusServiceUnavailable)
			return
		}
		if user, password, ok := r.BasicAuth(); !ok || user != "sparkclaw" || password != "secret" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	client, err := nasdrive.NewClient(nasdrive.ClientConfig{URL: server.URL + "/share", Username: "sparkclaw", Password: "secret"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return nasdrive.New(client, true)
}

func writeNASFile(t *testing.T, dir, rel, content string) {
	t.Helper()
	name := filepath.Join(dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestNamedNASDocumentResolvesToWorkspaceCopy(t *testing.T) {
	nasDir := t.TempDir()
	writeNASFile(t, nasDir, "合同/年报.txt", "合同年报内容")
	writeNASFile(t, nasDir, "年报.txt", "根目录年报")
	writeNASFile(t, nasDir, "笔记.txt", "NAS 笔记")
	var down atomic.Bool
	runtime, _, session, closeRuntime := newWorkflowE2ERuntime(t, func(cfg *testRuntimeConfig) {
		if err := os.WriteFile(filepath.Join(cfg.root, "笔记.txt"), []byte("本地笔记"), 0o644); err != nil {
			t.Fatal(err)
		}
	})
	defer closeRuntime()
	runtime = runtime.WithNASDrive(newTestNASDrive(t, nasDir, &down))
	root := runtime.tools.Config().Workspaces.DefaultRoot

	resolution := mustResolveDocumentContext(t, runtime, session.ID, "run_nas", "总结一下NAS里的合同/年报.txt", nil)
	if resolution.Unavailable || len(resolution.References) != 1 || resolution.References[0].Ref != "nas/合同/年报.txt" {
		t.Fatalf("named NAS document resolution = %#v", resolution)
	}
	if data, err := os.ReadFile(filepath.Join(root, "nas", "合同", "年报.txt")); err != nil || string(data) != "合同年报内容" {
		t.Fatalf("workspace copy = %q, %v", data, err)
	}

	resolution = mustResolveDocumentContext(t, runtime, session.ID, "run_nas", "看看我NAS里的年报.txt", nil)
	if !resolution.Unavailable || resolution.UnavailableRouteReason() != nasReasonAmbiguous {
		t.Fatalf("tied NAS names resolution = %#v", resolution)
	}

	// A workspace file of the same name wins without a NAS lookup.
	resolution = mustResolveDocumentContext(t, runtime, session.ID, "run_nas", "总结 笔记.txt", nil)
	if resolution.Unavailable || len(resolution.References) != 1 || resolution.References[0].Ref != "笔记.txt" {
		t.Fatalf("local document resolution = %#v", resolution)
	}

	// A name the NAS does not have keeps the existing missing-path behaviour.
	resolution = mustResolveDocumentContext(t, runtime, session.ID, "run_nas", "总结 不存在.pdf", nil)
	if resolution.Unavailable || len(resolution.References) != 1 || resolution.References[0].Ref != "不存在.pdf" {
		t.Fatalf("missing document resolution = %#v", resolution)
	}

	down.Store(true)
	resolution = mustResolveDocumentContext(t, runtime, session.ID, "run_nas", "总结 新文件.pdf", nil)
	if !resolution.Unavailable || resolution.UnavailableRouteReason() != nasReasonUnavailable {
		t.Fatalf("unreachable NAS resolution = %#v", resolution)
	}
}

func TestNamedNASDocumentRoutesToDocumentRead(t *testing.T) {
	nasDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(nasDir, "通知"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeTestOfficePackage(t, filepath.Join(nasDir, "通知", "选修课提醒.docx"), "word/document.xml")
	writeNASFile(t, nasDir, "年报.txt", "a")
	writeNASFile(t, nasDir, "合同/年报.txt", "b")
	runtime, _, session, closeRuntime := newWorkflowE2ERuntime(t, nil)
	defer closeRuntime()
	runtime = runtime.WithNASDrive(newTestNASDrive(t, nasDir, nil))

	routing := mustRouteIntentOutput(t, runtime, session.ID, "总结一下NAS里的选修课提醒.docx", nil, app.MessageSourceWeb)
	route := routing.Route
	if route.Status != app.RouteMatched || len(route.CapabilityPath) != 2 ||
		route.CapabilityPath[1] != app.CapabilityDocumentRead || route.Slots.TargetRef != "nas/通知/选修课提醒.docx" {
		t.Fatalf("NAS document did not route to document.read: route=%#v fusion=%#v", route, routing.Decision)
	}

	routing = mustRouteIntentOutput(t, runtime, session.ID, "总结一下NAS里的年报.txt", nil, app.MessageSourceWeb)
	if routing.Route.Status == app.RouteMatched || !strings.HasPrefix(routing.Route.Reason, nasReasonAmbiguous) {
		t.Fatalf("tied NAS names did not ask for the folder: route=%#v", routing.Route)
	}
	if message := routingFailure(routing.Route).text(true, false); !strings.Contains(message, "所在文件夹") {
		t.Fatalf("ambiguous NAS reply = %q", message)
	}
}

func TestNASDocumentEditSavesResultBackAsNewFile(t *testing.T) {
	nasDir := t.TempDir()
	writeNASFile(t, nasDir, "笔记/notes.md", "# Notes\nOriginal reflection")
	writeNASFile(t, nasDir, "笔记/notes-2.md", "someone else's file")
	root := t.TempDir()
	runtime, st, session, closeRuntime := newDocumentDispatchRuntime(t, root)
	defer closeRuntime()
	runtime = runtime.WithNASDrive(newTestNASDrive(t, nasDir, nil))
	session = storetest.MustCreateSession(t, st, "nas document edit")

	goal := "Replace Original reflection in notes.md"
	started := time.Now().UTC()
	user := storetest.MustAddMessage(t, st, app.Message{SessionID: session.ID, Role: "user", Content: goal, CreatedAt: started})
	route, err := runtime.routeIntentForTest(session.ID, user.ID, goal, agentContextSnapshot{})
	if err != nil {
		t.Fatal(err)
	}
	if route.Status != app.RouteMatched || route.CapabilityPath[1] != app.CapabilityDocumentEdit ||
		route.Slots.TargetRef != "nas/笔记/notes.md" || route.Slots.OutputRef != "nas/笔记/notes-2.md" {
		t.Fatalf("NAS text edit did not bind the NAS copy: %#v", route)
	}
	dispatch, err := runtime.dispatchMatchedWorkflow(context.Background(), app.AgentRun{
		ID: app.NewID("run"), SessionID: session.ID, State: "received", Risk: app.RiskReversible, StartedAt: started,
		MessageContext: &app.MessageRunContext{OwnerID: session.OwnerID, Authorization: app.MessageAuthorization{PrincipalID: session.OwnerID}, ReturnRoute: app.ReturnRoute{Mode: app.ReturnToSource}, Route: route},
	}, route, app.ReturnRoute{Mode: app.ReturnToSource}, user.ID)
	if err != nil {
		t.Fatal(err)
	}
	readCall, _, _, _ := runtime.runToolPlan(context.Background(), session.ID, dispatch.Run.ID, toolPlan{
		Name: "files.read", Args: map[string]any{"path": "nas/笔记/notes.md"}, WorkflowID: app.WorkflowDocumentEdit,
		WorkflowNodeID: "document_locate_evidence", ScopeRevision: 1, Capability: app.ToolCapabilityDocumentRead,
	})
	definition, _ := runtime.tools.Definition(readCall.Tool)
	outcome, err := adaptWorkflowOutcome(definition, readCall)
	if err != nil {
		t.Fatal(err)
	}
	storedRun, _ := testGetRun(st, dispatch.Run.ID)
	if changed, err := applyWorkflowOutcome(&storedRun, outcome, dispatch.Profile.Assess(storedRun.Workflow, outcome)); err != nil || !changed {
		t.Fatalf("read did not activate the edit step: changed=%t err=%v", changed, err)
	}
	testSaveRun(st, storedRun)
	stageContext := dispatch.Profile.StageContext(storedRun.Workflow)
	if _, err := runtime.materializeActiveWorkflowTools(context.Background(), storedRun, runtime.workflowActorRef(storedRun), &stageContext); err != nil {
		t.Fatal(err)
	}
	editCall, editApproval, _, _ := runtime.runToolPlan(context.Background(), session.ID, storedRun.ID, toolPlan{
		Name: "text.replace_text",
		Args: map[string]any{
			"expected_replacements": 1,
			"replacements":          []any{map[string]any{"find": "Original reflection", "replace": "Improved reflection"}},
		},
		WorkflowID: app.WorkflowDocumentEdit, WorkflowNodeID: "document_edit", ScopeRevision: 1, Capability: app.ToolCapabilityDocumentEdit,
	})
	if editApproval == nil || editCall.Arguments["output_path"] != "nas/笔记/notes-2.md" {
		t.Fatalf("NAS edit did not wait for approval with the mirror output: status=%s err=%q result=%#v approval=%#v", editCall.Status, editCall.Error, editCall.Result, editApproval)
	}
	storedRun, _ = testGetRun(st, storedRun.ID)
	storedRun.State = "approval_pending"
	testSaveRun(st, storedRun)
	testSaveModelCall(st, app.ModelCall{ID: app.NewID("mcall"), SessionID: session.ID, RunID: storedRun.ID, Operation: "workflow_step_2", Status: "completed", StartedAt: time.Now().UTC()})
	resolved, err := st.ResolveApproval(t.Context(), editApproval.ID, app.ApprovalStatusApproved, "owner approved")
	if err != nil {
		t.Fatal(err)
	}
	if executed, err := runtime.ExecuteApprovedToolCall(context.Background(), resolved); err != nil || executed.Status != app.ToolCallStatusCompletedAfterApproval {
		t.Fatalf("approved edit did not execute: %#v %v", executed, err)
	}
	result, resumed, err := runtime.ResumeRunAfterApproval(context.Background(), session.ID, storedRun.ID)
	if err != nil || !resumed || result.WorkflowResult == nil || result.WorkflowResult.Status != app.WorkflowResultSucceeded {
		t.Fatalf("NAS edit did not complete: resumed=%t result=%#v err=%v", resumed, result, err)
	}

	// The NAS already had notes-2.md, so the result became notes-3.md.
	saved, err := os.ReadFile(filepath.Join(nasDir, "笔记", "notes-3.md"))
	if err != nil || string(saved) != "# Notes\nImproved reflection" {
		t.Fatalf("saved NAS result = %q, %v", saved, err)
	}
	for rel, want := range map[string]string{"笔记/notes.md": "# Notes\nOriginal reflection", "笔记/notes-2.md": "someone else's file"} {
		if data, err := os.ReadFile(filepath.Join(nasDir, filepath.FromSlash(rel))); err != nil || string(data) != want {
			t.Fatalf("existing NAS file %s changed to %q, %v", rel, data, err)
		}
	}
	parts := result.WorkflowResult.Content.Parts
	if len(parts) != 2 || parts[0].Kind != app.MessagePartFile || parts[1].Kind != app.MessagePartText ||
		!strings.Contains(parts[1].Text, "笔记/notes-3.md") {
		t.Fatalf("result reply did not name the NAS copy: %#v", parts)
	}
	// Rebuilding the reply does not upload again.
	again, err := runtime.workflowResultContent(t.Context(), result.Run, result.Run.Summary)
	if err != nil || len(again.Parts) != 2 || again.Parts[1].Text != parts[1].Text {
		t.Fatalf("rebuilt reply = %#v, %v", again.Parts, err)
	}
	if entries, _ := os.ReadDir(filepath.Join(nasDir, "笔记")); len(entries) != 3 {
		t.Fatalf("NAS folder has %d files after rebuilding the reply, want 3", len(entries))
	}
}
