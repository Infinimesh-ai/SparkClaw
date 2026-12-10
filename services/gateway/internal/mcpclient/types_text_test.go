package mcpclient

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestFirstTextCutsWithoutSplittingCharacters(t *testing.T) {
	text := strings.Repeat("邮", 200) // 600 bytes
	got := ToolResult{Content: []ContentBlock{{"type": "text", "text": text}}}.FirstText(512, "none")
	if !utf8.ValidString(got) || len(got) > 512 || len(got) != 510 {
		t.Fatalf("FirstText = %d bytes, valid=%v", len(got), utf8.ValidString(got))
	}
	if got := (ToolResult{}).FirstText(512, "none"); got != "none" {
		t.Fatalf("fallback = %q", got)
	}
}
