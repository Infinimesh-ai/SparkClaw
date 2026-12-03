package toolhub

import (
	"archive/zip"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/document"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
)

// An openpyxl-style workbook: inline strings, an empty <workbookProtection/>,
// a theme, document properties and an absolute worksheet relationship. A
// second sheet reads its strings from the shared string table.
func writeOpenpyxlStyleWorkbook(t *testing.T, path string) {
	t.Helper()
	inline := func(ref, text string) string {
		return `<c r="` + ref + `" t="inlineStr"><is><t>` + text + `</t></is></c>`
	}
	parts := []struct{ name, body string }{
		{"docProps/app.xml", `<Properties xmlns="http://schemas.openxmlformats.org/officeDocument/2006/extended-properties"><Application>Microsoft Excel Compatible / Openpyxl 3.1.5</Application><AppVersion>3.1</AppVersion></Properties>`},
		{"docProps/core.xml", `<cp:coreProperties xmlns:cp="http://schemas.openxmlformats.org/package/2006/metadata/core-properties"><dc:creator xmlns:dc="http://purl.org/dc/elements/1.1/">openpyxl</dc:creator></cp:coreProperties>`},
		{"xl/theme/theme1.xml", `<a:theme xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" name="Office Theme"><a:themeElements><a:clrScheme name="Office"><a:dk1><a:sysClr val="windowText" lastClr="000000"/></a:dk1></a:clrScheme></a:themeElements></a:theme>`},
		{"xl/worksheets/sheet1.xml", `<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetPr><outlinePr summaryBelow="1" summaryRight="1"/><pageSetUpPr/></sheetPr><dimension ref="A1:C4"/><sheetViews><sheetView workbookViewId="0"><selection activeCell="A1" sqref="A1"/></sheetView></sheetViews><sheetFormatPr baseColWidth="8" defaultRowHeight="15"/><sheetData>` +
			`<row r="1">` + inline("A1", "区域") + inline("B1", "销售额（万元）") + inline("C1", "负责人") + `</row>` +
			`<row r="2">` + inline("A2", "华东") + `<c r="B2" s="1" t="n"><v>386</v></c>` + inline("C2", "王敏") + `</row>` +
			`<row r="3">` + inline("A3", "华南") + `<c r="B3" t="n"><v>254</v></c>` + inline("C3", "李强") + `</row>` +
			`<row r="4">` + inline("A4", "华北") + `<c r="B4" t="n"><v>197</v></c>` + inline("C4", "陈晓") + `</row>` +
			`</sheetData><pageMargins left="0.75" right="0.75" top="1" bottom="1" header="0.5" footer="0.5"/></worksheet>`},
		{"xl/worksheets/sheet2.xml", `<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><dimension ref="A1:B2"/><sheetData><row r="1"><c r="A1" t="s"><v>0</v></c><c r="B1" t="s"><v>1</v></c></row><row r="2"><c r="A2" t="s"><v>2</v></c><c r="B2"><v>7</v></c></row></sheetData></worksheet>`},
		{"xl/sharedStrings.xml", `<sst xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" count="3" uniqueCount="3"><si><t>项目</t></si><si><t>数量</t></si><si><t>华东仓</t></si></sst>`},
		{"xl/styles.xml", `<styleSheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><numFmts count="0"/><fonts count="1"><font><name val="Calibri"/><sz val="11"/></font></fonts><fills count="2"><fill><patternFill/></fill><fill><patternFill patternType="gray125"/></fill></fills><borders count="1"><border><left/><right/><top/><bottom/><diagonal/></border></borders><cellStyleXfs count="1"><xf numFmtId="0" fontId="0" fillId="0" borderId="0"/></cellStyleXfs><cellXfs count="2"><xf numFmtId="0" fontId="0" fillId="0" borderId="0" xfId="0"/><xf numFmtId="2" fontId="0" fillId="0" borderId="0" xfId="0" applyNumberFormat="1"/></cellXfs><cellStyles count="1"><cellStyle name="Normal" xfId="0" builtinId="0"/></cellStyles></styleSheet>`},
		{"_rels/.rels", `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="xl/workbook.xml" Id="rId1"/><Relationship Type="http://schemas.openxmlformats.org/package/2006/relationships/metadata/core-properties" Target="docProps/core.xml" Id="rId2"/><Relationship Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/extended-properties" Target="docProps/app.xml" Id="rId3"/></Relationships>`},
		{"xl/workbook.xml", `<workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><workbookPr/><workbookProtection/><bookViews><workbookView activeTab="0"/></bookViews><sheets><sheet xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships" name="销售" sheetId="1" state="visible" r:id="rId1"/><sheet xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships" name="库存" sheetId="2" state="visible" r:id="rId4"/></sheets><definedNames/><calcPr calcId="124519" fullCalcOnLoad="1"/></workbook>`},
		{"xl/_rels/workbook.xml.rels", `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="/xl/worksheets/sheet1.xml" Id="rId1"/><Relationship Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/styles" Target="styles.xml" Id="rId2"/><Relationship Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/theme" Target="theme/theme1.xml" Id="rId3"/><Relationship Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="/xl/worksheets/sheet2.xml" Id="rId4"/><Relationship Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/sharedStrings" Target="sharedStrings.xml" Id="rId5"/></Relationships>`},
		{"[Content_Types].xml", `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/><Override PartName="/xl/styles.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.styles+xml"/><Override PartName="/xl/theme/theme1.xml" ContentType="application/vnd.openxmlformats-officedocument.theme+xml"/><Override PartName="/docProps/core.xml" ContentType="application/vnd.openxmlformats-package.core-properties+xml"/><Override PartName="/docProps/app.xml" ContentType="application/vnd.openxmlformats-officedocument.extended-properties+xml"/><Override PartName="/xl/worksheets/sheet1.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"/><Override PartName="/xl/worksheets/sheet2.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"/><Override PartName="/xl/sharedStrings.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.sharedStrings+xml"/><Override PartName="/xl/workbook.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"/></Types>`},
	}
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	writer := zip.NewWriter(file)
	for _, part := range parts {
		entry, err := writer.Create(part.name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(entry, part.body); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
}

func xlsxTestPartHashes(t *testing.T, path string) map[string]string {
	t.Helper()
	manifest, err := document.InspectXLSXPackage(path)
	if err != nil {
		t.Fatal(err)
	}
	hashes := map[string]string{}
	for name, part := range manifest.Parts {
		hashes[name] = part.SHA256
	}
	return hashes
}

func TestXLSXEditsPreserveWorkbooksNotWrittenByExcelJS(t *testing.T) {
	tests := []struct {
		name, tool, sheet, operation string
		row                          int
		cell                         string
		arguments                    map[string]any
		changedParts                 []string
		assert                       func(*testing.T, map[string]any)
	}{
		{
			name: "update cell", tool: "xlsx.update_cell", sheet: "销售", operation: "update_cell", cell: "B2",
			arguments: map[string]any{"value": float64(999)}, changedParts: []string{"xl/worksheets/sheet1.xml"},
			assert: func(t *testing.T, after map[string]any) {
				assertXLSXTestCell(t, after, "销售", 2, "B2", float64(999), "")
				assertXLSXTestCell(t, after, "销售", 3, "B3", float64(254), "")
			},
		},
		{
			name: "update row", tool: "xlsx.update_row", sheet: "销售", operation: "update_row", row: 3,
			arguments: map[string]any{"values": []any{"华南区", float64(300)}}, changedParts: []string{"xl/worksheets/sheet1.xml"},
			assert: func(t *testing.T, after map[string]any) {
				assertXLSXTestCell(t, after, "销售", 3, "A3", "华南区", "")
				assertXLSXTestCell(t, after, "销售", 3, "B3", float64(300), "")
				assertXLSXTestCell(t, after, "销售", 3, "C3", "李强", "")
			},
		},
		{
			name: "insert row", tool: "xlsx.insert_row", sheet: "销售", operation: "insert_row", row: 3,
			arguments: map[string]any{"position": "before", "values": []any{"西南", float64(120), "赵六"}}, changedParts: []string{"xl/worksheets/sheet1.xml"},
			assert: func(t *testing.T, after map[string]any) {
				assertXLSXTestCell(t, after, "销售", 3, "A3", "西南", "")
				assertXLSXTestCell(t, after, "销售", 4, "A4", "华南", "")
				assertXLSXTestCell(t, after, "销售", 5, "B5", float64(197), "")
			},
		},
		{
			name: "append row", tool: "xlsx.append_row", sheet: "销售", operation: "append_row",
			arguments: map[string]any{"values": []any{"东北", float64(88), "孙七"}}, changedParts: []string{"xl/worksheets/sheet1.xml"},
			assert: func(t *testing.T, after map[string]any) {
				assertXLSXTestCell(t, after, "销售", 5, "A5", "东北", "")
				assertXLSXTestCell(t, after, "销售", 5, "B5", float64(88), "")
			},
		},
		{
			name: "delete row", tool: "xlsx.delete_row", sheet: "销售", operation: "delete_row", row: 2,
			changedParts: []string{"xl/worksheets/sheet1.xml"},
			assert: func(t *testing.T, after map[string]any) {
				assertXLSXTestCell(t, after, "销售", 2, "A2", "华南", "")
				assertXLSXTestCell(t, after, "销售", 3, "B3", float64(197), "")
			},
		},
		{
			name: "replace text across inline and shared strings", tool: "office.replace_text", operation: "replace_text",
			arguments: map[string]any{
				"replacements":          []any{map[string]any{"find": "华东", "replace": "江浙"}},
				"expected_replacements": 2,
			},
			changedParts: []string{"xl/worksheets/sheet1.xml", "xl/worksheets/sheet2.xml"},
			assert: func(t *testing.T, after map[string]any) {
				assertXLSXTestCell(t, after, "销售", 2, "A2", "江浙", "")
				assertXLSXTestCell(t, after, "库存", 2, "A2", "江浙仓", "")
				assertXLSXTestCell(t, after, "库存", 1, "A1", "项目", "")
			},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			root := t.TempDir()
			inputPath := filepath.Join(root, "销售数据.xlsx")
			writeOpenpyxlStyleWorkbook(t, inputPath)
			beforeHashes := xlsxTestPartHashes(t, inputPath)
			hub := newDocumentWorkflowHub(t, root, store.NewMemoryStore())
			before := executeDocumentRead(t, hub, "销售数据.xlsx")
			args := cloneTestMap(test.arguments)
			if args == nil {
				args = map[string]any{}
			}
			args["path"], args["output_path"] = "销售数据.xlsx", "销售数据-2.xlsx"
			if test.operation == "replace_text" {
				args["source_sha256"] = before["document"].(map[string]any)["metadata"].(map[string]any)["sha256"]
			} else {
				for key, value := range xlsxBoundTestArgs(t, before, test.sheet, test.operation, test.row, test.cell) {
					args[key] = value
				}
			}
			result, err := hub.Execute(context.Background(), test.tool, args, "session", "run")
			if err != nil {
				t.Fatal(err)
			}
			output := result.Output.(map[string]any)
			if output["package_preservation"] != "verified" {
				t.Fatalf("package preservation was not verified: %#v", output)
			}
			outputPath := filepath.Join(root, "销售数据-2.xlsx")
			afterHashes := xlsxTestPartHashes(t, outputPath)
			for name, hash := range beforeHashes {
				changed := afterHashes[name] != hash
				if changed != testContainsString(test.changedParts, name) {
					t.Errorf("part %s changed=%v, want changed only for %v", name, changed, test.changedParts)
				}
			}
			test.assert(t, executeDocumentRead(t, hub, "销售数据-2.xlsx"))
		})
	}
}

func testContainsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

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
