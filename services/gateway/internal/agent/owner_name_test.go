package agent

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/modelrouter"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/policy"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub"
)

const ownerNameLine = `The owner's current name is "张伟"`

func TestOwnerNameReachesTheWorkflowStepPrompt(t *testing.T) {
	for _, name := range []string{"", "张伟"} {
		admission, err := admitWithEstimatedTokens(workflowStepContextBuilderForTimezone(
			"写一封信", 1, nil, workflowprofile.StageContext{}, nil, provisionedWorkflowEvidence{}, agentContextSnapshot{OwnerName: name}, ""), 1<<20)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(admission.System, ownerNameLine) != (name != "") {
			t.Fatalf("name %q: system prompt = %q", name, admission.System)
		}
	}
}

func TestOwnerNameReachesTheFinalAnswerPrompt(t *testing.T) {
	prompts := make(chan string, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Messages []struct{ Role, Content string } `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&request)
		system := ""
		for _, message := range request.Messages {
			if message.Role == "system" {
				system += message.Content
			}
		}
		prompts <- system
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": "Done."}}}})
	}))
	defer server.Close()
	cfg := agentTestConfig()
	cfg.Workspaces.DefaultRoot = t.TempDir()
	cfg.Workspaces.Allowlist = []string{cfg.Workspaces.DefaultRoot}
	cfg.Model.Mock = true
	cfg.Model.Fast.BaseURL = server.URL
	st := store.NewMemoryStore()
	hub := toolhub.New(cfg, st)
	defer hub.Close()
	runtime := NewRuntime(st, hub, policy.New(cfg), modelrouter.New(cfg), nil)
	cfg.Model.Mock = false
	runtime.models = modelrouter.New(cfg)
	for _, name := range []string{"", "张伟"} {
		run := app.AgentRun{ID: app.NewID("run"), SessionID: "session", Workflow: scopedReadState(), MessageContext: &app.MessageRunContext{OwnerName: name}}
		if _, _, err := runtime.synthesizeWorkflowFinalAnswer(t.Context(), run, "写一封信", nil, nil, "fast", nil); err != nil {
			t.Fatal(err)
		}
		if system := <-prompts; strings.Contains(system, ownerNameLine) != (name != "") {
			t.Fatalf("name %q: system prompt = %q", name, system)
		}
	}
}
