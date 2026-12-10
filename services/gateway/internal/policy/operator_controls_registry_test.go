package policy_test

import (
	"testing"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/config"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/policy"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub"
)

// Each owner switch governs exactly the registered tools that declare it,
// whatever their names (E3). The table covers every tool the hub exposes.
func TestOperatorSwitchesFollowRegistryMetadata(t *testing.T) {
	cfg := config.Default()
	cfg.MCDSelection.Enabled = true
	cfg.MCDSelection.CartEnabled = true
	cfg.MCDSelection.PurchaseEnabled = true
	hub := toolhub.New(cfg, store.NewMemoryStore())
	definitions := hub.Definitions()
	if len(definitions) == 0 {
		t.Fatal("no registered tools")
	}
	off := false
	switches := []struct {
		control app.OperatorControl
		set     func(*config.OperatorToolControls)
	}{
		{app.OperatorControlWebAccess, func(c *config.OperatorToolControls) { c.WebAccess = &off }},
		{app.OperatorControlWorkspaceFiles, func(c *config.OperatorToolControls) { c.WorkspaceFiles = &off }},
		{app.OperatorControlShellCommands, func(c *config.OperatorToolControls) { c.ShellCommands = &off }},
		{app.OperatorControlExternalActions, func(c *config.OperatorToolControls) { c.ExternalActions = "block" }},
	}
	for _, sw := range switches {
		t.Run(string(sw.control), func(t *testing.T) {
			switched := cfg
			sw.set(&switched.Security.OperatorControls)
			engine := policy.New(switched)
			for _, definition := range definitions {
				blocked := !engine.MayExpose(definition).Allowed
				if want := definition.HasOperatorControl(sw.control); blocked != want {
					t.Errorf("%s: blocked=%v, want %v", definition.Name, blocked, want)
				}
			}
		})
	}
	// The tools named in the 2026-12-09 review are now under the file switch.
	for _, name := range []string{"pdf.extract_text", "text.replace_text", "document.read_range", "images.inspect"} {
		definition, ok := hub.Definition(name)
		if ok && !definition.HasOperatorControl(app.OperatorControlWorkspaceFiles) {
			t.Errorf("%s is not governed by the workspace-files switch", name)
		}
	}
}
