package documents_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/configtest"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
)

// A document with as many images as one read analyzes: the real vision model
// must index every one within the call timeout, and what it read must reach
// the document context.
func TestRealDocumentImageEnrichment(t *testing.T) {
	if os.Getenv("SPARKCLAW_RUN_REAL_DOCUMENT_IMAGES") != "1" {
		t.Skip("set SPARKCLAW_RUN_REAL_DOCUMENT_IMAGES=1 with SPARKCLAW_MODEL_CAPACITY_PROFILE, SPARKCLAW_FAST_BASE_URL and SPARKCLAW_FAST_MODEL")
	}
	root := t.TempDir()
	const script = `
import sys
from pathlib import Path
from PIL import Image, ImageDraw, ImageFont
from docx import Document
from docx.shared import Inches
root = Path(sys.argv[1])
big, small = ImageFont.load_default(44), ImageFont.load_default(28)
doc = Document()
doc.add_paragraph("Regional operations report with one figure per region.")
for i in range(8):
    img = Image.new("RGB", (1400, 900), "white")
    d = ImageDraw.Draw(img)
    d.text((60, 40), "Region R%d quarterly orders, code K-%d" % (i + 1, 700 + i * 13), fill="black", font=big)
    for q in range(4):
        v = 120 + ((i * 7 + q * 5) % 11) * 40
        x = 140 + q * 300
        d.rectangle([x, 800 - v, x + 160, 800], fill=("steelblue", "orange", "seagreen", "firebrick")[q])
        d.text((x + 40, 800 - v - 44), str(v), fill="black", font=small)
        d.text((x + 50, 815), "Q%d" % (q + 1), fill="black", font=small)
    for n in range(6):
        d.text((1000 if n % 2 else 560, 110 + n * 34), "note %d: depot %d checked" % (n + 1, i * 10 + n), fill="gray", font=small)
    img.save(root / ("r%d.png" % i))
    doc.add_paragraph("Region R%d" % (i + 1))
    doc.add_picture(str(root / ("r%d.png" % i)), width=Inches(5))
doc.save(root / "regions.docx")
`
	if out, err := exec.Command(documentPythonBinary(), "-c", script, root).CombinedOutput(); err != nil {
		t.Fatalf("create image document: %v\n%s", err, out)
	}
	cfg := configtest.MustLoadProfile(os.Getenv("SPARKCLAW_MODEL_CAPACITY_PROFILE"))
	cfg.Model.Mock = false
	cfg.Model.Fast.BaseURL, cfg.Model.Fast.Model = os.Getenv("SPARKCLAW_FAST_BASE_URL"), os.Getenv("SPARKCLAW_FAST_MODEL")
	cfg.Storage.ArtifactDir = filepath.Join(root, "artifacts")
	cfg.Workspaces.DefaultRoot, cfg.Workspaces.Allowlist = root, []string{root}
	hub := New(cfg, store.NewMemoryStore())
	started := time.Now()
	result, err := hub.Execute(t.Context(), "files.read", map[string]any{"path": "regions.docx", "image_analysis": "all"}, "session", "run")
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("read took %s", time.Since(started).Round(time.Second))
	documentValue := result.Output.(map[string]any)["document"].(map[string]any)
	images := documentAnySlice(documentValue["enrichment"].(map[string]any)["assets"].(map[string]any)["images"])
	failed := 0
	for i, value := range images {
		semantic := value.(map[string]any)["semantic"].(map[string]any)
		if semantic["status"] != "succeeded" {
			failed++
			t.Errorf("image %d: %v", i+1, semantic)
		}
	}
	t.Logf("images=%d failed=%d", len(images), failed)
	seen := []string{}
	for _, value := range documentAnySlice(documentValue["pipeline"].(map[string]any)["context_bundle"].(map[string]any)["context_segments"]) {
		if segment := value.(map[string]any); segment["category"] == "image_semantic" {
			seen = append(seen, stringArg(segment, "text", ""))
		}
	}
	for i, text := range seen {
		t.Logf("context %d: %s", i+1, text)
	}
	all := strings.Join(seen, "\n")
	for _, code := range []string{"K-700", "K-713", "K-726", "K-739", "K-752", "K-765", "K-778", "K-791"} {
		if !strings.Contains(all, code) {
			t.Errorf("figure %s did not reach the context", code)
		}
	}
}
