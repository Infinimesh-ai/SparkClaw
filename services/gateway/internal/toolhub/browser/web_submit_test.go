package browser

import (
	"testing"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

func TestSubmitsToWebsite(t *testing.T) {
	control := func(ref, role, name string) any {
		return map[string]any{"ref": ref, "role": role, "accessible_name": name, "enabled": true, "visible": true}
	}
	run := app.AgentRun{ID: "run", Workflow: &app.WorkflowState{Plan: app.WorkflowPlan{ProfileID: app.WorkflowBrowserInteraction}}}
	snapshot := app.ToolCall{ID: "snap", RunID: "run", Tool: "browser.snapshot", Status: app.ToolCallStatusCompleted, Result: map[string]any{"snapshot": map[string]any{
		"snapshot_id": "s1", "page_id": "p", "url": "https://example.com/",
		"controls": []any{
			control("submit", "button", "提交"), control("english", "button", "Sign up"), control("link", "link", "关于我们"), control("next", "button", "下一步"),
			control("go", "button", "Go"), control("icon", "button", ""), control("send", "button", "发送"), control("agree", "checkbox", "我同意条款"),
			control("name", "textbox", "姓名"), control("query", "searchbox", "关键词"), control("find", "textbox", "搜索商品"), control("password", "textbox", "密码"),
			control("look", "button", "Lookbook"),
		},
	}}}
	filled := func(role, name string) app.ToolCall {
		return app.ToolCall{ID: "fill", RunID: "run", Tool: "browser.type", Status: app.ToolCallStatusCompleted,
			Result: map[string]any{"output": "", "role": role, "accessible_name": name}}
	}
	for name, test := range map[string]struct {
		tool, ref string
		submit    any
		calls     []app.ToolCall
		want      bool
	}{
		"submit button":              {tool: "browser.click", ref: "submit", want: true},
		"english submit":             {tool: "browser.click", ref: "english", want: true},
		"part of a word":             {tool: "browser.click", ref: "look"},
		"link":                       {tool: "browser.click", ref: "link"},
		"next after a fill":          {tool: "browser.click", ref: "next", calls: []app.ToolCall{filled("textbox", "姓名")}},
		"unknown button":             {tool: "browser.click", ref: "go"},
		"unknown button after fill":  {tool: "browser.click", ref: "go", calls: []app.ToolCall{filled("textbox", "姓名")}, want: true},
		"unknown button after query": {tool: "browser.click", ref: "go", calls: []app.ToolCall{filled("searchbox", "关键词")}},
		"unnamed button":             {tool: "browser.click", ref: "icon", want: true},
		"handed to the owner":        {tool: "browser.click", ref: "send"},
		"agreement":                  {tool: "browser.click", ref: "agree", want: true},
		"focus a field":              {tool: "browser.click", ref: "name"},
		"unknown control":            {tool: "browser.click", ref: "missing", want: true},
		"typing":                     {tool: "browser.type", ref: "name"},
		"typing and Enter":           {tool: "browser.type", ref: "name", submit: true, want: true},
		"search and Enter":           {tool: "browser.type", ref: "query", submit: true},
		"named search and Enter":     {tool: "browser.type", ref: "find", submit: true},
		"password and Enter":         {tool: "browser.type", ref: "password", submit: true},
		"point without a location":   {tool: "browser.click_point", want: true},
	} {
		args := map[string]any{"snapshot_id": "s1", "uid": test.ref, "submit": test.submit}
		if _, got := SubmitsToWebsite(run, append([]app.ToolCall{snapshot}, test.calls...), test.tool, args); got != test.want {
			t.Errorf("%s: submits = %t, want %t", name, got, test.want)
		}
	}
	// Outside the step loop nothing hands an irreversible click to the owner.
	if _, got := SubmitsToWebsite(app.AgentRun{ID: "run"}, []app.ToolCall{snapshot}, "browser.click", map[string]any{"snapshot_id": "s1", "uid": "send"}); !got {
		t.Error("an irreversible click outside the step loop must ask")
	}
}
