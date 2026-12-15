package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/modelcapacity"
)

func writeRuntimeBudgetConfig(t *testing.T, runtime map[string]any) string {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"runtime": runtime})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestRuntimeBudgetReadsStageAndRunKeys(t *testing.T) {
	cfg, err := Load(writeRuntimeBudgetConfig(t, map[string]any{
		"workflow_stage_evidence_max_bytes":         6400,
		"workflow_stage_max_duration_seconds":       90,
		"workflow_stage_max_no_progress_actions":    5,
		"workflow_stage_max_observation_reads":      2,
		"workflow_run_max_duration_seconds":         600,
		"workflow_run_max_tool_calls":               12,
		"workflow_run_observation_compaction_bytes": 24000,
		"workflow_run_max_observation_bytes":        32000,
		"workflow_run_max_repeated_tool_calls":      4,
	}))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Runtime.StageMaxDurationSeconds != 90 || cfg.Runtime.StageMaxNoProgressActions != 5 || cfg.Runtime.StageMaxObservationReads != 2 {
		t.Fatalf("workflow_stage_* keys were not applied: %#v", cfg.Runtime)
	}
	if cfg.Runtime.StageEvidenceMaxBytes != 6400 {
		t.Fatalf("workflow stage evidence budget was not applied: %#v", cfg.Runtime)
	}
	if cfg.Runtime.RunMaxDurationSeconds != 600 || cfg.Runtime.RunMaxToolCalls != 12 ||
		cfg.Runtime.RunObservationCompactionBytes != 24000 ||
		cfg.Runtime.RunMaxObservationBytes != 32000 || cfg.Runtime.RunMaxRepeatedToolCalls != 4 {
		t.Fatalf("workflow_run_* keys were not applied: %#v", cfg.Runtime)
	}
}

func TestRuntimeBudgetKeepsDefaultsForUnsetKeys(t *testing.T) {
	cfg, err := Load(writeRuntimeBudgetConfig(t, map[string]any{
		"workflow_stage_max_duration_seconds": 90,
	}))
	if err != nil {
		t.Fatal(err)
	}
	defaults := Default().Runtime
	if cfg.Runtime.StageMaxNoProgressActions != defaults.StageMaxNoProgressActions ||
		cfg.Runtime.StageEvidenceMaxBytes != defaults.StageEvidenceMaxBytes ||
		cfg.Runtime.StageMaxObservationReads != defaults.StageMaxObservationReads ||
		cfg.Runtime.RunMaxDurationSeconds != defaults.RunMaxDurationSeconds ||
		cfg.Runtime.RunMaxToolCalls != defaults.RunMaxToolCalls ||
		cfg.Runtime.RunObservationCompactionBytes != defaults.RunObservationCompactionBytes ||
		cfg.Runtime.RunMaxObservationBytes != defaults.RunMaxObservationBytes ||
		cfg.Runtime.RunMaxRepeatedToolCalls != defaults.RunMaxRepeatedToolCalls {
		t.Fatalf("unset budgets should keep defaults: %#v", cfg.Runtime)
	}
}

func TestRuntimeBudgetExplicitMaximumIsACeilingBelowTheShare(t *testing.T) {
	cfg, err := Load(writeRuntimeBudgetConfig(t, map[string]any{
		"workflow_run_max_observation_bytes": 24000,
	}))
	if err != nil {
		t.Fatal(err)
	}
	compaction, maximum := cfg.RunObservationBudget()
	if cfg.Runtime.RunMaxObservationBytes != 24000 || maximum != 24000 || compaction <= 0 || compaction >= maximum {
		t.Fatalf("legacy maximum did not cap the derived budget: compaction=%d maximum=%d runtime=%#v", compaction, maximum, cfg.Runtime)
	}
}

func TestRunObservationBudgetIsAShareOfTheWorkflowWindow(t *testing.T) {
	cfg := Default()
	cfg.Model.Fast.ContextTokens, cfg.Model.Deep.ContextTokens = 262144, 262144
	cfg.Model.Fast.OutputBudgets = map[modelcapacity.OutputBudgetClass]int{modelcapacity.OutputWorkflowStructured: 8192}
	cfg.Model.Deep.OutputBudgets = cfg.Model.Fast.OutputBudgets
	cfg.Runtime.RunMaxObservationBytes, cfg.Runtime.RunObservationCompactionBytes = 0, 0
	compaction, maximum := cfg.RunObservationBudget()
	window := (262144 - 8192) * ContentBytesPerToken
	if compaction != window*15/100/ContentBytesPerToken*ContentBytesPerToken || maximum != window*30/100/ContentBytesPerToken*ContentBytesPerToken {
		t.Fatalf("budget = %d/%d, want 15%%/30%% of %d", compaction, maximum, window)
	}
	if summary := cfg.ObservationSummaryBytes(); summary != cfg.StageEvidenceBytes(cfg.Model.Fast)/4 {
		t.Fatalf("observation summary = %d", summary)
	}
}

