package gateway

import (
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestUploadFilenameRetainsReadableTitle(t *testing.T) {
	for _, name := range []string{"2023级第二课堂学分汇总（截至11月）.xlsx", "学生名单 2026.xlsx", "café成绩.xlsx"} {
		if got := cleanUploadFilename(name); got != name {
			t.Fatalf("upload lost source title: got %q, want %q", got, name)
		}
	}
	for _, name := range []string{"../../成绩.xlsx", `..\成绩.xlsx`, "分数\x00\n.xlsx", strings.Repeat("成绩", 100) + ".xlsx"} {
		got := cleanUploadFilename(name)
		if !utf8.ValidString(got) || len(got) > 120 || filepath.Base(got) != got || strings.ContainsAny(got, "/\\\x00\n") || !strings.HasSuffix(got, ".xlsx") {
			t.Fatalf("unsafe or broken filename %q -> %q", name, got)
		}
	}
}
