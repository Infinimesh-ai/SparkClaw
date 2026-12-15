package browser

import "testing"

func TestBrowserFinishEvidenceNeedsCitedControlsWithText(t *testing.T) {
	snapshot := browserSnapshotRecord{
		ShortRefs: map[string]string{"s:e1:aa": "e1", "s:e2:bb": "e2"},
		Labels:    map[string]string{"s:e1:aa": "评价"},
		Values:    map[string][]string{"s:e2:bb": {"第一条评价：音质清晰。"}},
	}
	if refs, ok := browserFinishEvidence(snapshot, []any{"e2"}); !ok || len(refs) != 1 || refs[0] != "s:e2:bb" {
		t.Fatalf("a short ref to a control with text must resolve to its full ref: %v %v", refs, ok)
	}
	if _, ok := browserFinishEvidence(snapshot, []any{"e2", "e9"}); ok {
		t.Fatal("a ref outside the latest snapshot must reject the answer")
	}
	if _, ok := browserFinishEvidence(snapshot, []any{}); ok {
		t.Fatal("an answer without evidence must be rejected")
	}
	empty := browserSnapshotRecord{ShortRefs: map[string]string{"s:e3:cc": "e3"}}
	if _, ok := browserFinishEvidence(empty, []any{"e3"}); ok {
		t.Fatal("cited controls without any text cannot carry an answer")
	}
}
