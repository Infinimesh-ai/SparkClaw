package documents

import (
	"strings"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

type XLSXEditEvidence struct {
	Operation    string
	SourceSHA256 string
	Sheet        string
	Cell         string
	TargetHash   string
}

func MatchXLSXSheetEvidence(sheets []any, name string) (map[string]any, bool) {
	var matched map[string]any
	for _, rawSheet := range sheets {
		sheet, ok := anyMap(rawSheet)
		if !ok || !strings.EqualFold(cleanOptionalString(sheet["name"]), name) {
			continue
		}
		if matched != nil {
			return nil, false
		}
		matched = sheet
	}
	return matched, matched != nil
}

func MatchXLSXRowEvidence(sheet map[string]any, index int) (map[string]any, bool) {
	var matched map[string]any
	for _, rawRow := range documentAnySliceFromAny(sheet["rows"]) {
		row, ok := anyMap(rawRow)
		if !ok || intLikeValue(row["index"]) != index || cleanOptionalString(row["source_hash"]) == "" {
			continue
		}
		if matched != nil {
			return nil, false
		}
		matched = row
	}
	return matched, matched != nil
}

func MatchXLSXCellEvidence(sheet map[string]any, address string) (map[string]any, bool) {
	address = strings.ToUpper(strings.TrimSpace(address))
	var matched map[string]any
	for _, rawRow := range documentAnySliceFromAny(sheet["rows"]) {
		row, ok := anyMap(rawRow)
		if !ok {
			continue
		}
		for _, rawCell := range documentAnySliceFromAny(row["cells"]) {
			cell, ok := anyMap(rawCell)
			if !ok || !strings.EqualFold(cleanOptionalString(cell["address"]), address) || cleanOptionalString(cell["source_hash"]) == "" {
				continue
			}
			if matched != nil {
				return nil, false
			}
			matched = cell
		}
	}
	return matched, matched != nil
}

func XLSXTargetHashArgument(operation string) string {
	switch operation {
	case app.DocumentOperationUpdateCell:
		return "source_cell_hash"
	case app.DocumentOperationInsertRow, app.DocumentOperationDeleteRow, app.DocumentOperationUpdateRow:
		return "source_row_hash"
	case app.DocumentOperationAppendRow:
		return "source_sheet_hash"
	default:
		return ""
	}
}
