package documents

import (
	"encoding/json"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

const XLSXSheetEvidenceSchemaVersion = "xlsx_sheet_evidence_v1"

var (
	xlsxCellAnchorPattern = regexp.MustCompile(`(?i)\b[A-Z]{1,3}([1-9][0-9]*)\b`)
	xlsxEnglishRowPattern = regexp.MustCompile(`(?i)\brow\s*#?\s*([1-9][0-9]*)\b`)
	xlsxChineseRowPattern = regexp.MustCompile(`第\s*([1-9][0-9]*)\s*行`)
)

type xlsxEvidenceCandidate struct {
	Sheet     int
	Row       map[string]any
	priority  int
	Mandatory bool
}

func XLSXSheetState(sheet map[string]any) string {
	if boolLikeValue(sheet["hidden"]) {
		return "hidden"
	}
	return "visible"
}

func XLSXSheetMapsAsAny(sheets []map[string]any) []any {
	out := make([]any, 0, len(sheets))
	for _, sheet := range sheets {
		out = append(out, sheet)
	}
	return out
}

func XLSXMinimalEvidenceProjection(sourceComplete bool, sheets, rows, cells, maxBytes int) string {
	projection := map[string]any{
		"schema_version":     XLSXSheetEvidenceSchemaVersion,
		"source_complete":    sourceComplete,
		"selection_complete": false,
		"sheets":             []any{},
		"omitted":            map[string]any{"sheets": sheets, "rows": rows, "cells": cells, "reason": "manifest_exceeds_budget"},
	}
	raw, _ := json.Marshal(projection)
	if len(raw) <= maxBytes {
		return string(raw)
	}
	minimal := map[string]any{"schema_version": XLSXSheetEvidenceSchemaVersion, "selection_complete": false}
	raw, _ = json.Marshal(minimal)
	if len(raw) > maxBytes {
		return ""
	}
	return string(raw)
}

func XLSXEvidenceCandidates(rawSheets []any, ownerRequest string) []xlsxEvidenceCandidate {
	request := strings.ToLower(strings.TrimSpace(ownerRequest))
	cellRows, explicitRows := xlsxRequestedRows(ownerRequest)
	namedSheets := xlsxNamedSheetIndexes(rawSheets, request)
	restrictToNamed := len(namedSheets) > 0
	type candidateKey struct{ sheet, row int }
	selected := map[candidateKey]xlsxEvidenceCandidate{}
	add := func(sheetIndex int, row map[string]any, priority int, mandatory bool) {
		key := candidateKey{sheet: sheetIndex, row: intLikeValue(row["index"])}
		if key.row <= 0 {
			return
		}
		current, exists := selected[key]
		if !exists || priority < current.priority || (mandatory && !current.Mandatory) {
			selected[key] = xlsxEvidenceCandidate{Sheet: sheetIndex, Row: row, priority: priority, Mandatory: mandatory || current.Mandatory}
		}
	}
	mandatoryRows := map[candidateKey]bool{}
	endRequested := xlsxEndBoundaryRequested(request)
	for sheetIndex, rawSheet := range rawSheets {
		sheet, ok := anyMap(rawSheet)
		if !ok {
			continue
		}
		rows := anySlice(sheet["rows"])
		relevant := !restrictToNamed || namedSheets[sheetIndex]
		for _, rawRow := range rows {
			row, ok := anyMap(rawRow)
			if !ok {
				continue
			}
			rowIndex := intLikeValue(row["index"])
			mandatory := relevant && (cellRows[rowIndex] || explicitRows[rowIndex] || xlsxRowMatchesRequest(row, request))
			if mandatory {
				add(sheetIndex, row, 1, true)
				mandatoryRows[candidateKey{sheetIndex, rowIndex}] = true
			}
		}
		if !relevant {
			continue
		}
		for index, rawRow := range rows {
			row, ok := anyMap(rawRow)
			if !ok {
				continue
			}
			if index < 2 {
				add(sheetIndex, row, 3, false)
			}
			if endRequested && index >= len(rows)-2 {
				add(sheetIndex, row, 4, false)
			}
		}
		for key := range mandatoryRows {
			if key.sheet != sheetIndex {
				continue
			}
			for _, rawRow := range rows {
				row, ok := anyMap(rawRow)
				if ok && absInt(intLikeValue(row["index"])-key.row) == 1 {
					add(sheetIndex, row, 5, false)
				}
			}
		}
		for _, rawRow := range rows {
			if row, ok := anyMap(rawRow); ok {
				add(sheetIndex, row, 6, false)
			}
		}
	}
	out := make([]xlsxEvidenceCandidate, 0, len(selected))
	for _, candidate := range selected {
		out = append(out, candidate)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].priority != out[j].priority {
			return out[i].priority < out[j].priority
		}
		if out[i].Sheet != out[j].Sheet {
			return out[i].Sheet < out[j].Sheet
		}
		return intLikeValue(out[i].Row["index"]) < intLikeValue(out[j].Row["index"])
	})
	return out
}

