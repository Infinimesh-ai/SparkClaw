package documents_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/config"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/modelrouter"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub/documents/pptxvisual"
)

// pptxVisualRealCase is one labelled page. Expect lists the issue classes that
// describe its defect; an empty list marks a page without one.
type pptxVisualRealCase struct {
	ID      string   `json:"id"`
	Path    string   `json:"path"`
	Slide   int      `json:"slide"`
	Shapes  []int    `json:"shapes"`
	Expect  []string `json:"expect"`
	Request string   `json:"request"`
}

type pptxVisualRealRunner struct {
	service interface {
		pptxvisual.PPTXVisualQARunner
		pptxvisual.PPTXVisualRepairPlanner
	}
	cfg     config.PPTXVisualQAAdapterConfig
	Reviews []map[string]any `json:"reviews"`
	Plans   []map[string]any `json:"plans"`
	found   [][]string
}

func (r *pptxVisualRealRunner) Assess(ctx context.Context, request pptxvisual.PPTXVisualQARequest) (pptxvisual.PPTXVisualQAResult, error) {
	started := time.Now()
	result, err := r.service.Assess(ctx, request)
	record := map[string]any{"elapsed_ms": time.Since(started).Milliseconds()}
	classes := []string{}
	if err != nil {
		record["error"] = err.Error()
	} else {
		report := pptxvisual.BuildPPTXVisualReport(result, r.cfg)
		for _, issue := range report.Issues {
			classes = append(classes, issue.Class)
		}
		record["issues"], record["assessment"], record["facts"] = report.Issues, result.Pages[0].Assessment, result.Pages[0].Diagnostics.Facts
	}
	r.Reviews, r.found = append(r.Reviews, record), append(r.found, classes)
	return result, err
}

func (r *pptxVisualRealRunner) PlanRepair(ctx context.Context, request pptxvisual.PPTXVisualRepairRequest) (pptxvisual.PPTXVisualRepairPlan, modelrouter.ChatResult, error) {
	plan, chat, err := r.service.PlanRepair(ctx, request)
	record := map[string]any{"plan": plan, "issues": request.Issues, "authority": request.Authority.Class}
	if err != nil {
		record["error"] = err.Error()
	} else if invalid := pptxvisual.ValidatePPTXVisualRepairPlan(plan, request, r.cfg.RepairQualifiedOperations); invalid != nil {
		record["rejected"] = invalid.Error()
	}
	r.Plans = append(r.Plans, record)
	return plan, chat, err
}

// TestPPTXVisualRealModel runs the visual review and repair of labelled pages
// with the configured model and renderer. It reports every page and fails only
// when a review does not run: what the model finds is a measurement. Set
// SPARKCLAW_PPTX_VISUAL_REAL_CONFIG, _CASES and _OUTPUT (a new directory).
func TestPPTXVisualRealModel(t *testing.T) {
	configPath := os.Getenv("SPARKCLAW_PPTX_VISUAL_REAL_CONFIG")
	if configPath == "" {
		t.Skip("set SPARKCLAW_PPTX_VISUAL_REAL_CONFIG to review pages with a real model")
	}
	cfg, err := config.Load(configPath)
	if err != nil {
		t.Fatal(err)
	}
	visual := &cfg.Adapters.PPTXVisualQA
	visual.Phase = "warning"
	visual.RepairQualifiedClasses = app.PPTXVisualIssueClasses()
	visual.RepairQualifiedOperations = app.PPTXVisualRepairOperationNames()
	raw, err := os.ReadFile(os.Getenv("SPARKCLAW_PPTX_VISUAL_REAL_CASES"))
	if err != nil {
		t.Fatal(err)
	}
	var cases []pptxVisualRealCase
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	output := os.Getenv("SPARKCLAW_PPTX_VISUAL_REAL_OUTPUT")
	if err := os.Mkdir(output, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, test := range cases {
		t.Run(test.ID, func(t *testing.T) {
			service := pptxvisual.NewPPTXVisualQAService(*visual, modelrouter.New(cfg), runPPTXSlideModule)
			runner := &pptxVisualRealRunner{service: service, cfg: *visual}
			state := store.NewMemoryStore()
			run := app.AgentRun{ID: "run", SessionID: "session", Workflow: &app.WorkflowState{}}
			run.Workflow.Route.Slots.Query = test.Request
			if _, err := state.SaveRun(t.Context(), run); err != nil {
				t.Fatal(err)
			}
			hub := New(cfg, state)
			hub.WithPPTXVisualQA(runner)
			started := time.Now()
			prepared, err := preparePPTXVisualCandidate(hub, t.Context(), test.Path, "update_slide", t.TempDir(), "session", "run", []int{test.Slide}, map[int][]int{test.Slide: test.Shapes}, nil)
			if err != nil {
				t.Fatalf("visual preparation failed: %v", err)
			}
			final, err := os.ReadFile(prepared.CandidatePath)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(output, test.ID+".pptx"), final, 0o600); err != nil {
				t.Fatal(err)
			}
			record, _ := json.MarshalIndent(map[string]any{"case": test, "runner": runner, "attempts": prepared.Attempts, "final": prepared.Report.Issues}, "", " ")
			if err := os.WriteFile(filepath.Join(output, test.ID+".json"), record, 0o600); err != nil {
				t.Fatal(err)
			}
			first := runner.found[0]
			detected := len(test.Expect) == 0 && len(first) == 0
			for _, class := range test.Expect {
				detected = detected || slices.Contains(first, class)
			}
			last := prepared.Attempts[len(prepared.Attempts)-1]
			t.Logf("detected=%t expect=%v found=%v plans=%d stop=%q code=%q elapsed=%s", detected, test.Expect, runner.found, len(runner.Plans), last.StopReason, last.FailureCode, time.Since(started).Round(time.Second))
			for _, review := range runner.Reviews {
				if review["error"] != nil {
					t.Errorf("review failed: %v", review["error"])
				}
			}
		})
	}
}
