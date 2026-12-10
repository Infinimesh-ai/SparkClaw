package textlang

import (
	"strings"
	"testing"
	"unicode"
)

// The three former checks were agent.containsCJK (U+4E00–U+9FFF only),
// agent.chineseRequest and goal.IsChinese (both unicode.Han). Each case lists
// what each old check returned; the consolidated forms must match them.
func TestLanguageCheckMatchesTheFormerImplementations(t *testing.T) {
	oldUnifiedBlock := func(s string) bool {
		for _, r := range s {
			if r >= '\u4e00' && r <= '\u9fff' {
				return true
			}
		}
		return false
	}
	oldHan := func(s string) bool {
		return strings.IndexFunc(s, func(r rune) bool { return unicode.Is(unicode.Han, r) }) >= 0
	}
	for _, tc := range []struct {
		name         string
		text         string
		unifiedBlock bool // containsCJK
		han          bool // chineseRequest, goal.IsChinese
	}{
		{"empty", "", false, false},
		{"english", "Open my schedule for tomorrow", false, false},
		{"chinese", "帮我查一下明天的天气", true, true},
		{"mixed", "Send 邮件 to Bob", true, true},
		{"block start", "一", true, true},
		{"block end", "鿿", true, true},
		{"japanese kana only", "こんにちは", false, false},
		{"japanese with kanji", "日本語です", true, true},
		{"korean", "안녕하세요", false, false},
		{"fullwidth punctuation", "，。！？：", false, false},
		{"cjk symbols", "「」『』", false, false},
		{"iteration mark", "々", false, true},
		{"ideographic zero", "〇", false, true},
		{"extension a", "㐀", false, true},
		{"extension b", "\U00020000", false, true},
		{"compatibility ideograph", "豈", false, true},
		{"kangxi radical", "⼀", false, true},
		{"other han then unified", "々中", true, true},
		{"invalid utf-8", "\xff\xfe", false, false},
	} {
		if got := oldUnifiedBlock(tc.text); got != tc.unifiedBlock {
			t.Fatalf("%s: table is wrong about the unified-block check: %v", tc.name, got)
		}
		if got := oldHan(tc.text); got != tc.han {
			t.Fatalf("%s: table is wrong about the Han check: %v", tc.name, got)
		}
		if got := DetectHan(tc.text) == UnifiedHan; got != tc.unifiedBlock {
			t.Errorf("%s: DetectHan == UnifiedHan is %v, want %v", tc.name, got, tc.unifiedBlock)
		}
		if got := IsChinese(tc.text); got != tc.han {
			t.Errorf("%s: IsChinese is %v, want %v", tc.name, got, tc.han)
		}
	}
}

// DetectHan reports UnifiedHan before testing unicode.Han, so IsChinese
// equals the former unicode.Han check only while the whole block is Han.
func TestUnifiedBlockIsHan(t *testing.T) {
	for r := rune(0x4e00); r <= 0x9fff; r++ {
		if !unicode.Is(unicode.Han, r) {
			t.Fatalf("%U is in the unified block but not Han", r)
		}
	}
}
