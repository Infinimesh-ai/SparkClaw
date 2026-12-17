package agent

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

// A whole-deck rewrite at the slide bound is one model step: its arguments
// must fit the output budget, and the edit must reach every slide.
func TestRealPPTXWholeDeckRewrite(t *testing.T) {
	runtime, st, session, hub := newRealModelRuntime(t, "SPARKCLAW_RUN_REAL_PPTX_DECK")
	const script = `
import sys
from pptx import Presentation
from pptx.util import Inches, Pt
topics = ["项目背景", "目标用户", "市场规模", "产品功能", "技术架构", "实施计划", "团队分工", "预算安排", "风险分析", "运营策略", "里程碑", "总结展望"]
prs = Presentation()
for i, topic in enumerate(topics, 1):
    s = prs.slides.add_slide(prs.slide_layouts[1])
    s.shapes.title.text = "%d. %s" % (i, topic)
    tf = s.placeholders[1].text_frame
    lines = ["%s这块我们大概弄了有%d个方面的东西，后面还会再接着弄" % (topic, i + 2), "主要的事情都已经差不多了，剩下的就是跟大家再对一对", "编号X%02d的那个事情要在%d月之前搞定，不然后面会比较麻烦" % (i, i), "如果大家觉得有啥问题，随时过来说一声就行"]
    tf.text = lines[0]
    for line in lines[1:]:
        tf.add_paragraph().text = line
    for p in tf.paragraphs:
        for r in p.runs:
            r.font.size = Pt(18)
prs.save(sys.argv[1])
`
	if out, err := exec.Command("python3", "-c", script, filepath.Join(session.WorkspaceRoot, "plan.pptx")).CombinedOutput(); err != nil {
		t.Fatalf("create deck: %v\n%s", err, out)
	}
	started := time.Now()
	result, err := runtime.HandleMessage(t.Context(), session.ID, "把 plan.pptx 整份演示文稿的正文改写成正式、简洁的商务语言，每一页都要改，编号和月份保持不变，标题不动。")
	for attempt := 0; err == nil && len(result.Approvals) > 0 && attempt < 4; attempt++ {
		for _, approval := range result.Approvals {
			resolved, e := st.ResolveApproval(t.Context(), approval.ID, app.ApprovalStatusApproved, "isolated fixture")
			if e != nil {
				t.Fatal(e)
			}
			if _, e = runtime.ExecuteApprovedToolCall(t.Context(), resolved); e != nil {
				t.Fatal(e)
			}
		}
		result, _, err = runtime.ResumeRunAfterApproval(t.Context(), session.ID, result.Run.ID)
	}
	calls, _ := st.ListModelCalls(t.Context(), session.ID, result.Run.ID)
	for _, call := range calls {
		t.Logf("model call %s: prompt=%d output=%d took=%s err=%q", call.Operation, call.PromptTokens, call.ResponseTokens, (time.Duration(call.LatencyMS) * time.Millisecond).Round(time.Second), call.Error)
	}
	t.Logf("took %s state=%s answer=%q", time.Since(started).Round(time.Second), result.Run.State, result.Message.Content)
	if err != nil {
		t.Fatal(err)
	}
	output := ""
	for _, call := range testListToolCalls(st, session.ID) {
		t.Logf("tool %s %s", call.Tool, call.Status)
		if call.Tool == "pptx.update_deck" && call.Status.Completed() {
			output, _ = call.Arguments["output_path"].(string)
		}
	}
	if output == "" {
		t.Fatal("no deck update succeeded")
	}
	read, err := hub.Execute(t.Context(), "files.read", map[string]any{"path": output}, session.ID, "check")
	if err != nil {
		t.Fatal(err)
	}
	content, _ := read.Output.(map[string]any)["content"].(string)
	for _, casual := range []string{"这块我们大概弄了", "说一声就行", "会比较麻烦"} {
		if n := strings.Count(content, casual); n > 0 {
			t.Errorf("%d slides keep %q", n, casual)
		}
	}
	for i := 1; i <= 12; i++ {
		if code := "X" + string(rune('0'+i/10)) + string(rune('0'+i%10)); !strings.Contains(content, code) {
			t.Errorf("the rewrite lost %s", code)
		}
	}
}
