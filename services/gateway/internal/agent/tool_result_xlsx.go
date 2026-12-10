package agent

import (
	"encoding/json"
	"sort"
	"strings"

	documentworkflow "github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/documents"
)

func xlsxSheetEvidenceProjection(output map[string]any, ownerRequest string, maxBytes int) string {
	document, ok := anyMap(output["document"])
	if !ok || !strings.EqualFold(strings.TrimSpace(stringValue(document["format"])), "xlsx") || maxBytes <= 0 {
		return ""
	}
	sourceComplete := fileReadComplete(output)
	rawSheets := anySlice(document["sheets"])
	projectedSheets := make([]map[string]any, 0, len(rawSheets))
	totalRows, totalCells := 0, 0
	for offset, rawSheet := range rawSheets {
		sheet, ok := anyMap(rawSheet)
		if !ok {
			continue
		}
		index := intLikeValue(sheet["index"])
		if index <= 0 {
			index = offset + 1
		}
		projectedSheets = append(projectedSheets, map[string]any{
			"name": stringValue(sheet["name"]), "index": index,
			"state": firstNonNil(sheet["state"], documentworkflow.XLSXSheetState(sheet)), "rows": []any{},
		})
		for _, rawRow := range anySlice(sheet["rows"]) {
			row, ok := anyMap(rawRow)
			if !ok {
				continue
			}
			totalRows++
			totalCells += len(anySlice(row["cells"]))
		}
	}
	projection := map[string]any{
		"schema_version":     documentworkflow.XLSXSheetEvidenceSchemaVersion,
		"source_complete":    sourceComplete,
		"selection_complete": true,
		"sheets":             documentworkflow.XLSXSheetMapsAsAny(projectedSheets),
		"omitted":            map[string]any{"sheets": 0, "rows": totalRows, "cells": totalCells, "reason": ""},
	}
	baseRaw, _ := json.Marshal(projection)
	if len(baseRaw) > maxBytes {
		return documentworkflow.XLSXMinimalEvidenceProjection(sourceComplete, len(projectedSheets), totalRows, totalCells, maxBytes)
	}

	candidates := documentworkflow.XLSXEvidenceCandidates(rawSheets, ownerRequest)
	includedRows, includedCells := 0, 0
	for _, candidate := range candidates {
		rows := projectedSheets[candidate.Sheet]["rows"].([]any)
		projectedRow := documentworkflow.XLSXProjectEvidenceRow(candidate.Row)
		projectedSheets[candidate.Sheet]["rows"] = append(rows, projectedRow)
		rowCells := len(anySlice(projectedRow["cells"]))
		documentworkflow.XLSXUpdateProjectionOmissions(projection, totalRows, totalCells, includedRows+1, includedCells+rowCells)
		raw, _ := json.Marshal(projection)
		if len(raw) <= maxBytes {
			includedRows++
			includedCells += rowCells
			continue
		}
		projectedSheets[candidate.Sheet]["rows"] = rows
		documentworkflow.XLSXUpdateProjectionOmissions(projection, totalRows, totalCells, includedRows, includedCells)
		if candidate.Mandatory {
			projection["selection_complete"] = false
		}
	}
	for _, sheet := range projectedSheets {
		rows := sheet["rows"].([]any)
		sort.SliceStable(rows, func(i, j int) bool {
			left, _ := anyMap(rows[i])
			right, _ := anyMap(rows[j])
			return intLikeValue(left["index"]) < intLikeValue(right["index"])
		})
	}
	if projection["selection_complete"] == false {
		projection["omitted"].(map[string]any)["reason"] = "required_target_exceeds_budget"
	}
	raw, _ := json.Marshal(projection)
	if len(raw) > maxBytes {
		projection["omitted"].(map[string]any)["reason"] = ""
		raw, _ = json.Marshal(projection)
	}
	if len(raw) > maxBytes {
		return documentworkflow.XLSXMinimalEvidenceProjection(sourceComplete, len(projectedSheets), totalRows, totalCells, maxBytes)
	}
	return string(raw)
}

func xlsxDocumentReadEvidence(output map[string]any, ownerRequest string, maxBytes int) []toolEvidence {
	text := xlsxSheetEvidenceProjection(output, ownerRequest, maxBytes)
	if text == "" {
		return nil
	}
	fields := documentworkflow.XLSXEvidenceAuditFields(text)
	omitted := intLikeValue(fields["omitted_rows"]) > 0 || intLikeValue(fields["omitted_cells"]) > 0
	return []toolEvidence{{
		Kind: "document.xlsx_sheets", Text: text, Excerpt: omitted, Omitted: omitted,
		SourceTruncated: !fileReadComplete(output), ReadComplete: fileReadComplete(output),
	}}
}
