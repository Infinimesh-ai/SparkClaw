package documents

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/document"
)

// XLSX edits patch worksheet XML in place. Re-serializing the workbook (as
// ExcelJS does) rewrites styles, content types, relationships and document
// properties, which the package preservation check rightly rejects for any
// workbook not written by ExcelJS itself. Here every ZIP entry except the
// edited worksheets is copied byte for byte, and inside an edited worksheet
// only the target cells and rows are rewritten.

type xlsxPatchCell struct {
	start, end   int
	ref          string
	column, row  int
	explicitRef  bool
	style        string
	valueType    string
	value        string
	inlineText   string
	inlineRich   bool
	hasInline    bool
	hasFormula   bool
	formulaGroup bool
}

type xlsxPatchRow struct {
	start, end      int
	openEnd         int
	closeStart      int
	index           int
	explicitIndex   bool
	selfClosing     bool
	cells           []xlsxPatchCell
	openTag         string
	implicitCellRef bool
}

type xlsxPatchSheet struct {
	raw            []byte
	prefix         string
	dataStart      int
	dataOpenEnd    int
	dataCloseStart int
	dataEnd        int
	dataSelfClosed bool
	rows           []xlsxPatchRow
	dimensionStart int
	dimensionEnd   int
	dimensionRef   string
	hasAutoFilter  bool
}

type xlsxSplice struct {
	start, end int
	text       string
}

var xlsxCellRefPattern = regexp.MustCompile(`^([A-Z]+)([1-9][0-9]*)$`)

func xlsxPatchError(code document.ErrorCode, detail string) error {
	return &document.PipelineError{Code: code, Stage: document.StageApply, Format: app.DocumentFormatXLSX, Detail: detail}
}

func xlsxColumnIndex(letters string) int {
	index := 0
	for _, char := range letters {
		index = index*26 + int(char-'A'+1)
	}
	return index
}

func xlsxColumnLetters(index int) string {
	letters := ""
	for index > 0 {
		index--
		letters = string(rune('A'+index%26)) + letters
		index /= 26
	}
	return letters
}

func parseXLSXCellRef(ref string) (int, int, bool) {
	match := xlsxCellRefPattern.FindStringSubmatch(strings.ToUpper(strings.TrimSpace(ref)))
	if len(match) != 3 {
		return 0, 0, false
	}
	row, err := strconv.Atoi(match[2])
	if err != nil {
		return 0, 0, false
	}
	return xlsxColumnIndex(match[1]), row, true
}

func xlsxRawAttr(attrs []xml.Attr, local string) (string, bool) {
	for _, attr := range attrs {
		if attr.Name.Space == "" && attr.Name.Local == local {
			return attr.Value, true
		}
	}
	return "", false
}