func TestRuntimeBudgetRejectsExplicitCompactionAtHardMaximum(t *testing.T) {
	_, err := Load(writeRuntimeBudgetConfig(t, map[string]any{
		"workflow_run_observation_compaction_bytes": 32000,
		"workflow_run_max_observation_bytes":        32000,
	}))
	if err == nil || !strings.Contains(err.Error(), "workflow_run_observation_compaction_bytes") {
		t.Fatalf("invalid explicit compaction threshold was accepted: %v", err)
	}
}

func TestRuntimeStageEvidenceEnvOverride(t *testing.T) {
	t.Setenv("SPARKCLAW_WORKFLOW_STAGE_EVIDENCE_MAX_BYTES", "7200")
	cfg, err := Load(writeRuntimeBudgetConfig(t, map[string]any{}))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Runtime.StageEvidenceMaxBytes != 7200 {
		t.Fatalf("stage evidence env override was not applied: %#v", cfg.Runtime)
	}
}

func TestQwen4ProfileCarriesThePerImagePixelLimit(t *testing.T) {
	cfg := Default()
	cfg.Model.CapacityCatalog = filepath.Join("..", "..", "..", "..", "configs", "model.profiles.json")
	cfg.Model.CapacityProfile = "sparkclaw-product-qwen4-v1"
	if err := applySelectedModelCapacity(&cfg, ""); err != nil {
		t.Fatal(err)
	}
	if cfg.Model.Fast.VisionMaxPixels != 4194304 || cfg.Model.Deep.VisionMaxPixels != 4194304 {
		t.Fatalf("vision_max_pixels = %d/%d", cfg.Model.Fast.VisionMaxPixels, cfg.Model.Deep.VisionMaxPixels)
	}
}

// The screenshot fallback is on by default: a profile that does not state a
// point space answers in image pixels, and only {"kind":"none"} turns it off.
func TestVisionPointSpaceDefaultsToImagePixels(t *testing.T) {
	catalog := filepath.Join("..", "..", "..", "..", "configs", "model.profiles.json")
	resolve := func(path, profile string) VisionPointSpace {
		t.Helper()
		cfg := Default()
		cfg.Model.CapacityCatalog = path
		cfg.Model.CapacityProfile = profile
		if err := applySelectedModelCapacity(&cfg, ""); err != nil {
			t.Fatal(err)
		}
		return cfg.Model.Fast.VisionPoints
	}
	if got := resolve(catalog, "sparkclaw-product-v1"); got != (VisionPointSpace{Kind: VisionPointsImagePixels}) || !got.Enabled() {
		t.Fatalf("a profile without a point space must default to image pixels: %#v", got)
	}
	if got := resolve(catalog, "sparkclaw-product-qwen4-v1"); got != (VisionPointSpace{Kind: VisionPointsNormalized, Scale: 1000}) {
		t.Fatalf("a stated point space must be kept: %#v", got)
	}
	raw, err := os.ReadFile(catalog)
	if err != nil {
		t.Fatal(err)
	}
	var root map[string]any
	if err := json.Unmarshal(raw, &root); err != nil {
		t.Fatal(err)
	}
	profile := root["profiles"].(map[string]any)["sparkclaw-product-v1"].(map[string]any)
	lanes := profile["lanes"].(map[string]any)
	fast := lanes["fast"].(map[string]any)["physical_model"].(string)
	profile["physical_models"].(map[string]any)[fast].(map[string]any)["vision_point_space"] = map[string]any{"kind": "none"}
	edited, _ := json.Marshal(root)
	path := filepath.Join(t.TempDir(), "model.profiles.json")
	if err := os.WriteFile(path, edited, 0o600); err != nil {
		t.Fatal(err)
	}
	if got := resolve(path, "sparkclaw-product-v1"); got.Enabled() {
		t.Fatalf("kind none must turn point grounding off: %#v", got)
	}
}
