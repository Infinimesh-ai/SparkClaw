package browser

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/browserautomation"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/config"
)

func TestAttachBrowserScreenshotSavesWorkspaceFile(t *testing.T) {
	root := t.TempDir()
	cfg := config.Default()
	cfg.Workspaces.DefaultRoot = root
	h := hub{testHost{cfg: cfg}}
	result := browserautomation.Result{
		Tool: "browser.screenshot",
		Output: map[string]any{
			"content": []any{
				map[string]any{
					"type":     "image",
					"mimeType": "image/png",
					"data":     "iVBORw0KGgo=",
				},
			},
		},
	}

	h.attachBrowserScreenshot(context.Background(), &result)

	output, ok := result.Output.(map[string]any)
	if !ok {
		t.Fatalf("expected output map, got %#v", result.Output)
	}
	path := strings.TrimSpace(browserAutomationStringValue(output["screenshot_path"]))
	if path == "" {
		t.Fatalf("expected screenshot_path in output: %#v", output)
	}
	if !strings.HasPrefix(path, filepath.Join(root, ".sparkclaw", "screenshots")) {
		t.Fatalf("screenshot should be saved under workspace, got %q", path)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("expected screenshot file to exist: %v", err)
	}
	if markdown := browserAutomationStringValue(output["screenshot_markdown"]); !strings.Contains(markdown, path) {
		t.Fatalf("markdown should include saved path, got %q", markdown)
	}
}