// parseXLSXPatchSheet records byte spans of sheetData, rows and cells. Only
// values needed to compare and rewrite cells are decoded.
func parseXLSXPatchSheet(raw []byte) (*xlsxPatchSheet, error) {
	sheet := &xlsxPatchSheet{raw: raw, dataStart: -1, dimensionStart: -1}
	decoder := xml.NewDecoder(bytes.NewReader(raw))
	var row *xlsxPatchRow
	var cell *xlsxPatchCell
	stack := []string{}
	textTarget := ""
	var text strings.Builder
	inlineRuns := 0
	previousRow := 0
	for {
		position := int(decoder.InputOffset())
		token, err := decoder.RawToken()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, xlsxPatchError(document.CodeParseFailed, "worksheet XML is malformed: "+err.Error())
		}
		end := int(decoder.InputOffset())
		switch value := token.(type) {
		case xml.StartElement:
			local := value.Name.Local
			stack = append(stack, local)
			switch {
			case local == "sheetData" && len(stack) == 2:
				sheet.dataStart, sheet.dataOpenEnd = position, end
				if value.Name.Space != "" {
					sheet.prefix = value.Name.Space + ":"
				}
				sheet.dataSelfClosed = bytes.HasSuffix(bytes.TrimSpace(raw[position:end]), []byte("/>"))
			case local == "dimension" && len(stack) == 2:
				sheet.dimensionStart, sheet.dimensionEnd = position, end
				sheet.dimensionRef, _ = xlsxRawAttr(value.Attr, "ref")
			case local == "autoFilter" && len(stack) == 2:
				sheet.hasAutoFilter = true
			case local == "row" && len(stack) == 3 && stack[1] == "sheetData":
				row = &xlsxPatchRow{start: position, openEnd: end, openTag: string(raw[position:end])}
				row.selfClosing = bytes.HasSuffix(bytes.TrimSpace(raw[position:end]), []byte("/>"))
				if index, ok := xlsxRawAttr(value.Attr, "r"); ok {
					parsed, err := strconv.Atoi(strings.TrimSpace(index))
					if err != nil || parsed <= 0 {
						return nil, xlsxPatchError(document.CodeParseFailed, "worksheet row index is invalid")
					}
					row.index, row.explicitIndex = parsed, true
				} else {
					row.index = previousRow + 1
				}
				if row.index <= previousRow {
					return nil, xlsxPatchError(document.CodeParseFailed, "worksheet rows are out of order")
				}
				previousRow = row.index
			case local == "c" && row != nil && len(stack) == 4:
				cell = &xlsxPatchCell{start: position, row: row.index}
				if ref, ok := xlsxRawAttr(value.Attr, "r"); ok {
					column, rowIndex, valid := parseXLSXCellRef(ref)
					if !valid || rowIndex != row.index {
						return nil, xlsxPatchError(document.CodeParseFailed, "worksheet cell reference is invalid: "+ref)
					}
					cell.ref, cell.column, cell.explicitRef = strings.ToUpper(ref), column, true
				} else {
					row.implicitCellRef = true
					cell.column = 1
					if count := len(row.cells); count > 0 {
						cell.column = row.cells[count-1].column + 1
					}
					cell.ref = xlsxColumnLetters(cell.column) + strconv.Itoa(row.index)
				}
				if count := len(row.cells); count > 0 && row.cells[count-1].column >= cell.column {
					return nil, xlsxPatchError(document.CodeParseFailed, "worksheet cells are out of order")
				}
				cell.style, _ = xlsxRawAttr(value.Attr, "s")
				cell.valueType, _ = xlsxRawAttr(value.Attr, "t")
			case cell != nil && local == "f":
				cell.hasFormula = true
				if kind, _ := xlsxRawAttr(value.Attr, "t"); kind == "shared" || kind == "array" || kind == "dataTable" {
					cell.formulaGroup = true
				}
			case cell != nil && local == "v":
				textTarget = "v"
				text.Reset()
			case cell != nil && local == "is":
				cell.hasInline = true
				inlineRuns = 0
				text.Reset()
			case cell != nil && cell.hasInline && local == "r":
				inlineRuns++
			case cell != nil && cell.hasInline && local == "t":
				textTarget = "t"
			}
		case xml.CharData:
			if textTarget != "" {
				text.Write(value)
			}
		case xml.EndElement:
			local := value.Name.Local
			switch {
			case local == "v" && cell != nil:
				cell.value = text.String()
				textTarget = ""
			case local == "t" && cell != nil && textTarget == "t":
				textTarget = ""
			case local == "is" && cell != nil:
				cell.inlineText = text.String()
				cell.inlineRich = inlineRuns > 0
			case local == "c" && cell != nil && row != nil && len(stack) == 4:
				cell.end = end
				row.cells = append(row.cells, *cell)
				cell = nil
			case local == "row" && row != nil && len(stack) == 3:
				row.closeStart, row.end = position, end
				if row.selfClosing {
					row.closeStart = row.openEnd
				}
				sheet.rows = append(sheet.rows, *row)
				row = nil
			case local == "sheetData" && len(stack) == 2:
				sheet.dataCloseStart, sheet.dataEnd = position, end
				if sheet.dataSelfClosed {
					sheet.dataCloseStart = sheet.dataOpenEnd
				}
			}
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
		}
	}
	if sheet.dataStart < 0 {
		return nil, xlsxPatchError(document.CodeParseFailed, "worksheet has no sheetData")
	}
	return sheet, nil
}

func applyXLSXSplices(raw []byte, splices []xlsxSplice) []byte {
	splices = xlsxOrderSplices(splices)
	var out bytes.Buffer
	cursor := 0
	for _, splice := range splices {
		out.Write(raw[cursor:splice.start])
		out.WriteString(splice.text)
		cursor = splice.end
	}
	out.Write(raw[cursor:])
	return out.Bytes()
}

func xlsxEscapeText(text string) string {
	var out bytes.Buffer
	_ = xml.EscapeText(&out, []byte(text))
	return out.String()
}

func xlsxEscapeAttr(text string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;").Replace(text)
}

