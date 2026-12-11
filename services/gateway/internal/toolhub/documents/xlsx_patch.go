package documents

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"math"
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

func xlsxPatchError(code document.ErrorCode, detail string) error {
	return &document.PipelineError{Code: code, Stage: document.StageApply, Format: app.DocumentFormatXLSX, Detail: detail}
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
