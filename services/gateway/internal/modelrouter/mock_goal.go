package modelrouter

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// mockModelErrorSentinel makes the mock router fail the call, so tests
// can exercise "模型暂时不可用" paths.
const mockModelErrorSentinel = "MOCK_MODEL_ERROR"

var errMockModel = errors.New("mock model unavailable")

// mockIncompleteSentinel makes the mock router report output cut off at
// the budget (finish_reason=length).
const mockIncompleteSentinel = "MOCK_MODEL_INCOMPLETE"


// mockGoalSearchPlan returns one query for the first need (or the title)
// unless the owner text or brief injects MOCK_GOAL_QUERIES:<json array of
// strings>.
func mockGoalSearchPlan(user string) string {
	var request struct {
		Title     string `json:"title"`
		Brief     string `json:"brief"`
		OwnerText string `json:"owner_text"`
		Needs     []struct {
			ItemID string `json:"item_id"`
		} `json:"needs"`
	}
	_ = json.Unmarshal([]byte(user), &request)
	itemID := ""
	if len(request.Needs) > 0 {
		itemID = request.Needs[0].ItemID
	}
	queries := []map[string]string{}
	injected := ""
	for _, text := range []string{request.OwnerText, request.Brief} {
		if injected = mockInjectedResponse(text, "MOCK_GOAL_QUERIES:"); injected != "" {
			break
		}
	}
	if injected != "" {
		var list []string
		_ = json.Unmarshal([]byte(injected), &list)
		for _, q := range list {
			queries = append(queries, map[string]string{"query": q, "item_id": itemID})
		}
	} else {
		queries = append(queries, map[string]string{"query": request.Title, "item_id": itemID})
	}
	raw, _ := json.Marshal(map[string]any{"fetch": len(queries) > 0, "reason": "mock plan", "queries": queries})
	return string(raw)
}

type mockGoalRequest struct {
	Operation string `json:"operation"`
	Review    string `json:"review"`
	Language  string `json:"language"`
	OwnerText string `json:"owner_text"`
	Answer    string `json:"answer"`
	Question  *struct {
		ID     string `json:"id"`
		Kind   string `json:"kind"`
		Text   string `json:"text"`
		ItemID string `json:"item_id"`
	} `json:"question"`
	Goal struct {
		Title      string `json:"title"`
		Brief      string `json:"brief"`
		Kind       string `json:"kind"`
		WatchItems []struct {
			ID     string `json:"id"`
			Name   string `json:"name"`
			Source string `json:"source"`
			Stale  bool   `json:"stale"`
		} `json:"watch_items"`
	} `json:"goal"`
	Records      []map[string]any    `json:"records"`
	Conversation []map[string]string `json:"conversation"`
}

func mockGoalEmpty(zh bool) map[string]any {
	pick := func(chinese, english string) string {
		if zh {
			return chinese
		}
		return english
	}
	requirements := func() map[string]any {
		return map[string]any{"title": "", "brief": "", "done_criteria": "", "change_boundaries": false, "boundaries": []any{}, "report_style": "",
			"change_focus_rules": false, "focus_rules": []any{}, "change_cadence": false, "cadence": map[string]any{"kind": "", "n": 0, "weekdays": []any{}, "time": ""}}
	}
	return map[string]any{
		"goal_name": "", "reply": pick("好的。", "OK."),
		"requirements": requirements(), "watch_items": []any{},
		"plan":          map[string]any{"change": false, "stages": []any{}, "current_actions": []any{}},
		"status":        map[string]any{"headline": "", "summary": "", "metrics": []any{}, "has_progress": false, "progress": map[string]any{"current": 0, "target": 0, "unit": "", "label": ""}, "focus_hits": []any{}},
		"asks":          []any{},
		"decisions_add": []any{},
		"answered":      []any{},
		"record":        map[string]any{"outcome": "unchanged", "headline": "", "summary": "", "body": "", "metrics": []any{}, "files": []any{}},
		"digest":        map[string]any{"period_from": "", "period_to": "", "summary": "", "progress": "", "patterns": []any{}, "body": ""},
		"notes":         map[string]any{"add": []any{}, "supersede": []any{}, "verify": []any{}},
		"survey":        map[string]any{"title": "", "questions": []any{}},
		"ready":         false, "ongoing": false,
	}
}