// xlsxCellXML writes one cell, keeping its style. Strings are inline so the
// shared string table, which other cells may use, is never touched.
func (s *xlsxPatchSheet) cellXML(ref, style string, value any) (string, error) {
	p := s.prefix
	attrs := ` r="` + ref + `"`
	if style != "" {
		attrs += ` s="` + xlsxEscapeAttr(style) + `"`
	}
	switch typed := value.(type) {
	case nil:
		return "<" + p + "c" + attrs + "/>", nil
	case string:
		if typed == "" {
			return "<" + p + "c" + attrs + "/>", nil
		}
		space := ""
		if strings.TrimSpace(typed) != typed || strings.ContainsAny(typed, "\n\t") {
			space = ` xml:space="preserve"`
		}
		return "<" + p + "c" + attrs + ` t="inlineStr"><` + p + "is><" + p + "t" + space + ">" + xlsxEscapeText(typed) + "</" + p + "t></" + p + "is></" + p + "c>", nil
	case bool:
		flag := "0"
		if typed {
			flag = "1"
		}
		return "<" + p + "c" + attrs + ` t="b"><` + p + "v>" + flag + "</" + p + "v></" + p + "c>", nil
	case float64, int, int64:
		number, ok := xlsxNumberText(typed)
		if !ok {
			return "", xlsxPatchError(document.CodeMutationUnsupported, "XLSX cell value must be a finite number")
		}
		return "<" + p + "c" + attrs + "><" + p + "v>" + number + "</" + p + "v></" + p + "c>", nil
	default:
		return "", xlsxPatchError(document.CodeMutationUnsupported, fmt.Sprintf("XLSX cell value type %T is not supported", value))
	}
}

func xlsxNumberText(value any) (string, bool) {
	var number float64
	switch typed := value.(type) {
	case float64:
		number = typed
	case int:
		number = float64(typed)
	case int64:
		number = float64(typed)
	}
	if math.IsNaN(number) || math.IsInf(number, 0) {
		return "", false
	}
	if number == math.Trunc(number) && math.Abs(number) < 1e15 {
		return strconv.FormatFloat(number, 'f', -1, 64), true
	}
	return strings.ToUpper(strconv.FormatFloat(number, 'g', -1, 64)), true
}

// xlsxCellSnapshot is the typed value used to tell whether a write changes a
// cell and to report the change.
func xlsxCellSnapshot(cell *xlsxPatchCell, shared []xlsxSharedString) map[string]any {
	if cell == nil {
		return map[string]any{"value_kind": "blank", "raw_value": nil}
	}
	if cell.hasFormula {
		return map[string]any{"value_kind": "formula", "raw_value": cell.value}
	}
	switch cell.valueType {
	case "s":
		index, err := strconv.Atoi(strings.TrimSpace(cell.value))
		if err != nil || index < 0 || index >= len(shared) {
			return map[string]any{"value_kind": "unknown", "raw_value": cell.value}
		}
		if shared[index].rich {
			return map[string]any{"value_kind": "rich_text", "raw_value": shared[index].text}
		}
		return map[string]any{"value_kind": "string", "raw_value": shared[index].text}
	case "inlineStr":
		if cell.inlineRich {
			return map[string]any{"value_kind": "rich_text", "raw_value": cell.inlineText}
		}
		return map[string]any{"value_kind": "string", "raw_value": cell.inlineText}
	case "str":
		return map[string]any{"value_kind": "string", "raw_value": cell.value}
	case "b":
		return map[string]any{"value_kind": "boolean", "raw_value": strings.TrimSpace(cell.value) == "1"}
	case "e":
		return map[string]any{"value_kind": "error", "raw_value": cell.value}
	case "d":
		return map[string]any{"value_kind": "date", "raw_value": cell.value}
	}
	if strings.TrimSpace(cell.value) == "" {
		return map[string]any{"value_kind": "blank", "raw_value": nil}
	}
	number, err := strconv.ParseFloat(strings.TrimSpace(cell.value), 64)
	if err != nil {
		return map[string]any{"value_kind": "unknown", "raw_value": cell.value}
	}
	return map[string]any{"value_kind": "number", "raw_value": number}
}

func xlsxValueSnapshot(value any) map[string]any {
	switch typed := value.(type) {
	case nil:
		return map[string]any{"value_kind": "blank", "raw_value": nil}
	case string:
		if typed == "" {
			return map[string]any{"value_kind": "blank", "raw_value": nil}
		}
		return map[string]any{"value_kind": "string", "raw_value": typed}
	case bool:
		return map[string]any{"value_kind": "boolean", "raw_value": typed}
	case int:
		return map[string]any{"value_kind": "number", "raw_value": float64(typed)}
	case int64:
		return map[string]any{"value_kind": "number", "raw_value": float64(typed)}
	default:
		return map[string]any{"value_kind": "number", "raw_value": value}
	}
}

func xlsxSnapshotsEqual(left, right map[string]any) bool {
	return left["value_kind"] == right["value_kind"] && fmt.Sprint(left["raw_value"]) == fmt.Sprint(right["raw_value"])
}

type xlsxSharedString struct {
	text string
	rich bool
}

