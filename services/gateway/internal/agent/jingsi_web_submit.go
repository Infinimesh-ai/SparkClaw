package agent

import (
	"context"
	"net/url"
	"strings"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/jingsiscope"
	toolbrowser "github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub/browser"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolspec"
)

// jingsiWebSubmit reports the control a page action of a JingSi task would
// submit with. Runs from any other ingress keep their own rule: the owner
// watches those, and submitting an ordinary form asks nothing.
func (r Runtime) jingsiWebSubmit(ctx context.Context, run app.AgentRun, tool string, args map[string]any) (toolbrowser.WebSubmit, bool, error) {
	switch tool {
	case toolspec.BrowserClick, toolspec.BrowserClickPoint, toolspec.BrowserType:
	default:
		return toolbrowser.WebSubmit{}, false, nil
	}
	if _, scoped := jingsiscope.ForRun(run); !scoped {
		return toolbrowser.WebSubmit{}, false, nil
	}
	calls, err := r.store.ListToolCalls(ctx, run.SessionID)
	if err != nil {
		return toolbrowser.WebSubmit{}, false, err
	}
	submit, ok := toolbrowser.SubmitsToWebsite(run, calls, tool, args)
	return submit, ok, nil
}

func (r Runtime) jingsiDeniesApproval(ctx context.Context, runID string) bool {
	run, ok, err := r.store.GetRun(ctx, runID)
	if err != nil || !ok {
		return true
	}
	grant, scoped := jingsiscope.ForRun(run)
	return scoped && grant.ApprovalPolicy == jingsiscope.ApprovalDeny
}

// webSubmitApprovalText names the control and the site of one submission.
func (r Runtime) webSubmitApprovalText(ctx context.Context, runID string, plan toolPlan) (summary, reason string) {
	control, site := "", ""
	if run, ok, err := r.store.GetRun(ctx, runID); err == nil && ok {
		if submit, ok, err := r.jingsiWebSubmit(ctx, run, plan.Name, plan.Args); err == nil && ok {
			control = submit.Control
			if parsed, err := url.Parse(submit.URL); err == nil {
				site = parsed.Hostname()
			}
		}
	}
	where := "在网页上"
	if site != "" {
		where = "在 " + site + " 上"
	}
	switch {
	case plan.Name == toolspec.BrowserType && control != "":
		summary = where + "填写“" + control + "”并提交"
	case plan.Name == toolspec.BrowserType:
		summary = where + "填写并提交"
	case control != "":
		summary = where + "点击“" + control + "”"
	default:
		summary = where + "点击一个没有名称的按钮"
	}
	reason = "这一步会向网站提交内容。只允许这一次，之后的提交会再次询问。"
	if text := strings.TrimSpace(workflowprofile.StringValue(plan.Args["text"])); plan.Name == toolspec.BrowserType && text != "" {
		reason = "填写内容：" + text + "\n" + reason
	}
	return summary, reason
}