// mockGoalWorkflow returns a GoalDocUpdate for the requested operation, or
// the response injected with MOCK_GOAL_RESPONSE:<json> in the owner text
// or brief.
func mockGoalWorkflow(user string) string {
	var request mockGoalRequest
	_ = json.Unmarshal([]byte(user), &request)
	for _, text := range []string{request.OwnerText, request.Goal.Brief} {
		if injected := mockInjectedResponse(text, "MOCK_GOAL_RESPONSE:"); injected != "" {
			return injected
		}
		if strings.Contains(text, "MOCK_GOAL_MODEL_ERROR") {
			return mockModelErrorSentinel
		}
		if strings.Contains(text, "MOCK_GOAL_INCOMPLETE") {
			return mockIncompleteSentinel
		}
	}
	zh := request.Language != "en"
	pick := func(chinese, english string) string {
		if zh {
			return chinese
		}
		return english
	}
	out := mockGoalEmpty(zh)
	switch request.Operation {
	case "update":
		headline := pick(request.Goal.Title+"：今日有新变化", request.Goal.Title+": changed today")
		values, asks := []any{}, []any{}
		for _, w := range request.Goal.WatchItems {
			switch {
			case w.Source == "external" && w.Stale:
				values = append(values, map[string]any{"id": w.ID, "op": "upsert", "name": "", "need": "", "source": "", "freshness": "", "value": "3,200",
					"target_value": 0, "target_unit": "", "target_period": "", "focus_rule": ""})
			case w.Source == "user" && w.Stale:
				asks = append(asks, map[string]any{"item_id": w.ID, "text": pick(w.Name+"现在是多少？", "What is "+w.Name+" now?"), "options": []any{}})
			}
		}
		outcome := "changed"
		if len(asks) > 0 && len(values) == 0 {
			outcome = "awaiting"
		}
		out["reply"] = headline
		out["watch_items"] = values
		out["asks"] = asks
		status := out["status"].(map[string]any)
		status["headline"] = headline
		status["summary"] = pick("根据今天的搜索结果整理。", "Summarised from today's search.")
		status["metrics"] = []any{map[string]any{"label": pick("指数", "Index"), "value": "3,200", "trend": "up"}}
		// Every mock check produces one 产出物.
		files := []any{map[string]any{"title": pick("今日数据", "Today's figures"), "media_type": "text/csv", "content": "label,value\n" + pick("指数", "Index") + ",3200\n"}}
		out["record"] = map[string]any{"outcome": outcome, "headline": headline, "summary": "", "body": "## " + headline, "metrics": []any{map[string]any{"label": pick("指数", "Index"), "value": "3,200", "trend": "up"}}, "files": files}
	case "create":
		answered := len(request.Conversation) > 1
		if !answered {
			out["reply"] = pick("先确认几件事：\n1. 关注范围？\n2. 多久跟进一次？", "A few questions:\n1. Scope?\n2. How often?")
			out["survey"] = map[string]any{"title": "", "questions": []any{
				map[string]any{"id": "scope", "title": pick("关注范围？", "Scope?"), "kind": "choice", "multi": false,
					"options": []any{map[string]any{"value": "broad", "label": pick("大盘", "Broad")}, map[string]any{"value": "narrow", "label": pick("个股", "Single stocks")}}},
				map[string]any{"id": "cadence", "title": pick("多久跟进一次？", "How often?"), "kind": "cadence", "multi": false, "options": []any{}},
			}}
		} else {
			out["ready"], out["ongoing"] = true, true
			out["goal_name"] = request.Goal.Title
			out["reply"] = pick("设置好了，点「开始跟进」。", "All set. Tap Start.")
			req := out["requirements"].(map[string]any)
			req["title"] = request.Goal.Title
			req["brief"] = pick("每天汇总：", "Daily summary: ") + request.Goal.Title
			req["change_boundaries"], req["boundaries"] = true, []any{pick("静思仅整理信息，从不交易、购买、发送或为房主预订任何内容", "JingSi never trades for the owner")}
			req["report_style"] = pick("简短汇报", "Short report")
			if len(request.Goal.WatchItems) == 0 {
				out["watch_items"] = []any{map[string]any{"id": "", "op": "upsert", "name": mockOr(request.Goal.Title, "goal"), "need": pick("最新的", "Latest ") + mockOr(request.Goal.Title, "goal"),
					"source": "external", "freshness": "", "value": "", "target_value": 0, "target_unit": "", "target_period": "", "focus_rule": ""}}
			}
		}
	case "answer":
		if q := request.Question; q != nil && q.Kind == "ask" {
			out["watch_items"] = []any{map[string]any{"id": q.ItemID, "op": "upsert", "name": "", "need": "", "source": "", "freshness": "", "value": request.Answer,
				"target_value": 0, "target_unit": "", "target_period": "", "focus_rule": ""}}
			headline := pick("已记录："+request.Answer, "Recorded: "+request.Answer)
			out["status"].(map[string]any)["headline"] = headline
			out["record"] = map[string]any{"outcome": "changed", "headline": headline, "summary": "", "body": "## " + headline, "metrics": []any{}, "files": []any{}}
			out["reply"] = headline
		}
	case "review":
		summary := pick(fmt.Sprintf("阶段总结：共 %d 条记录", len(request.Records)), fmt.Sprintf("Summary of %d records", len(request.Records)))
		out["reply"] = summary
		out["digest"] = map[string]any{"period_from": "2026-12-01", "period_to": "2026-12-07", "summary": summary, "progress": "", "patterns": []any{}, "body": "## " + summary}
	case "discuss", "note":
		if text := strings.TrimSpace(request.OwnerText); strings.HasPrefix(text, "记住") || strings.HasPrefix(strings.ToLower(text), "remember") {
			out["notes"].(map[string]any)["add"] = []any{map[string]any{"text": text, "kind": "fact"}}
		}
		for _, m := range request.Conversation {
			if request.Operation == "note" && m["role"] == "user" && strings.HasPrefix(m["content"], "记住") {
				notes := out["notes"].(map[string]any)
				notes["add"] = append(notes["add"].([]any), map[string]any{"text": m["content"], "kind": "preference"})
			}
		}
	}
	raw, _ := json.Marshal(out)
	return string(raw)
}

