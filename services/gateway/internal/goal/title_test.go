package goal

import "testing"

func TestPlaceholderTitle(t *testing.T) {
	cases := map[string]string{
		"Test goal: every day give me one tech headline.": "Test goal: every…",
		"Track NVDA": "Track NVDA",
		"每天给我一条科技头条，其他没有要求，谢谢你的帮助":           "每天给我一条科技头条，其他没有要求，谢…",
		"Supercalifragilisticexpialidocious": "Supercalifragilisti…",
	}
	for in, want := range cases {
		if got := placeholderTitle(in); got != want {
			t.Errorf("placeholderTitle(%q) = %q, want %q", in, got, want)
		}
	}
	if !CutTitle("abc…") || CutTitle("Daily tech headline") {
		t.Fatal("CutTitle")
	}
}