func parseXLSXSharedStrings(raw []byte) ([]xlsxSharedString, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	decoder := xml.NewDecoder(bytes.NewReader(raw))
	items := []xlsxSharedString{}
	var current *xlsxSharedString
	var text strings.Builder
	inText := false
	depth := 0
	for {
		token, err := decoder.RawToken()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, xlsxPatchError(document.CodeParseFailed, "shared strings are malformed: "+err.Error())
		}
		switch value := token.(type) {
		case xml.StartElement:
			depth++
			switch value.Name.Local {
			case "si":
				current = &xlsxSharedString{}
				text.Reset()
			case "r":
				if current != nil {
					current.rich = true
				}
			case "t":
				inText = current != nil && depth >= 3
			case "rPh":
				inText = false
			}
		case xml.CharData:
			if inText {
				text.Write(value)
			}
		case xml.EndElement:
			depth--
			switch value.Name.Local {
			case "t":
				inText = false
			case "si":
				if current != nil {
					current.text = text.String()
					items = append(items, *current)
				}
				current = nil
			}
		}
	}
	return items, nil
}

type xlsxPatchPackage struct {
	reader   *zip.ReadCloser
	manifest document.XLSXPackageManifest
	shared   []xlsxSharedString
	workbook []byte
}

func openXLSXPatchPackage(path string) (*xlsxPatchPackage, error) {
	manifest, err := document.InspectXLSXPackage(path)
	if err != nil {
		return nil, err
	}
	reader, err := zip.OpenReader(path)
	if err != nil {
		return nil, xlsxPatchError(document.CodeParseFailed, err.Error())
	}
	pkg := &xlsxPatchPackage{reader: reader, manifest: manifest}
	if raw, ok, err := pkg.part("xl/sharedStrings.xml"); err != nil {
		reader.Close()
		return nil, err
	} else if ok {
		if pkg.shared, err = parseXLSXSharedStrings(raw); err != nil {
			reader.Close()
			return nil, err
		}
	}
	if pkg.workbook, _, err = pkg.part("xl/workbook.xml"); err != nil {
		reader.Close()
		return nil, err
	}
	return pkg, nil
}

func (p *xlsxPatchPackage) Close() { _ = p.reader.Close() }

func (p *xlsxPatchPackage) part(name string) ([]byte, bool, error) {
	for _, file := range p.reader.File {
		if strings.TrimPrefix(file.Name, "/") != name {
			continue
		}
		handle, err := file.Open()
		if err != nil {
			return nil, true, xlsxPatchError(document.CodeParseFailed, err.Error())
		}
		defer handle.Close()
		raw, err := io.ReadAll(io.LimitReader(handle, 256<<20))
		if err != nil {
			return nil, true, xlsxPatchError(document.CodeParseFailed, err.Error())
		}
		return raw, true, nil
	}
	return nil, false, nil
}

func (p *xlsxPatchPackage) sheetPart(name string) (string, string, error) {
	for sheet, part := range p.manifest.SheetParts {
		if strings.EqualFold(strings.TrimSpace(sheet), strings.TrimSpace(name)) {
			return sheet, part, nil
		}
	}
	return "", "", xlsxPatchError(document.CodeTargetNotFound, "sheet not found: "+name)
}

// write copies every entry unchanged except the replaced parts.
func (p *xlsxPatchPackage) write(outputPath string, replaced map[string][]byte) error {
	if err := os.MkdirAll(filepath.Dir(outputPath), 0o755); err != nil {
		return err
	}
	temp, err := os.CreateTemp(filepath.Dir(outputPath), ".sparkclaw-xlsx-*")
	if err != nil {
		return err
	}
	tempPath := temp.Name()
	defer os.Remove(tempPath)
	writer := zip.NewWriter(temp)
	for _, file := range p.reader.File {
		raw, ok := replaced[strings.TrimPrefix(file.Name, "/")]
		if !ok {
			if err := writer.Copy(file); err != nil {
				temp.Close()
				return err
			}
			continue
		}
		header := file.FileHeader
		header.Method = zip.Deflate
		header.CompressedSize64, header.UncompressedSize64, header.CRC32 = 0, 0, 0
		header.Extra = nil
		entry, err := writer.CreateHeader(&header)
		if err != nil {
			temp.Close()
			return err
		}
		if _, err := entry.Write(raw); err != nil {
			temp.Close()
			return err
		}
	}
	if err := writer.SetComment(p.reader.Comment); err != nil {
		temp.Close()
		return err
	}
	if err := writer.Close(); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	return os.Rename(tempPath, outputPath)
}

func xlsxPatchCellByColumn(row *xlsxPatchRow, column int) *xlsxPatchCell {
	if row == nil {
		return nil
	}
	for index := range row.cells {
		if row.cells[index].column == column {
			return &row.cells[index]
		}
	}
	return nil
}

func (s *xlsxPatchSheet) rowByIndex(index int) *xlsxPatchRow {
	for position := range s.rows {
		if s.rows[position].index == index {
			return &s.rows[position]
		}
	}
	return nil
}

