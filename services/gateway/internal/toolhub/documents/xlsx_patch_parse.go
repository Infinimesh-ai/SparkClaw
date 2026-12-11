package documents

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/document"
)

var xlsxCellRefPattern = regexp.MustCompile(`^([A-Z]+)([1-9][0-9]*)$`)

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
