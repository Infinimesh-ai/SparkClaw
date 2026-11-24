package docindex

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestTreeSearchProvidesContainerForRelatedValues(t *testing.T) {
	_, _, index := treeFixture(t, "xlsx", []Unit{
		{Block: "sheet", Text: "sheet1", Kind: "sheet", HeadingLevel: 1, StructureSource: "sheet"},
		{Block: "B1", Text: "姓名", Kind: "cell", GroupKey: "row1"},
		{Block: "D1", Text: "项目获得总分值", Kind: "cell", GroupKey: "row1"},
		{Block: "B42", Text: "同学甲", Kind: "cell", GroupKey: "row42", Dependencies: []string{"B1"}},
		{Block: "D42", Text: "6", Kind: "cell", GroupKey: "row42", Dependencies: []string{"D1"}},
	}, SourceInfo{})
	result, err := index.Search(SearchRequest{Keywords: []string{"同学甲"}, TopK: 1})
	if err != nil || len(result.Hits) != 1 {
		t.Fatalf("search: %+v %v", result, err)
	}
	raw, _ := json.Marshal(result.Hits[0])
	var hit map[string]any
	_ = json.Unmarshal(raw, &hit)
	parent, _ := hit["parent_node_id"].(string)
	if parent == "" || parent == result.Hits[0].NodeID {
		t.Fatalf("search gives no enclosing range: %s", raw)
	}
	read, err := index.ReadRange(RangeRequest{NodeIDs: []string{parent}, IncludeDescendants: true, MaxBytes: 64000})
	if err != nil || !strings.Contains(read.Text, "同学甲") || !strings.Contains(read.Text, "6") {
		t.Fatalf("enclosing range lost related value: %+v %v", read, err)
	}
}