// cellWrites rewrites cells of one existing or new row, inserting missing
// cells in column order and creating the row when it does not exist.
func (s *xlsxPatchSheet) cellWrites(rowIndex int, values map[int]any, shared []xlsxSharedString) ([]xlsxSplice, []map[string]any, error) {
	row := s.rowByIndex(rowIndex)
	columns := make([]int, 0, len(values))
	for column := range values {
		columns = append(columns, column)
	}
	slices.Sort(columns)
	splices := []xlsxSplice{}
	changed := []map[string]any{}
	pending := map[int]string{}
	for _, column := range columns {
		ref := xlsxColumnLetters(column) + strconv.Itoa(rowIndex)
		existing := xlsxPatchCellByColumn(row, column)
		if existing != nil && existing.formulaGroup {
			return nil, nil, xlsxPatchError(document.CodeMutationUnsupported, "XLSX cell "+ref+" belongs to a shared or array formula")
		}
		before := xlsxCellSnapshot(existing, shared)
		after := xlsxValueSnapshot(values[column])
		style := ""
		if existing != nil {
			style = existing.style
		}
		if existing != nil && xlsxSnapshotsEqual(before, after) {
			continue
		}
		text, err := s.cellXML(ref, style, values[column])
		if err != nil {
			return nil, nil, err
		}
		if existing == nil && after["value_kind"] == "blank" {
			continue
		}
		changed = append(changed, map[string]any{"address": ref, "before": before, "after": after})
		if existing != nil {
			splices = append(splices, xlsxSplice{start: existing.start, end: existing.end, text: text})
		} else {
			pending[column] = text
		}
	}
	if len(pending) == 0 {
		return splices, changed, nil
	}
	if row == nil {
		var newRow strings.Builder
		newRow.WriteString("<" + s.prefix + `row r="` + strconv.Itoa(rowIndex) + `">`)
		for _, column := range columns {
			newRow.WriteString(pending[column])
		}
		newRow.WriteString("</" + s.prefix + "row>")
		splices = append(splices, s.rowInsertion(rowIndex, newRow.String()))
		return splices, changed, nil
	}
	if row.selfClosing {
		var content strings.Builder
		for _, column := range columns {
			content.WriteString(pending[column])
		}
		open := strings.TrimSuffix(strings.TrimSpace(row.openTag), "/>")
		splices = append(splices, xlsxSplice{start: row.start, end: row.end, text: open + ">" + content.String() + "</" + s.prefix + "row>"})
		return splices, changed, nil
	}
	for _, column := range columns {
		text, ok := pending[column]
		if !ok {
			continue
		}
		position := row.closeStart
		for _, cell := range row.cells {
			if cell.column > column {
				position = cell.start
				break
			}
		}
		splices = append(splices, xlsxSplice{start: position, end: position, text: text})
	}
	return splices, changed, nil
}

func (s *xlsxPatchSheet) rowInsertion(rowIndex int, text string) xlsxSplice {
	if s.dataSelfClosed {
		open := strings.TrimSuffix(strings.TrimSpace(string(s.raw[s.dataStart:s.dataOpenEnd])), "/>")
		return xlsxSplice{start: s.dataStart, end: s.dataEnd, text: open + ">" + text + "</" + s.prefix + "sheetData>"}
	}
	position := s.dataCloseStart
	for _, row := range s.rows {
		if row.index > rowIndex {
			position = row.start
			break
		}
	}
	return xlsxSplice{start: position, end: position, text: text}
}

func (s *xlsxPatchSheet) lastRowIndex() int {
	if len(s.rows) == 0 {
		return 0
	}
	return s.rows[len(s.rows)-1].index
}

func (s *xlsxPatchSheet) rowHasContent(index int) bool {
	row := s.rowByIndex(index)
	if row == nil {
		return false
	}
	for _, cell := range row.cells {
		if cell.hasFormula || cell.hasInline || strings.TrimSpace(cell.value) != "" {
			return true
		}
	}
	return false
}

// dimensionSplice moves the end row of the used range by rowDelta, then
// widens it to cover minRow and minColumn.
func (s *xlsxPatchSheet) dimensionSplice(rowDelta, minRow, minColumn int) (xlsxSplice, bool) {
	if s.dimensionStart < 0 || s.dimensionRef == "" {
		return xlsxSplice{}, false
	}
	parts := strings.Split(strings.ToUpper(s.dimensionRef), ":")
	startColumn, startRow, ok := parseXLSXCellRef(parts[0])
	if !ok {
		return xlsxSplice{}, false
	}
	endColumn, endRow := startColumn, startRow
	if len(parts) == 2 {
		if endColumn, endRow, ok = parseXLSXCellRef(parts[1]); !ok {
			return xlsxSplice{}, false
		}
	}
	endRow = max(endRow+rowDelta, minRow, startRow)
	endColumn = max(endColumn, minColumn)
	ref := xlsxColumnLetters(startColumn) + strconv.Itoa(startRow)
	if endColumn != startColumn || endRow != startRow {
		ref += ":" + xlsxColumnLetters(endColumn) + strconv.Itoa(endRow)
	}
	if ref == strings.ToUpper(s.dimensionRef) {
		return xlsxSplice{}, false
	}
	tag := string(s.raw[s.dimensionStart:s.dimensionEnd])
	updated := strings.Replace(tag, `"`+s.dimensionRef+`"`, `"`+ref+`"`, 1)
	if updated == tag {
		updated = strings.Replace(tag, `'`+s.dimensionRef+`'`, `'`+ref+`'`, 1)
	}
	return xlsxSplice{start: s.dimensionStart, end: s.dimensionEnd, text: updated}, true
}

