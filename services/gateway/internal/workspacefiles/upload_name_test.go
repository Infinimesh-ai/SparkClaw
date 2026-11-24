package workspacefiles

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestUploadFilenameRetainsReadableTitle(t *testing.T) {
	for _, name := range []string{"2023级 第二课堂学分情况（未在表格中的同学无第二课堂学分，含竞赛实践和志愿服务补充说明）.xlsx", "学生名单 2026.xlsx", "café成绩.xlsx", strings.Repeat("a", 235) + ".xlsx"} {
		if got, err := CleanUploadFilename(name); err != nil || got != name {
			t.Fatalf("upload lost source title: got %q, want %q: %v", got, name, err)
		}
	}
	for _, name := range []string{"../../成绩.xlsx", `C:\files\成绩.xlsx`, "分数\x00\n.xlsx"} {
		got, err := CleanUploadFilename(name)
		if err != nil || !utf8.ValidString(got) || filepath.Base(got) != got || strings.ContainsAny(got, "/\\\x00\n") || !strings.HasSuffix(got, ".xlsx") {
			t.Fatalf("unsafe or broken filename %q -> %q: %v", name, got, err)
		}
	}
	for _, name := range []string{strings.Repeat("成绩", 40) + ".xlsx", strings.Repeat("a", 236) + ".xlsx"} {
		if got, err := CleanUploadFilename(name); !errors.Is(err, ErrUploadFilenameTooLong) || got != "" {
			t.Fatalf("oversized title was silently changed: %q: %v", got, err)
		}
	}
	for _, name := range []string{"", ".", "..", "/"} {
		if _, err := CleanUploadFilename(name); !errors.Is(err, ErrUploadFilenameEmpty) {
			t.Fatalf("invalid name %q accepted: %v", name, err)
		}
	}
}
