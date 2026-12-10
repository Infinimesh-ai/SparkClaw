// Package textlang is the one check of whether text is Chinese, used to pick
// the language of replies, labels and summaries.
package textlang

import "unicode"

// Han describes the Han characters a text contains.
type Han int

const (
	// NoHan: the text has no Han character.
	NoHan Han = iota
	// OtherHan: the text has Han characters, none of them in the CJK Unified
	// Ideographs block (for example only Extension A/B ideographs, compatibility
	// ideographs, or 々 and 〇).
	OtherHan
	// UnifiedHan: the text has at least one character in the CJK Unified
	// Ideographs block U+4E00–U+9FFF.
	UnifiedHan
)

// DetectHan reports the Han characters in s.
func DetectHan(s string) Han {
	found := NoHan
	for _, r := range s {
		if r >= '\u4e00' && r <= '\u9fff' {
			return UnifiedHan
		}
		if found == NoHan && unicode.Is(unicode.Han, r) {
			found = OtherHan
		}
	}
	return found
}

// IsChinese reports whether s contains any Han character.
//
// A few callers that predate this package only looked at the CJK Unified
// Ideographs block; they compare DetectHan(s) == UnifiedHan, which differs
// from IsChinese only for text whose Han characters all lie outside it.
func IsChinese(s string) bool { return DetectHan(s) != NoHan }