var xlsxRowRefAttr = regexp.MustCompile(`(\sr\s*=\s*["'])([A-Z]*)([0-9]+)(["'])`)

// shiftRow renumbers a row and its cell references by delta.
func (s *xlsxPatchSheet) shiftRow(row xlsxPatchRow, delta int) xlsxSplice {
	text := string(s.raw[row.start:row.end])
	newIndex := row.index + delta
	offset := 0
	if row.explicitIndex {
		open := xlsxRowRefAttr.ReplaceAllString(row.openTag, "${1}"+strconv.Itoa(newIndex)+"${4}")
		text = open + text[len(row.openTag):]
		offset = len(open) - len(row.openTag)
	}
	var out strings.Builder
	cursor := 0
	for _, cell := range row.cells {
		start, end := cell.start-row.start+offset, cell.end-row.start+offset
		out.WriteString(text[cursor:start])
		cellText := text[start:end]
		tagEnd := strings.Index(cellText, ">")
		if tagEnd > 0 {
			ref := xlsxColumnLetters(cell.column) + strconv.Itoa(newIndex)
			cellText = xlsxRowRefAttr.ReplaceAllString(cellText[:tagEnd], "${1}"+ref+"${4}") + cellText[tagEnd:]
		}
		out.WriteString(cellText)
		cursor = end
	}
	out.WriteString(text[cursor:])
	return xlsxSplice{start: row.start, end: row.end, text: out.String()}
}

var xlsxDefinedNamePattern = regexp.MustCompile(`<(?:[A-Za-z0-9_]+:)?definedName[\s>]`)

func (p *xlsxPatchPackage) structuralGuard(sheet *xlsxPatchSheet) error {
	if sheet.hasAutoFilter {
		return xlsxPatchError(document.CodeMutationUnsupported, "XLSX row insertion or deletion is not verified for worksheets with filters")
	}
	if xlsxDefinedNamePattern.Match(p.workbook) {
		return xlsxPatchError(document.CodeMutationUnsupported, "XLSX row insertion or deletion is not verified for workbooks with defined names")
	}
	for _, row := range sheet.rows {
		if !row.explicitIndex || row.implicitCellRef {
			return xlsxPatchError(document.CodeMutationUnsupported, "XLSX row insertion or deletion requires explicit row and cell references")
		}
	}
	return nil
}

func xlsxRowValues(raw any, nonEmpty bool) (map[int]any, []any, error) {
	values, ok := raw.([]any)
	if !ok {
		return nil, nil, xlsxPatchError(document.CodeMutationUnsupported, "values must be an array")
	}
	if nonEmpty && len(values) == 0 {
		return nil, nil, xlsxPatchError(document.CodeMutationUnsupported, "values must be a non-empty array")
	}
	byColumn := make(map[int]any, len(values))
	for index, value := range values {
		byColumn[index+1] = value
	}
	return byColumn, values, nil
}

