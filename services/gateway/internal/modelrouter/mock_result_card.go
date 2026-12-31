package modelrouter

import (
	"encoding/json"
	"strings"
)

// mockResultCard files as one fact what the request said, or nothing for a
// request that says MOCK_NO_ARCHIVE.
func mockResultCard(user string) string {
	var request struct {
		Task   string `json:"task"`
		Answer string `json:"answer"`
	}
	_ = json.Unmarshal([]byte(user), &request)
	statement := []rune(strings.TrimSpace(request.Task))
	statement = statement[:min(len(statement), 200)]
	title := statement[:min(len(statement), 40)]
	raw, _ := json.Marshal(map[string]any{
		"title": string(title), "summary": request.Answer, "archive": !strings.Contains(request.Task, "MOCK_NO_ARCHIVE"),
		"items": []any{map[string]any{"kind": "fact", "statement": "用户提到：" + string(statement), "origin": "owner", "subject": "", "occurred_at": "", "sources": []int{}}},
	})
	return string(raw)
}
