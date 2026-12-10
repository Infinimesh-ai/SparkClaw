package documents

import (
	"strings"
	"testing"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/document"
)

func TestXLSXPatchKeepsStyleAndRefusesSharedFormulaTargets(t *testing.T) {
	raw := []byte(`<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData><row r="2"><c r="B2" s="3" t="s"><v>0</v></c><c r="C2"><f t="shared" ref="C2:C4" si="0">B2*2</f><v>4</v></c></row></sheetData></worksheet>`)
	sheet, err := parseXLSXPatchSheet(raw)
	if err != nil {
		t.Fatal(err)
	}
	splices, changed, err := sheet.cellWrites(2, map[int]any{2: "新值", 4: float64(5)}, []xlsxSharedString{{text: "旧值"}})
	if err != nil || len(changed) != 2 {
		t.Fatalf("cell writes: changed=%v err=%v", changed, err)
	}
	patched := string(applyXLSXSplices(raw, splices))
	want := `<row r="2"><c r="B2" s="3" t="inlineStr"><is><t>新值</t></is></c><c r="C2"><f t="shared" ref="C2:C4" si="0">B2*2</f><v>4</v></c><c r="D2"><v>5</v></c></row>`
	if !strings.Contains(patched, want) {
		t.Fatalf("patched row = %s", patched)
	}
	if _, _, err := sheet.cellWrites(2, map[int]any{3: float64(1)}, nil); !document.IsErrorCode(err, document.CodeMutationUnsupported) {
		t.Fatalf("a shared formula master was overwritten: %v", err)
	}
}
