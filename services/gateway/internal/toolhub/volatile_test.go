package toolhub

import (
	"testing"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/config"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
)

// TestToolDeduplicationFlagsAudit pins the evidence-gathering classification
// of every registered read: Idempotent and not Volatile means an identical
// repeat in one generation is a duplicate. A new read tool must be added
// here with a deliberate choice.
func TestToolDeduplicationFlagsAudit(t *testing.T) {
	cfg := config.Default()
	cfg.Tools.BrowserAutomation.Enabled = true
	hub := New(cfg, store.NewMemoryStore())
	deduplicated := map[string]bool{
		"document.outline": true, "document.read_range": true, "document.search": true, "document.summarize": true,
		"email.list": true, "files.read": true, "files.search": true, "images.inspect": true,
		"medicine.box.read": true, "medicine.drug_info": true, "memory.search": true, "observation.read": true,
		"pdf.extract_text": true, "reminders.list": true, "weather.lookup": true, "workspace.data.access": true,
		"web.search": true,
	}
	volatile := map[string]bool{
		"browser.assess_goal": true, "browser.finish": true, "browser.focus": true, "browser.request_user": true, "browser.list_tabs": true, "browser.navigate": true,
		"browser.open": true, "browser.read": true, "browser.screenshot": true, "browser.snapshot": true,
		"browser.status": true, "browser.validate_transition": true, "browser.visual_inspect": true, "browser.visual_locate": true, "browser.wait": true,
	}
	for _, definition := range hub.Definitions() {
		if definition.Risk != app.RiskRead || !definition.Idempotent {
			if definition.Volatile && definition.Risk != app.RiskRead {
				t.Fatalf("%s is volatile but not a read", definition.Name)
			}
			continue
		}
		switch {
		case volatile[definition.Name]:
			if !definition.Volatile {
				t.Fatalf("%s reads changing state and must be volatile", definition.Name)
			}
		case deduplicated[definition.Name]:
			if definition.Volatile {
				t.Fatalf("%s returns the same result for the same arguments and must stay deduplicated", definition.Name)
			}
		default:
			t.Fatalf("read tool %s has no deliberate deduplication classification", definition.Name)
		}
	}
}

func TestVolatileClassifiesStatusPollsByCapability(t *testing.T) {
	poll := app.ToolDefinition{Name: "localmind.query_current_task", Risk: app.RiskRead, Idempotent: true,
		Capabilities: []app.CapabilityDescriptor{{Name: app.ToolCapabilityLocalMindTaskStatus}}}
	if !volatileToolDefinition(poll) {
		t.Fatal("a LocalMind status poll must be volatile")
	}
	if volatileToolDefinition(app.ToolDefinition{Name: "mcd.cart.write", Risk: app.RiskReversible}) {
		t.Fatal("only reads can be volatile")
	}
}
