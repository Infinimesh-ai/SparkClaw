package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const validCapacityCatalog = `{
  "profiles": {
    "test": {
      "executable": true,
      "physical_models": {
        "chat": {"context_tokens": 4096, "thinking": "off", "vision_grid_px": 28},
        "embedding": {"context_tokens": 2048},
        "guard": {"context_tokens": 2048},
        "ocr": {"context_tokens": 4096}
      },
      "lanes": {
        "fast": {"physical_model":"chat","output_budgets":{"compact_structured":128,"workflow_structured":512,"answer":512,"vision_structured":256}},
        "deep": {"physical_model":"chat","output_budgets":{"workflow_structured":512,"answer":512}},
        "embedding": {"physical_model":"embedding","output_budgets":{}},
        "guard": {"physical_model":"guard","output_budgets":{"guard":64}},
        "ocr": {"physical_model":"ocr","output_budgets":{"ocr_document":1024}}
      }
    }
  }
}`

func TestRepositoryModelCapacityCatalogIsValid(t *testing.T) {
	if err := ValidateModelCapacityCatalog(repositoryCapacityCatalog()); err != nil {
		t.Fatal(err)
	}
}

func TestDefaultDoesNotLoadModelCapacity(t *testing.T) {
	t.Setenv("SPARKCLAW_MODEL_CAPACITY_CATALOG", filepath.Join(t.TempDir(), "missing.json"))

	cfg := Default()
	if cfg.Model.CapacityCatalog != defaultModelCapacityCatalog {
		t.Fatalf("default capacity catalog = %q", cfg.Model.CapacityCatalog)
	}
	for name, profile := range map[string]ModelProfile{
		"fast": cfg.Model.Fast, "deep": cfg.Model.Deep, "embedding": cfg.Model.Embedding, "guard": cfg.Model.Guard,
	} {
		if profile.ContextTokens != 0 || profile.CapacityPhysicalModel != "" || profile.OutputBudgets != nil {
			t.Fatalf("Default resolved %s capacity: %#v", name, profile)
		}
	}
}

func TestLoadReturnsMissingModelCapacityCatalogError(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing.json")
	t.Setenv("SPARKCLAW_MODEL_CAPACITY_CATALOG", missing)

	_, err := Load("")
	if err == nil || !strings.Contains(err.Error(), missing) {
		t.Fatalf("missing capacity catalog error = %v", err)
	}
}

func TestResolveDefaultIgnoresEnvironment(t *testing.T) {
	t.Setenv("SPARKCLAW_MODEL_CAPACITY_CATALOG", filepath.Join(t.TempDir(), "missing.json"))

	cfg, err := ResolveDefault(repositoryCapacityCatalog())
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Model.Fast.ContextTokens <= 0 || cfg.Model.Embedding.ContextTokens <= 0 {
		t.Fatalf("default capacity was not resolved: %#v", cfg.Model)
	}
}

func TestLoadResolvesCapacityCatalogRelativeToMainConfig(t *testing.T) {
	// Clear the package-wide catalog override so the JSON path is what resolves.
	t.Setenv("SPARKCLAW_MODEL_CAPACITY_CATALOG", "")
	directory := t.TempDir()
	catalogPath := filepath.Join(directory, defaultModelCapacityCatalog)
	if err := os.MkdirAll(filepath.Dir(catalogPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(catalogPath, []byte(validCapacityCatalog), 0o600); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(directory, "sparkclaw.json")
	raw := `{"model":{"capacity_profile":"test","capacity_catalog":"configs/model.profiles.json"}}`
	if err := os.WriteFile(configPath, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Model.CapacityCatalog != catalogPath || cfg.Model.Fast.ContextTokens != 4096 || cfg.Model.Embedding.ContextTokens != 2048 {
		t.Fatalf("relative capacity catalog was not applied after main config: %#v", cfg.Model)
	}
}

func TestModelCapacityCatalogRejectsInvalidFacts(t *testing.T) {
	tests := []struct {
		name    string
		old     string
		new     string
		message string
	}{
		{name: "zero physical context", old: `"chat": {"context_tokens": 4096,`, new: `"chat": {"context_tokens": 0,`, message: "context_tokens must be positive"},
		{name: "chat lane without thinking", old: `"thinking": "off", `, new: ``, message: "must set thinking for the fast lane"},
		{name: "unknown thinking", old: `"thinking": "off"`, new: `"thinking": "low"`, message: `thinking must be "off" or "on"`},
		{name: "chat lane without vision grid", old: `, "vision_grid_px": 28`, new: ``, message: "must set vision_grid_px for the fast lane"},
		{name: "missing required class", old: `,"answer":512`, new: ``, message: `missing output class "answer"`},
		{name: "zero class", old: `"guard":64`, new: `"guard":0`, message: `output class "guard" must be positive`},
		{name: "budget reaches context", old: `"ocr_document":1024`, new: `"ocr_document":4096`, message: "must be less than context_tokens"},
		{name: "unknown class", old: `"guard":64`, new: `"guard":64,"mystery":1`, message: `unknown output class "mystery"`},
		{name: "unknown lane", old: `"ocr": {"physical_model":"ocr","output_budgets":{"ocr_document":1024}}`, new: `"ocr": {"physical_model":"ocr","output_budgets":{"ocr_document":1024}},"other":{"physical_model":"chat","output_budgets":{}}`, message: `unknown lane "other"`},
		{name: "missing physical target", old: `"physical_model":"embedding"`, new: `"physical_model":"missing"`, message: "references missing physical model"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "catalog.json")
			raw := strings.Replace(validCapacityCatalog, test.old, test.new, 1)
			if raw == validCapacityCatalog {
				t.Fatalf("fixture replacement %q did not match", test.old)
			}
			if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := ValidateModelCapacityCatalog(path); err == nil || !strings.Contains(err.Error(), test.message) {
				t.Fatalf("validation error = %v, want %q", err, test.message)
			}
		})
	}
}

func TestLoadRejectsLegacyCapacityJSONAndNonExecutableProfile(t *testing.T) {
	legacyPath := filepath.Join(t.TempDir(), "legacy.json")
	if err := os.WriteFile(legacyPath, []byte(`{"model":{"fast":{"context_tokens":8192}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(legacyPath); err == nil || !strings.Contains(err.Error(), "is not allowed") {
		t.Fatalf("legacy JSON capacity error = %v", err)
	}

	profilePath := filepath.Join(t.TempDir(), "profile.json")
	if err := os.WriteFile(profilePath, []byte(`{"model":{"capacity_profile":"external-model","capacity_catalog":"`+repositoryCapacityCatalog()+`"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(profilePath); err == nil || !strings.Contains(err.Error(), "is not executable") {
		t.Fatalf("non-executable profile error = %v", err)
	}
}

func TestLoadWithoutCatalogOverrideResolvesDefaultRelativeToWorkingDirectory(t *testing.T) {
	t.Setenv("SPARKCLAW_MODEL_CAPACITY_CATALOG", "")

	_, err := Load("")
	expected, _ := filepath.Abs(defaultModelCapacityCatalog)
	if err == nil || !strings.Contains(err.Error(), expected) {
		t.Fatalf("Load without a catalog override should fail on the working-directory default %s, got %v", expected, err)
	}
	if _, err := ResolveDefault(""); err == nil {
		t.Fatal("ResolveDefault should require an explicit catalog path")
	}
}