// patchXLSXStructure applies one structured XLSX operation; the request and
// result keys match the former Node adapter.
func patchXLSXStructure(request map[string]any) (map[string]any, error) {
	operation := stringArg(request, "operation", "")
	inputPath, outputPath := stringArg(request, "path", ""), stringArg(request, "output_path", "")
	pkg, err := openXLSXPatchPackage(inputPath)
	if err != nil {
		return nil, err
	}
	defer pkg.Close()
	sheetName, part, err := pkg.sheetPart(stringArg(request, "sheet", ""))
	if err != nil {
		return nil, err
	}
	raw, ok, err := pkg.part(part)
	if err != nil || !ok {
		return nil, errors.Join(xlsxPatchError(document.CodeParseFailed, "worksheet part is missing: "+part), err)
	}
	sheet, err := parseXLSXPatchSheet(raw)
	if err != nil {
		return nil, err
	}
	result := map[string]any{
		"status": "xlsx_version_written", "operation": operation, "path": inputPath, "output_path": outputPath, "sheet": sheetName,
	}
	existingRow := func() (int, error) {
		row := intArg(request, "row", 0)
		if row <= 0 {
			return 0, xlsxPatchError(document.CodeMutationUnsupported, "row must be a positive 1-based integer")
		}
		if row > sheet.lastRowIndex() {
			return 0, xlsxPatchError(document.CodeTargetNotFound, fmt.Sprintf("row out of range: %d", row))
		}
		return row, nil
	}
	splices := []xlsxSplice{}
	switch operation {
	case app.DocumentOperationUpdateCell:
		column, row, valid := parseXLSXCellRef(stringArg(request, "cell", ""))
		if !valid {
			return nil, xlsxPatchError(document.CodeMutationUnsupported, "cell must be a valid A1 address")
		}
		writes, changed, err := sheet.cellWrites(row, map[int]any{column: request["value"]}, pkg.shared)
		if err != nil {
			return nil, err
		}
		splices = append(splices, writes...)
		result["changed_cells"], result["changed"] = changed, len(changed)
		result["cell"], result["value"] = xlsxColumnLetters(column)+strconv.Itoa(row), request["value"]
		if dimension, ok := sheet.dimensionSplice(0, row, column); ok {
			splices = append(splices, dimension)
		}
	case app.DocumentOperationUpdateRow:
		row, err := existingRow()
		if err != nil {
			return nil, err
		}
		byColumn, values, err := xlsxRowValues(request["values"], true)
		if err != nil {
			return nil, err
		}
		writes, changed, err := sheet.cellWrites(row, byColumn, pkg.shared)
		if err != nil {
			return nil, err
		}
		splices = append(splices, writes...)
		result["changed_cells"], result["changed"], result["row"], result["values"] = changed, len(changed), row, values
		if dimension, ok := sheet.dimensionSplice(0, row, len(values)); ok {
			splices = append(splices, dimension)
		}
	case app.DocumentOperationAppendRow:
		byColumn, values, err := xlsxRowValues(request["values"], false)
		if err != nil {
			return nil, err
		}
		after, ok := request["append_after_row"].(float64)
		if !ok {
			if integer, isInt := request["append_after_row"].(int); isInt {
				after, ok = float64(integer), true
			}
		}
		if !ok || after < 0 || after != math.Trunc(after) {
			return nil, xlsxPatchError(document.CodeMutationUnsupported, "append_after_row must be a non-negative row anchor")
		}
		newRow := int(after) + 1
		if sheet.rowHasContent(newRow) {
			return nil, xlsxPatchError(document.CodeOutputConflict, fmt.Sprintf("append target row is not empty: %d", newRow))
		}
		writes, _, err := sheet.cellWrites(newRow, byColumn, pkg.shared)
		if err != nil {
			return nil, err
		}
		splices = append(splices, writes...)
		result["changed"], result["row"], result["values"] = 1, newRow, values
		if dimension, ok := sheet.dimensionSplice(0, newRow, len(values)); ok {
			splices = append(splices, dimension)
		}
	case app.DocumentOperationInsertRow, app.DocumentOperationDeleteRow:
		row, err := existingRow()
		if err != nil {
			return nil, err
		}
		if err := pkg.structuralGuard(sheet); err != nil {
			return nil, err
		}
		if operation == app.DocumentOperationDeleteRow {
			for _, candidate := range sheet.rows {
				switch {
				case candidate.index == row:
					splices = append(splices, xlsxSplice{start: candidate.start, end: candidate.end})
				case candidate.index > row:
					splices = append(splices, sheet.shiftRow(candidate, -1))
				}
			}
			result["changed"], result["row"] = 1, row
			if dimension, ok := sheet.dimensionSplice(-1, 1, 0); ok {
				splices = append(splices, dimension)
			}
			break
		}
		position := strings.ToLower(strings.TrimSpace(stringArg(request, "position", "")))
		if position != "before" && position != "after" {
			return nil, xlsxPatchError(document.CodeMutationUnsupported, "position must be before or after")
		}
		insertAt := row
		if position == "after" {
			insertAt++
		}
		byColumn, values, err := xlsxRowValues(request["values"], false)
		if err != nil {
			return nil, err
		}
		for _, candidate := range sheet.rows {
			if candidate.index >= insertAt {
				splices = append(splices, sheet.shiftRow(candidate, 1))
			}
		}
		var newRow strings.Builder
		newRow.WriteString("<" + sheet.prefix + `row r="` + strconv.Itoa(insertAt) + `">`)
		for column := 1; column <= len(values); column++ {
			if xlsxValueSnapshot(byColumn[column])["value_kind"] == "blank" {
				continue
			}
			text, err := sheet.cellXML(xlsxColumnLetters(column)+strconv.Itoa(insertAt), "", byColumn[column])
			if err != nil {
				return nil, err
			}
			newRow.WriteString(text)
		}
		newRow.WriteString("</" + sheet.prefix + "row>")
		// Ahead of the first row that moves down, or at the end of sheetData.
		splices = append(splices, sheet.rowInsertion(insertAt-1, newRow.String()))
		result["changed"], result["row"], result["inserted_row"], result["values"] = 1, row, insertAt, values
		if dimension, ok := sheet.dimensionSplice(1, insertAt, len(values)); ok {
			splices = append(splices, dimension)
		}
	default:
		return nil, xlsxPatchError(document.CodeMutationUnsupported, "unsupported xlsx operation: "+operation)
	}
	if err := pkg.write(outputPath, map[string][]byte{part: applyXLSXSplices(raw, splices)}); err != nil {
		return nil, err
	}
	result["bytes"] = fileSize(outputPath)
	return result, nil
}

