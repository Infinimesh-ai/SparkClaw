package modelrouter

import (
	"encoding/json"
	"errors"
	"strings"
)

// mockModelErrorSentinel makes the mock router fail the call, so tests
// can exercise "模型暂时不可用" paths.
const mockModelErrorSentinel = "MOCK_MODEL_ERROR"

var errMockModel = errors.New("mock model unavailable")

// mockGoalSearchPlan returns one query unless the owner text or brief
// injects MOCK_GOAL_QUERIES:<json array>.
func mockGoalSearchPlan(user string) string {
	var request struct {
		Title     string `json:"title"`
		Brief     string `json:"brief"`
		OwnerText string `json:"owner_text"`
	}
	_ = json.Unmarshal([]byte(user), &request)
	for _, text := range []string{request.OwnerText, request.Brief} {
		if injected := mockInjectedResponse(text, "MOCK_GOAL_QUERIES:"); injected != "" {
			return `{"queries":` + injected + `}`
		}
	}
	raw, _ := json.Marshal(map[string]any{"queries": []string{request.Title}})
	return string(raw)
}

// mockGoalWorkflow returns a GoalDocUpdate for the requested operation, or
// the response injected with MOCK_GOAL_RESPONSE:<json> in the owner text
// or brief.
func mockGoalWorkflow(user string) string {
	var request struct {
		Operation string `json:"operation"`
		Language  string `json:"language"`
		OwnerText string `json:"owner_text"`
		Goal      struct {
			Title string `json:"title"`
			Brief string `json:"brief"`
			Kind  string `json:"kind"`
		} `json:"goal"`
		Conversation []map[string]string `json:"conversation"`
	}
	_ = json.Unmarshal([]byte(user), &request)
	for _, text := range []string{request.OwnerText, request.Goal.Brief} {
		if injected := mockInjectedResponse(text, "MOCK_GOAL_RESPONSE:"); injected != "" {
			return injected
		}
		if strings.Contains(text, "MOCK_GOAL_MODEL_ERROR") {
			return mockModelErrorSentinel
		}
	}
	zh := request.Language != "en"
	pick := func(chinese, english string) string {
		if zh {
			return chinese
		}
		return english
	}
	out := map[string]any{
		"reply": pick("好的。", "OK."), "write_status": false,
		"status":       map[string]any{"headline": "", "summary": "", "metrics": []any{}, "has_progress": false, "progress": map[string]any{"current": 0, "target": 0, "unit": "", "label": ""}, "next_steps": []any{}, "actions": []any{}, "needs_input": false, "focus_hits": []any{}},
		"write_record": false,
		"record":       map[string]any{"outcome": "unchanged", "headline": "", "summary": "", "body": "", "metrics": []any{}},
		"notes_add":    []any{},
		"settings":     map[string]any{"title": "", "brief": "", "daily_time": "", "change_focus_rules": false, "focus_rules": []any{}},
		"survey":       map[string]any{"title": "", "questions": []any{}},
		"ready":        false,
	}
	switch request.Operation {
	case "update":
		headline := pick(request.Goal.Title+"：今日有新变化", request.Goal.Title+": changed today")
		out["reply"] = headline
		out["write_status"] = true
		out["status"].(map[string]any)["headline"] = headline
		out["status"].(map[string]any)["summary"] = pick("根据今天的搜索结果整理。", "Summarised from today's search.")
		out["status"].(map[string]any)["metrics"] = []any{map[string]any{"label": pick("指数", "Index"), "value": "3,200", "trend": "up"}}
		out["write_record"] = true
		// Every mock check produces one 产出物.
		files := []any{map[string]any{"title": pick("今日数据", "Today's figures"), "media_type": "text/csv", "content": "label,value\n" + pick("指数", "Index") + ",3200\n"}}
		out["record"] = map[string]any{"outcome": "changed", "headline": headline, "summary": "", "body": "## " + headline, "metrics": []any{map[string]any{"label": pick("指数", "Index"), "value": "3,200", "trend": "up"}}, "files": files}
	case "create":
		answered := len(request.Conversation) > 1
		if !answered {
			out["reply"] = pick("先确认几件事：\n1. 关注范围？", "A few questions:\n1. Scope?")
			out["survey"] = map[string]any{"title": "", "questions": []any{map[string]any{"id": "scope", "title": pick("关注范围？", "Scope?"), "multi": false, "options": []any{map[string]any{"value": "broad", "label": pick("大盘", "Broad")}, map[string]any{"value": "narrow", "label": pick("个股", "Single stocks")}}}}}
		} else {
			out["ready"] = true
			out["reply"] = pick("设置好了，点「开始跟进」。", "All set. Tap Start.")
			out["settings"] = map[string]any{"title": request.Goal.Title, "brief": pick("每天汇总：", "Daily summary: ") + request.Goal.Title, "daily_time": "", "change_focus_rules": false, "focus_rules": []any{}}
		}
	case "discuss", "note":
		if text := strings.TrimSpace(request.OwnerText); strings.HasPrefix(text, "记住") || strings.HasPrefix(strings.ToLower(text), "remember") {
			out["notes_add"] = []any{text}
		}
		for _, m := range request.Conversation {
			if request.Operation == "note" && m["role"] == "user" && strings.HasPrefix(m["content"], "记住") {
				out["notes_add"] = append(out["notes_add"].([]any), m["content"])
			}
		}
	}
	raw, _ := json.Marshal(out)
	return string(raw)
}
