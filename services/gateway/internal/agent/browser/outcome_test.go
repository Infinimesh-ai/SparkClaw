package browser

import (
	"testing"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

func TestBrowserSessionGenerationSurvivesJSONNumberCoercion(t *testing.T) {
	const generation = uint64(1785323495538)
	attributes := browserOutcomeIdentityAttributes(map[string]any{
		"session_generation": float64(generation),
	}, nil)
	if attributes["session_generation"] != "1785323495538" {
		t.Fatalf("session generation attribute = %q", attributes["session_generation"])
	}
	if got := BrowserRefGeneration(app.ResourceRef{Attributes: attributes}); got != generation {
		t.Fatalf("parsed session generation = %d, want %d", got, generation)
	}

	unsafe := browserOutcomeIdentityAttributes(map[string]any{
		"session_generation": float64(1 << 54),
	}, nil)
	if unsafe["session_generation"] != "" {
		t.Fatalf("unsafe JSON generation was accepted: %#v", unsafe)
	}
}
