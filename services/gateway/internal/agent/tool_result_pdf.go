package agent

import (
	"strings"

	documentworkflow "github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/documents"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolspec"
)

func projectPDFReadCoverage(call app.ToolCall, output map[string]any) workflowprofile.DocumentReadCoverage {
	document, _ := anyMap(output["document"])
	format := strings.ToLower(strings.TrimSpace(firstNonEmptyString(document["format"], output["kind"])))
	if call.Tool != toolspec.PDFExtractText && format != app.DocumentFormatPDF {
		return workflowprofile.DocumentReadCoverage{}
	}
	stats, _ := anyMap(document["stats"])
	readComplete := false
	if value, ok := output["read_complete"]; ok {
		readComplete = boolLikeValue(value)
	} else if value, ok := stats["read_complete"]; ok {
		readComplete = boolLikeValue(value)
	} else {
		readComplete = fileReadComplete(output)
	}
	status := strings.ToLower(strings.TrimSpace(firstNonEmptyString(output["coverage_status"], stats["coverage_status"])))
	if status == "" {
		status = "partial"
		if readComplete {
			status = "complete"
		} else if strings.TrimSpace(firstNonEmptyString(output["content"])) == "" {
			status = "unavailable"
		}
	}
	missing := documentworkflow.PDFIntegerList(firstNonNil(output["missing_page_indexes"], stats["missing_page_indexes"]))
	counts := map[string]int{}
	if values, ok := anyMap(firstNonNil(output["page_status_counts"], stats["page_status_counts"])); ok {
		for key, value := range values {
			counts[key] = intLikeValue(value)
		}
	}
	totalPages := intLikeValue(stats["pages"])
	if totalPages == 0 {
		totalPages = len(anySlice(document["pages"]))
	}
	return workflowprofile.DocumentReadCoverage{
		Applies: true, ReadComplete: readComplete, CoverageStatus: status, TotalPages: totalPages,
		MissingPageIndexes: missing, PageStatusCounts: counts,
	}
}