func xlsxRequestedRows(ownerRequest string) (map[int]bool, map[int]bool) {
	cellRows := map[int]bool{}
	for _, match := range xlsxCellAnchorPattern.FindAllStringSubmatch(ownerRequest, -1) {
		if len(match) == 2 {
			row, _ := strconv.Atoi(match[1])
			cellRows[row] = row > 0
		}
	}
	explicitRows := map[int]bool{}
	for _, pattern := range []*regexp.Regexp{xlsxEnglishRowPattern, xlsxChineseRowPattern} {
		for _, match := range pattern.FindAllStringSubmatch(ownerRequest, -1) {
			if len(match) == 2 {
				row, _ := strconv.Atoi(match[1])
				explicitRows[row] = row > 0
			}
		}
	}
	return cellRows, explicitRows
}

func xlsxNamedSheetIndexes(rawSheets []any, request string) map[int]bool {
	namedSheets := map[int]bool{}
	for index, rawSheet := range rawSheets {
		sheet, ok := anyMap(rawSheet)
		if !ok {
			continue
		}
		name := strings.ToLower(strings.TrimSpace(stringValue(sheet["name"])))
		if name != "" && strings.Contains(request, name) {
			namedSheets[index] = true
		}
	}
	return namedSheets
}

func xlsxRowMatchesRequest(row map[string]any, request string) bool {
	if request == "" {
		return false
	}
	for _, rawCell := range anySlice(row["cells"]) {
		cell, ok := anyMap(rawCell)
		if !ok {
			continue
		}
		for _, field := range []string{"display_text", "raw_value", "formula"} {
			value := strings.ToLower(strings.TrimSpace(stringValue(cell[field])))
			if len([]rune(value)) >= 2 && strings.Contains(request, value) {
				return true
			}
		}
	}
	return false
}

func xlsxEndBoundaryRequested(request string) bool {
	for _, marker := range []string{"append", "end of", "last row", "bottom", "末尾", "最后一行", "尾部", "追加"} {
		if strings.Contains(request, marker) {
			return true
		}
	}
	return false
}

func XLSXProjectEvidenceRow(row map[string]any) map[string]any {
	cells := []any{}
	for _, rawCell := range anySlice(row["cells"]) {
		cell, ok := anyMap(rawCell)
		if !ok {
			continue
		}
		cells = append(cells, map[string]any{
			"address": stringValue(cell["address"]), "column": intLikeValue(cell["column"]),
			"value_kind": stringValue(cell["value_kind"]), "raw_value": cell["raw_value"],
			"display_text": stringValue(cell["display_text"]), "formula": stringValue(cell["formula"]),
			"number_format": stringValue(cell["number_format"]), "hidden": boolLikeValue(cell["hidden"]),
			"merge_anchor": stringValue(cell["merge_anchor"]),
		})
	}
	return map[string]any{
		"index": intLikeValue(row["index"]), "hidden": boolLikeValue(row["hidden"]),
		"cells": cells,
	}
}

func XLSXUpdateProjectionOmissions(projection map[string]any, totalRows, totalCells, includedRows, includedCells int) {
	omitted := projection["omitted"].(map[string]any)
	omitted["rows"] = max(0, totalRows-includedRows)
	omitted["cells"] = max(0, totalCells-includedCells)
}

func XLSXEvidenceSelectionState(text string) (bool, bool) {
	var projection map[string]any
	if json.Unmarshal([]byte(text), &projection) != nil || projection["schema_version"] != XLSXSheetEvidenceSchemaVersion {
		return false, false
	}
	return boolLikeValue(projection["selection_complete"]), true
}

func XLSXEvidenceAuditFields(text string) map[string]any {
	var projection map[string]any
	if json.Unmarshal([]byte(text), &projection) != nil || projection["schema_version"] != XLSXSheetEvidenceSchemaVersion {
		return nil
	}
	selectedSheets, selectedRows, selectedCells := 0, 0, 0
	for _, rawSheet := range anySlice(projection["sheets"]) {
		sheet, ok := anyMap(rawSheet)
		if !ok {
			continue
		}
		selectedSheets++
		for _, rawRow := range anySlice(sheet["rows"]) {
			row, ok := anyMap(rawRow)
			if !ok {
				continue
			}
			selectedRows++
			selectedCells += len(anySlice(row["cells"]))
		}
	}
	omitted, _ := anyMap(projection["omitted"])
	return map[string]any{
		"evidence_schema_version": XLSXSheetEvidenceSchemaVersion,
		"selection_complete":      boolLikeValue(projection["selection_complete"]),
		"selected_sheets":         selectedSheets, "selected_rows": selectedRows, "selected_cells": selectedCells,
		"omitted_sheets": intLikeValue(omitted["sheets"]), "omitted_rows": intLikeValue(omitted["rows"]), "omitted_cells": intLikeValue(omitted["cells"]),
	}
}

func absInt(value int) int {
	if value < 0 {
		return -value
	}
	return value
}
