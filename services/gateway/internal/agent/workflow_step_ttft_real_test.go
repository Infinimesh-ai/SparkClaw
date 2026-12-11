package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/configtest"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/modelrouter"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub"
)

// TestRenderRealWorkflowStepTTFTRequests renders production workflow step
// requests for the time-to-first-token acceptance of docs/qwen4-model-
// adjustment.md §4.1: one stage at the run observation hard cap, and one stage
// whose observation history is near a target token count followed by the
// same stage with one more observation appended. Counting uses the real
// tokenizer of SPARKCLAW_FAST_BASE_URL; requests are written as JSON for a
// streaming client to time.
func TestRenderRealWorkflowStepTTFTRequests(t *testing.T) {
	outDir := os.Getenv("SPARKCLAW_RENDER_STEP_TTFT_DIR")
	if outDir == "" {
		t.Skip("set SPARKCLAW_RENDER_STEP_TTFT_DIR, SPARKCLAW_FAST_BASE_URL and SPARKCLAW_FAST_MODEL to render real step requests")
	}
	cfg := configtest.MustLoadProfile(os.Getenv("SPARKCLAW_MODEL_CAPACITY_PROFILE"))
	cfg.Model.Mock = false
	cfg.Model.Fast.BaseURL, cfg.Model.Deep.BaseURL = os.Getenv("SPARKCLAW_FAST_BASE_URL"), os.Getenv("SPARKCLAW_FAST_BASE_URL")
	cfg.Model.Fast.Model, cfg.Model.Deep.Model = os.Getenv("SPARKCLAW_FAST_MODEL"), os.Getenv("SPARKCLAW_FAST_MODEL")
	st := store.NewMemoryStore()
	hub := toolhub.New(cfg, st)
	defer hub.Close()
	runtime := Runtime{store: st, models: modelrouter.New(cfg), tools: hub}

	corpus := ttftCorpus(t)
	tool, ok := hub.Definition("files.read")
	if !ok {
		t.Fatal("files.read is not registered")
	}
	visible := []app.ToolDefinition{tool}
	stage := workflowprofile.StageContext{
		TaskType: "workflow_step", EvidenceNeed: "tool", ToolMode: "visible_tools", RequiresToolEvidence: true,
		EstimatedRisk: app.RiskRead, ModelLaneHint: "fast", Reason: "Read the requested files and finish when the evidence answers the goal.",
		WorkflowID: app.WorkflowDocumentRead, WorkflowNodeID: "document_read", ScopeRevision: 1, FinalizedByModel: true,
	}
	run := mcRun(stage.WorkflowID, "")
	task := workflowStepModelTask(run, stage)
	ctx := withWorkflowStageClock(context.Background(), time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC))
	summaryBytes := cfg.ObservationSummaryBytes()
	sized := func(index, size int) workflowprofile.Observation {
		return ttftObservation(corpus, index, size, summaryBytes)
	}
	observation := func(index int) workflowprofile.Observation { return sized(index, summaryBytes/2) }
	goal := "读取 notes 目录下的全部分卷，汇总每一卷提到的设计取舍。"
	evidence, snapshot := provisionedWorkflowEvidence{}, agentContextSnapshot{}
	render := func(name string, step int, observations []workflowprofile.Observation) int {
		goal := goal
		if strings.HasPrefix(name, "append") || name == "probe" {
			// A different goal keeps the pair's prefix apart from the limit
			// request, so the first of the pair is measured cold.
			goal = "读取 notes 目录下的全部分卷，列出每一卷提到的风险。"
		}
		system, user, _, err := runtime.admitWorkflowStepPromptWithProjection(ctx, "session_ttft", "run_ttft", step, task, goal,
			observations, stage, visible, evidence, snapshot, "Asia/Shanghai")
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		tokens, err := runtime.models.CountTaskChatInput(ctx, task, system, user)
		if err != nil {
			t.Fatal(err)
		}
		options := workflowStepChatOptionsFor(visible, false)
		raw, _ := json.Marshal(map[string]any{
			"name": name, "tokens": tokens, "system": system, "user": user,
			"schema_name": options.StrictJSONSchema.Name, "schema": options.StrictJSONSchema.Schema,
		})
		if err := os.WriteFile(filepath.Join(outDir, name+".json"), raw, 0o644); err != nil {
			t.Fatal(err)
		}
		t.Logf("%s: step=%d observations=%d tokens=%d", name, step, len(observations), tokens)
		return tokens
	}
	_, maximum := cfg.RunObservationBudget()
	observations := []workflowprofile.Observation{}
	for workflowprofile.ObservationsBytes(append(observations, observation(len(observations)))) <= maximum {
		observations = append(observations, observation(len(observations)))
	}
	render("limit_observations", len(observations)+1, observations)
	// At every share limit together: observations at the run hard cap, provisioned
	// evidence at the stage evidence share, and a full history share.
	evidence = provisionedWorkflowEvidence{Text: strings.ToValidUTF8(corpus[len(corpus)/2:][:cfg.StageEvidenceBytes(cfg.Model.Fast)], "")}
	runes := runtime.contextMessageRunes()
	for index := 0; index < defaultContextMessageLimit; index++ {
		text := []rune(corpus[(index*104729)%(len(corpus)/2):])
		snapshot.Messages = append(snapshot.Messages, app.Message{Role: []string{"user", "assistant"}[index%2], Content: string(text[:min(len(text), runes)])})
	}
	snapshot.MessageRunes = runes
	render("limit", len(observations)+1, observations)
	evidence, snapshot = provisionedWorkflowEvidence{}, agentContextSnapshot{}

	// The pair is sized in bytes; the streaming client reports the real
	// token count of each request.
	targetBytes := 300000
	if value := os.Getenv("SPARKCLAW_STEP_TTFT_TARGET_BYTES"); value != "" {
		fmt.Sscan(value, &targetBytes)
	}
	history := []workflowprofile.Observation{}
	for workflowprofile.ObservationsBytes(history) < targetBytes {
		history = append(history, observation(len(history)))
	}
	render("append_before", len(history)+1, history)
	appended := append(append([]workflowprofile.Observation(nil), history...), sized(len(history), 6000))
	render("append_after", len(appended)+1, appended)
}

func ttftObservation(corpus string, index, size, summaryBytes int) workflowprofile.Observation {
	chunk := corpus[(index*7919)%len(corpus):]
	chunk = strings.ToValidUTF8(chunk[:min(len(chunk), size)], "")
	call := app.ToolCall{
		ID: fmt.Sprintf("call_%03d", index), Tool: "files.read", Risk: app.RiskRead, Status: app.ToolCallStatusCompleted,
		Arguments: map[string]any{"path": fmt.Sprintf("notes/part-%03d.md", index)},
	}
	text := adaptToolResult(toolResultAdapterInput{Call: call, Output: map[string]any{
		"path": call.Arguments["path"], "content": chunk, "bytes": len(chunk), "truncated": false,
	}, MaxBytes: summaryBytes})
	return workflowprofile.Observation{Text: text}
}

// ttftCorpus joins the repository's Chinese design documents as realistic
// observation text.
func ttftCorpus(t *testing.T) string {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join("..", "..", "..", "..", "zh-cn", "docs", "*.md"))
	if err != nil || len(paths) == 0 {
		t.Fatalf("no corpus: %v", err)
	}
	sort.Strings(paths)
	var builder strings.Builder
	for _, path := range paths {
		raw, err := os.ReadFile(path)
		if err == nil {
			builder.Write(raw)
		}
		if builder.Len() > 4<<20 {
			break
		}
	}
	return strings.ToValidUTF8(builder.String(), "")
}
