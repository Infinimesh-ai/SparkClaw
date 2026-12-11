package ratchet

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A fixture tree with one clean case of every ratchet; each planted file
// must raise exactly the ratchet it violates.
var ratchetFixture = map[string]string{
	"internal/agent/core.go": `package agent

import "github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"

var _ = workflowprofile.Shared
`,
	"internal/agent/workflowprofile/profile.go": `package workflowprofile

type Shared struct{}
type BrowserOnly struct{}

type Host interface {
	A()
	B()
}
`,
	"internal/agent/browser/b.go": `package browser

import "github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"

var _ = workflowprofile.Shared{}
var _ = workflowprofile.BrowserOnly{}
`,
	"internal/agent/documents/d.go": `package documents

import wp "github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"

var _ = wp.Shared{}
`,
	"internal/toolhub/core/core.go": `package core

type Host interface{ C() }
`,
	"internal/toolhub/toolhub.go": `package toolhub
`,
}

func TestRatchetMeasurementCatchesPlantedViolations(t *testing.T) {
	base := measureFixture(t, nil)
	for key, want := range map[string]int{
		"workflowprofile.single_domain_symbols": 1, "core.workflowprofile_aliases": 0,
		"interface.largest_methods": 2, "interface.over_8_methods": 0, "files.over_1000_lines": 0,
		"domain_named_files.agent": 0, "domain_named_files.toolhub": 0,
		"shared_layer.domain_imports": 0, "lines.agent/browser": 6,
	} {
		if base.values[key] != want {
			t.Fatalf("fixture %s = %d, want %d (%v)", key, base.values[key], want, base.details[key])
		}
	}
	long := "package agent\n" + strings.Repeat("\n", 1000)
	wide := "package core\n\ntype Wide interface {\n\tHost\n"
	for i := 0; i < 9; i++ {
		wide += "\tM" + string(rune('A'+i)) + "()\n"
	}
	wide += "}\n"
	for name, plant := range map[string]struct {
		files map[string]string
		rises []string
	}{
		"G1 lines": {
			files: map[string]string{"internal/agent/browser/more.go": "package browser\n\nvar more = 1\n"},
			rises: []string{"lines.agent", "lines.agent/browser"},
		},
		"G2 single-domain symbol": {
			files: map[string]string{"internal/agent/documents/e.go": "package documents\n\nimport \"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile\"\n\nvar _ workflowprofile.DocumentsOnly\n"},
			rises: []string{"workflowprofile.single_domain_symbols", "lines.agent", "lines.agent/documents"},
		},
		"G3 core alias": {
			files: map[string]string{"internal/agent/alias.go": "package agent\n\nimport \"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile\"\n\nvar shared = workflowprofile.Shared\n\ntype host = workflowprofile.Host\n"},
			rises: []string{"core.workflowprofile_aliases", "lines.agent", "lines.agent/."},
		},
		"G4 wide interface": {
			files: map[string]string{"internal/toolhub/core/wide.go": wide},
			rises: []string{"interface.largest_methods", "interface.over_8_methods", "lines.toolhub", "lines.toolhub/core"},
		},
		"G4 long file": {
			files: map[string]string{"internal/agent/long.go": long},
			rises: []string{"files.over_1000_lines", "lines.agent", "lines.agent/."},
		},
		"G5 domain-named file": {
			files: map[string]string{
				"internal/agent/browser_handoff.go": "package agent\n",
				"internal/toolhub/email_send.go":    "package toolhub\n",
				"internal/agent/domains_browser.go": "package agent\n",
			},
			rises: []string{"domain_named_files.agent", "domain_named_files.toolhub", "lines.agent", "lines.agent/.", "lines.toolhub", "lines.toolhub/."},
		},
		"G6 shared layer imports a domain": {
			files: map[string]string{
				"internal/agent/workflowprofile/payload.go": "package workflowprofile\n\nimport _ \"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub/browser\"\n",
				"internal/toolhub/core/x.go":                "package core\n\nimport _ \"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/browser\"\n",
			},
			rises: []string{"shared_layer.domain_imports", "lines.agent", "lines.agent/workflowprofile", "lines.toolhub", "lines.toolhub/core"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			planted := measureFixture(t, plant.files)
			rose := map[string]bool{}
			for _, key := range unionKeys(base.values, planted.values) {
				if planted.values[key] > base.values[key] {
					rose[key] = true
				}
			}
			for _, key := range plant.rises {
				if !rose[key] {
					t.Errorf("planted violation did not raise %s: %d -> %d", key, base.values[key], planted.values[key])
				}
				delete(rose, key)
			}
			if len(rose) > 0 {
				t.Errorf("planted violation raised unrelated ratchets: %v", rose)
			}
		})
	}
}

func measureFixture(t *testing.T, extra map[string]string) measurement {
	t.Helper()
	root := t.TempDir()
	for _, files := range []map[string]string{ratchetFixture, extra} {
		for path, content := range files {
			full := filepath.Join(root, filepath.FromSlash(path))
			if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	m, err := measure(filepath.Join(root, "internal"), root)
	if err != nil {
		t.Fatal(err)
	}
	return m
}
