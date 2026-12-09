package docindex

import "testing"

// Models pass a heading or heading path as section where the tool wants an
// outline node ID (docs/evidence-gathering-loop-design.md, G1).
func TestSectionAcceptsAUniqueHeadingTitle(t *testing.T) {
	index := &Index{Outline: []OutlineNode{
		{ID: "n0001", Title: "Chapter 1", ChunkStart: 0, ChunkEnd: 4},
		{ID: "n0002", Title: "Methods", ChunkStart: 1, ChunkEnd: 3},
		{ID: "n0003", Title: "Results", ChunkStart: 3, ChunkEnd: 4},
		{ID: "n0004", Title: "Results", ChunkStart: 4, ChunkEnd: 6},
	}}
	for _, section := range []string{"n0002", "Methods", "Chapter 1 > Methods", "Chapter 1 / Methods"} {
		start, end, err := index.sectionRange(section)
		if err != nil || start != 1 || end != 3 {
			t.Fatalf("section %q resolved to %d..%d: %v", section, start, end, err)
		}
	}
	for _, section := range []string{"Results", "Chapter 9", "Chapter 1 > Discussion"} {
		if _, _, err := index.sectionRange(section); err == nil {
			t.Fatalf("ambiguous or unknown section %q must be rejected", section)
		}
	}
}