// mockGoalMigrate splits a version 3 goal: a plan goal asks the owner, a
// track goal watches its title.
func mockGoalMigrate(user string) string {
	var request mockGoalRequest
	_ = json.Unmarshal([]byte(user), &request)
	if strings.Contains(request.Goal.Brief, "MOCK_GOAL_MODEL_ERROR") {
		return mockModelErrorSentinel
	}
	if injected := mockInjectedResponse(request.Goal.Brief, "MOCK_GOAL_MIGRATE_RESPONSE:"); injected != "" {
		return injected
	}
	zh := request.Language != "en"
	out := mockGoalEmpty(zh)
	source := "external"
	if request.Goal.Kind == "plan" {
		source = "user"
	}
	out["watch_items"] = []any{map[string]any{"id": "", "op": "upsert", "name": mockOr(request.Goal.Title, "goal"), "need": mockOr(request.Goal.Brief, request.Goal.Title), "source": source,
		"freshness": "", "value": "", "target_value": 0, "target_unit": "", "target_period": "", "focus_rule": ""}}
	req := out["requirements"].(map[string]any)
	req["change_boundaries"], req["boundaries"] = true, []any{"静思仅整理信息，从不交易、购买、发送或为房主预订任何内容"}
	req["report_style"] = "简短汇报"
	raw, _ := json.Marshal(out)
	return string(raw)
}

func mockOr(v, fallback string) string {
	if strings.TrimSpace(v) == "" {
		return fallback
	}
	return v
}
