package documents

import (
	"strings"
	"testing"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

// The read joins a shape's paragraphs with spaces. The model must still see
// one line per paragraph and their number, in the live and the stored view.
func TestPPTXShapeEvidenceKeepsParagraphs(t *testing.T) {
	block := func(index int, text string, paragraphs ...any) any {
		return map[string]any{"kind": "shape_text", "text": text,
			"location":        map[string]any{"slide_index": 1, "shape_index": index, "block_type": "shape_text"},
			"format_metadata": map[string]any{"editable": true, "text_structure": map[string]any{"paragraphs": paragraphs}}}
	}
	blocks := []any{
		block(1, "Title", map[string]any{"text": "Title"}),
		block(2, "First point Second point", map[string]any{"text": "First point"}, map[string]any{"text": "Second point"}),
	}
	check := func(name string, blocks []any) {
		t.Helper()
		context := pptxScopedOperationContext(blocks, nil, nil, PPTXScopeSingleSlide, "update_slide", []int{1}, 1)
		if !strings.Contains(context, `"current_text":"First point\nSecond point"`) || strings.Count(context, `"paragraph_count":2`) != 1 || strings.Contains(context, `"paragraph_count":1`) {
			t.Fatalf("%s context = %s", name, context)
		}
	}
	check("live", blocks)
	projected, ok := PPTXBusinessProjectionResult(map[string]any{"document": map[string]any{
		"format": app.DocumentFormatPPTX, "slides": []any{map[string]any{"index": 1}}, "blocks": blocks}}, PPTXScopeSingleSlide, []int{1})
	if !ok {
		t.Fatal("no projection")
	}
	check("stored", documentAnySliceFromAny(projected["document"].(map[string]any)["blocks"]))
}
