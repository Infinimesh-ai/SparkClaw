package agent

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	documentworkflow "github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/documents"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/configtest"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/modelrouter"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/policy"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/storetest"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolspec"
)

// Real end-to-end acceptance of P2 iteration nodes (docs/qwen4-model-
// adjustment.md section 6): a 6-file summary and a 5-page mail count through
// routing, the iteration node and final synthesis on the configured model.
func newRealIterationRuntime(t *testing.T) (Runtime, *store.MemoryStore, app.Session, *toolhub.ToolHub) {
	t.Helper()
	return newRealModelRuntime(t, "SPARKCLAW_RUN_REAL_ITERATION")
}

// newRealModelRuntime is an isolated runtime on the configured real model;
// the test is skipped unless gate is 1.
func newRealModelRuntime(t *testing.T, gate string) (Runtime, *store.MemoryStore, app.Session, *toolhub.ToolHub) {
	t.Helper()
	if os.Getenv(gate) != "1" {
		t.Skipf("set %s=1 with SPARKCLAW_MODEL_CAPACITY_PROFILE, SPARKCLAW_FAST_BASE_URL and SPARKCLAW_FAST_MODEL", gate)
	}
	cfg := configtest.MustLoadProfile(os.Getenv("SPARKCLAW_MODEL_CAPACITY_PROFILE"))
	cfg.Model.Mock = false
	cfg.Model.Fast.BaseURL, cfg.Model.Deep.BaseURL = os.Getenv("SPARKCLAW_FAST_BASE_URL"), os.Getenv("SPARKCLAW_FAST_BASE_URL")
	cfg.Model.Fast.Model, cfg.Model.Deep.Model = os.Getenv("SPARKCLAW_FAST_MODEL"), os.Getenv("SPARKCLAW_FAST_MODEL")
	root := t.TempDir()
	cfg.Workspaces.DefaultRoot, cfg.Workspaces.Allowlist = root, []string{root}
	cfg.Storage.TraceDir = filepath.Join(root, ".sparkclaw", "traces")
	cfg.Storage.ArtifactDir = filepath.Join(root, ".sparkclaw", "artifacts")
	st := store.NewMemoryStore()
	session := storetest.MustCreateSessionWithScope(t, st, "real iteration", app.DefaultOwnerID, root, "web", false)
	tools := toolhub.New(cfg, st)
	t.Cleanup(func() { _ = tools.Close() })
	runtime := NewRuntime(st, tools, policy.New(cfg), modelrouter.New(cfg), nil)
	return runtime, st, session, tools
}

func TestRealIterationSixFileSummary(t *testing.T) {
	runtime, st, session, _ := newRealIterationRuntime(t)
	files := []struct{ name, owner, code, risk string }{
		{"alpha.md", "王芳", "K-101", "供应商交期推迟两周"},
		{"beta.md", "李强", "K-202", "测试环境数据库容量不足"},
		{"gamma.txt", "赵敏", "K-303", "第三方支付接口费率上调"},
		{"delta.md", "陈杰", "K-404", "移动端崩溃率升至 1.8%"},
		{"epsilon.md", "刘洋", "K-505", "两名后端工程师下月离职"},
		{"zeta.txt", "孙丽", "K-606", "数据合规审计尚未排期"},
	}
	for index, file := range files {
		body := fmt.Sprintf("# 项目周报 %d\n\n项目编号：%s\n负责人：%s\n\n## 本周进展\n完成了第 %d 阶段的联调，整体进度正常。\n\n## 主要风险\n%s。\n", index+1, file.code, file.owner, index+1, file.risk)
		if err := os.WriteFile(filepath.Join(session.WorkspaceRoot, file.name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	result, err := runtime.HandleMessage(t.Context(), session.ID, "请分别总结 alpha.md、beta.md、gamma.txt、delta.md、epsilon.md 和 zeta.txt 这 6 份周报，每份写出项目编号、负责人和主要风险。")
	if err != nil {
		t.Fatal(err)
	}
	if result.RouteDecision == nil || len(result.RouteDecision.Slots.TargetRefs) != 6 {
		t.Fatalf("six files should be grounded: %#v", result.RouteDecision)
	}
	workflow := result.Run.Workflow
	if workflow == nil || workflow.Status != app.WorkflowStatusSucceeded {
		t.Fatalf("workflow did not succeed: %#v", workflow)
	}
	it := workflow.Nodes[documentworkflow.DocumentReadNodeID].Iteration
	succeeded := 0
	for _, item := range it.Items {
		if item.Status == app.IterationItemSucceeded {
			succeeded++
		}
	}
	reads := 0
	for _, call := range testListToolCalls(st, session.ID) {
		if call.RunID == result.Run.ID {
			reads++
		}
	}
	t.Logf("answer:\n%s", result.Message.Content)
	t.Logf("items=%d succeeded=%d tool_calls=%d", len(it.Items), succeeded, reads)
	if succeeded != 6 || reads != 6 {
		t.Fatalf("each file should be read exactly once: succeeded=%d calls=%d", succeeded, reads)
	}
	for _, file := range files {
		if !strings.Contains(result.Message.Content, file.code) || !strings.Contains(result.Message.Content, file.owner) {
			t.Errorf("answer misses %s (%s, %s)", file.name, file.code, file.owner)
		}
	}
}

func TestRealIterationFivePageMailCount(t *testing.T) {
	runtime, st, session, tools := newRealIterationRuntime(t)
	lister := &pagedEmailLister{total: 95}
	tools.WithEmailLister(lister)
	result, err := runtime.HandleMessage(t.Context(), session.ID, "我一共收到过几封 alice@example.com 发来的邮件？")
	if err != nil {
		t.Fatal(err)
	}
	if result.RouteDecision == nil || len(result.RouteDecision.CapabilityPath) < 2 || result.RouteDecision.CapabilityPath[1] != app.CapabilityEmailQuery {
		t.Fatalf("mail count should route to email.query: %#v", result.RouteDecision)
	}
	calls := 0
	for _, call := range testListToolCalls(st, session.ID) {
		if call.RunID == result.Run.ID && call.Tool == toolspec.EmailList {
			calls++
		}
	}
	t.Logf("answer: %s", result.Message.Content)
	t.Logf("requests: %q", lister.requests)
	if len(lister.requests) != 5 || calls != 5 {
		t.Fatalf("five pages should be read once each: requests=%q calls=%d", lister.requests, calls)
	}
	if !strings.Contains(lister.requests[0], "alice") {
		t.Fatalf("the model should filter by the sender: %q", lister.requests[0])
	}
	if !strings.Contains(result.Message.Content, "95") {
		t.Fatalf("the answer should carry the runtime count 95: %s", result.Message.Content)
	}
}