// xlsxOrderSplices orders splices by offset. Zero-width insertions at one
// offset keep the order they were produced in and come before a replaced span
// that starts there.
func xlsxOrderSplices(splices []xlsxSplice) []xlsxSplice {
	ordered := append([]xlsxSplice(nil), splices...)
	slices.SortStableFunc(ordered, func(left, right xlsxSplice) int {
		if left.start != right.start {
			return left.start - right.start
		}
		leftInsert, rightInsert := left.start == left.end, right.start == right.end
		switch {
		case leftInsert && !rightInsert:
			return -1
		case !leftInsert && rightInsert:
			return 1
		}
		return 0
	})
	return ordered
}

// patchXLSXReplaceText replaces explicit text in plain string cells of every
// worksheet. Cells that read from the shared string table are rewritten as
// inline strings, so the table and the cells of other sheets stay as they
// were; formula and rich-text cells are left unchanged.
func patchXLSXReplaceText(request map[string]any) (map[string]any, error) {
	inputPath, outputPath := stringArg(request, "path", ""), stringArg(request, "output_path", "")
	type replacement struct{ find, replace string }
	replacements := []replacement{}
	for _, raw := range documentAnySlice(request["replacements"]) {
		item, ok := documentAnyMap(raw)
		if !ok {
			continue
		}
		find := firstNonEmptyString(stringArg(item, "find", ""), stringArg(item, "Find", ""))
		replace := stringArg(item, "replace", stringArg(item, "Replace", ""))
		if find != "" {
			replacements = append(replacements, replacement{find: find, replace: replace})
		}
	}
	pkg, err := openXLSXPatchPackage(inputPath)
	if err != nil {
		return nil, err
	}
	defer pkg.Close()
	counts := make([]int, len(replacements))
	total := 0
	replaced := map[string][]byte{}
	parts := make([]string, 0, len(pkg.manifest.SheetParts))
	for _, part := range pkg.manifest.SheetParts {
		parts = append(parts, part)
	}
	slices.Sort(parts)
	for _, part := range parts {
		raw, ok, err := pkg.part(part)
		if err != nil || !ok {
			return nil, errors.Join(xlsxPatchError(document.CodeParseFailed, "worksheet part is missing: "+part), err)
		}
		sheet, err := parseXLSXPatchSheet(raw)
		if err != nil {
			return nil, err
		}
		splices := []xlsxSplice{}
		for _, row := range sheet.rows {
			for index := range row.cells {
				cell := &row.cells[index]
				snapshot := xlsxCellSnapshot(cell, pkg.shared)
				if snapshot["value_kind"] != "string" || cell.valueType == "str" {
					continue
				}
				text := fmt.Sprint(snapshot["raw_value"])
				changed := false
				for position, item := range replacements {
					if count := strings.Count(text, item.find); count > 0 {
						text = strings.ReplaceAll(text, item.find, item.replace)
						counts[position] += count
						total += count
						changed = true
					}
				}
				if !changed {
					continue
				}
				cellText, err := sheet.cellXML(cell.ref, cell.style, text)
				if err != nil {
					return nil, err
				}
				splices = append(splices, xlsxSplice{start: cell.start, end: cell.end, text: cellText})
			}
		}
		if len(splices) > 0 {
			replaced[part] = applyXLSXSplices(raw, splices)
		}
	}
	missing := []string{}
	details := make([]any, 0, len(replacements))
	for position, item := range replacements {
		details = append(details, map[string]any{"find": item.find, "count": counts[position]})
		if counts[position] == 0 {
			missing = append(missing, strconv.Quote(item.find))
		}
	}
	if len(missing) > 0 {
		return nil, xlsxPatchError(document.CodeTargetNotFound, "find text was not matched: "+strings.Join(missing, ", "))
	}
	if err := pkg.write(outputPath, replaced); err != nil {
		return nil, err
	}
	return map[string]any{"replacements": total, "bytes": fileSize(outputPath), "details": details}, nil
}
