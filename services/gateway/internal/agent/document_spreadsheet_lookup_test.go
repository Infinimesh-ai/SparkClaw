package agent

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	documentworkflow "github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/documents"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/config"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/configtest"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/modelrouter"
)

func TestSpreadsheetLookupKeepsTitleAndRelatedValues(t *testing.T) {
	runSpreadsheetLookup(t, "")
}

func TestRealSpreadsheetLookupKeepsTitleAndRelatedValues(t *testing.T) {
	endpoint := os.Getenv("SPARKCLAW_DOCUMENT_LOOKUP_MODEL_URL")
	if endpoint == "" {
		t.Skip("set SPARKCLAW_DOCUMENT_LOOKUP_MODEL_URL to qualify the real model")
	}
	runSpreadsheetLookup(t, endpoint)
}

func runSpreadsheetLookup(t *testing.T, endpoint string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	var customize func(*testRuntimeConfig)
	if endpoint != "" {
		// Use the same declared capacity as the product, not the small mock
		// profile. Routing remains deterministic; only reading/finalizing calls
		// use the requested real model against this disposable source.
		t.Setenv("SPARKCLAW_MODEL_CAPACITY_PROFILE", "sparkclaw-product-v1")
		t.Setenv("SPARKCLAW_MODEL_CAPACITY_CATALOG", configtest.RepositoryCapacityCatalog())
		t.Setenv("SPARKCLAW_FAST_BASE_URL", endpoint)
		t.Setenv("SPARKCLAW_DEEP_BASE_URL", endpoint)
		live, err := config.Load(filepath.Join("..", "..", "..", "..", "configs", "sparkclaw.default.json"))
		if err != nil {
			t.Fatal(err)
		}
		customize = func(c *testRuntimeConfig) { c.config.Model = live.Model; c.config.Model.Mock = true }
	}
	runtime, st, session, closeRuntime := newWorkflowE2ERuntime(t, customize)
	defer closeRuntime()
	const name = "2023级 第二课堂学分情况（未在表格中的同学无第二课堂学分，含竞赛实践和志愿服务补充说明）.xlsx"
	const person = "林晓测试"
	script := `const ExcelJS=require('exceljs');(async()=>{
const w=new ExcelJS.Workbook(),s=w.addWorksheet('sheet1');
s.addRow(['学号','姓名','性别','项目获得总分值','学院','年级','班级']);
for(let r=2;r<=328;r++)s.addRow(['id'+r,r===42?'林晓测试':'同学'+r,'',r===42?6:r%10,'测试学院','2023','一班']);
await w.xlsx.writeFile(process.argv[1]);})().catch(e=>{console.error(e);process.exit(1)});`
	if out, err := exec.CommandContext(ctx, "node", "-e", script, filepath.Join(session.WorkspaceRoot, name)).CombinedOutput(); err != nil {
		t.Fatalf("create fixture: %v %s", err, out)
	}
	search, err := runtime.tools.Execute(ctx, "document.search", map[string]any{"path": name, "structure_version": 2, "keywords": []any{person}}, session.ID, "fixture")
	if err != nil {
		t.Fatal(err)
	}
	output, _ := workflowprofile.AnyMap(search.Output)
	hit, _ := workflowprofile.AnyMap(workflowprofile.AnySlice(output["hits"])[0])
	parent := workflowprofile.StringValue(hit["parent_node_id"])
	var steps, finals atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		if strings.HasSuffix(request.URL.Path, "/tokenize") {
			_ = json.NewEncoder(w).Encode(map[string]any{"count": 100})
			return
		}
		var body struct {
			Messages []struct {
				Content string `json:"content"`
			} `json:"messages"`
		}
		if err := json.NewDecoder(request.Body).Decode(&body); err != nil || len(body.Messages) == 0 {
			http.Error(w, "invalid model request", 400)
			return
		}
		prompt := body.Messages[len(body.Messages)-1].Content
		response := person + "的二课学分是6，表中列名为项目获得总分值。"
		if strings.Contains(prompt, "WORKFLOW_STEP_REQUEST") && strings.Contains(prompt, "Gathering rounds completed in this node: ") {
			// Revision 13 judges the evidence after the round is read.
			response = `{"type":"final","status":"sufficient","missing":[]}`
		} else if strings.Contains(prompt, "WORKFLOW_STEP_REQUEST") {
			tool, args := "document.search", map[string]any{"keywords": []string{person}, "task_mode": "targeted", "scope_reason": "Locate the student's record."}
			if steps.Add(1) > 1 {
				if !strings.Contains(prompt, parent) || !strings.Contains(prompt, "parent_node_id") {
					t.Error("search context handle did not reach the selecting model")
				}
				tool, args = "document.read_range", map[string]any{"node_ids": []string{parent}, "task_mode": "targeted", "scope_extent": "selected_range", "scope_reason": "Read the identified row, related value and column headers."}
			}
			raw, _ := json.Marshal(map[string]any{"type": "action", "tool": tool, "arguments": args})
			response = string(raw)
		} else {
			finals.Add(1)
			for _, want := range []string{name, person, "项目获得总分值", "cell[D42]", "6"} {
				if !strings.Contains(prompt, want) {
					t.Errorf("final model did not receive %q", want)
				}
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": response}}}})
	}))
	defer server.Close()
	if endpoint == "" {
		endpoint = server.URL
	}
	goal := "告诉我" + person + "的二课学分是多少"
	message, err := st.AddMessage(ctx, app.Message{ID: app.NewID("message"), SessionID: session.ID, Role: "user", Content: goal, Attachments: []app.MessageAttachment{{Name: name, RelPath: name}}, CreatedAt: time.Now().UTC()})
	if err != nil {
		t.Fatal(err)
	}
	routing, err := runtime.routeIntentWithRequest(ctx, session.ID, message.ID, goal, []app.MessagePart{{Kind: app.MessagePartFile, Name: name, Resource: &app.ResourceRef{Kind: "workspace_file", Ref: name}}}, nil, app.MessageSourceWeb)
	if err != nil {
		t.Fatal(err)
	}
	route := routing.Route
	profile := documentworkflow.ReadProfile{}
	intent, plan, err := profile.Resolve(route, message.ID)
	if err != nil {
		t.Fatal(err)
	}
	freezeWorkflowGatherCaps(&plan, runtime.profiles.capacity)
	workflow := newWorkflowState(route, app.ReturnRoute{Mode: app.ReturnToSource}, intent, plan)
	if err := prepareWorkflowState(profile, workflow); err != nil {
		t.Fatal(err)
	}
	run, err := st.SaveRun(ctx, app.AgentRun{ID: app.NewID("run"), SessionID: session.ID, State: "running", StartedAt: time.Now().UTC(), Workflow: workflow})
	if err != nil {
		t.Fatal(err)
	}
	cfg := runtime.tools.Config()
	cfg.Model.Mock = false
	cfg.Model.Fast.BaseURL, cfg.Model.Deep.BaseURL = endpoint, endpoint
	runtime.models = modelrouter.New(cfg)
	result, handled, err := runtime.resumeMatchedWorkflow(ctx, run, goal, nil, "test.spreadsheet_lookup")
	if err != nil || !handled || result.Run.Workflow.Status != app.WorkflowStatusSucceeded {
		audits, _ := st.ListAudit(ctx, session.ID)
		for _, event := range audits {
			if strings.Contains(event.Type, "fail") || strings.Contains(event.Type, "error") {
				t.Logf("audit %s: %v", event.Type, event.Fields)
			}
		}
		for _, call := range testListModelCalls(st, session.ID, run.ID) {
			t.Logf("model operation=%s error=%s", call.Operation, call.Error)
		}
		t.Fatalf("lookup: %v %v %+v", handled, err, result.Run)
	}
	calls, err := st.ListToolCalls(ctx, session.ID)
	if err != nil {
		t.Fatal(err)
	}
	projection := buildWorkflowFinalEvidenceProjection(result.Run, calls, nil, nil).ModelPayload()
	for _, want := range []string{name, person, "项目获得总分值", "cell[D42]"} {
		if !strings.Contains(projection, want) {
			t.Errorf("acquired final evidence is missing %q", want)
		}
	}
	if !strings.Contains(result.Message.Content, "6") || strings.Contains(result.Message.Content, "无法") {
		t.Fatalf("answer missed the acquired value: %s", result.Message.Content)
	}
	if endpoint == server.URL && (steps.Load() != 2 || finals.Load() != 1) {
		t.Fatalf("unexpected model calls: %d/%d", steps.Load(), finals.Load())
	}
	t.Logf("answer: %s", result.Message.Content)
}
