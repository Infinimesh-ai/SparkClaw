package documents

import (
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

type DocumentReadCoverage struct {
	Applies            bool
	ReadComplete       bool
	CoverageStatus     string
	TotalPages         int
	MissingPageIndexes []int
	PageStatusCounts   map[string]int
}

func (coverage DocumentReadCoverage) Attributes() map[string]string {
	if !coverage.Applies {
		return nil
	}
	attributes := map[string]string{
		"read_complete":   strconv.FormatBool(coverage.ReadComplete),
		"coverage_status": coverage.CoverageStatus,
		"total_pages":     strconv.Itoa(coverage.TotalPages),
	}
	if raw, err := json.Marshal(coverage.MissingPageIndexes); err == nil {
		attributes["missing_page_indexes"] = string(raw)
	}
	if raw, err := json.Marshal(coverage.PageStatusCounts); err == nil {
		attributes["page_status_counts"] = string(raw)
	}
	return attributes
}

func (coverage DocumentReadCoverage) Manifest() string {
	if !coverage.Applies {
		return ""
	}
	parts := []string{
		"read_complete=" + strconv.FormatBool(coverage.ReadComplete),
		"coverage_status=" + coverage.CoverageStatus,
		"total_pages=" + strconv.Itoa(coverage.TotalPages),
		fmt.Sprintf("missing_page_indexes=%v", coverage.MissingPageIndexes),
	}
	keys := make([]string, 0, len(coverage.PageStatusCounts))
	for key := range coverage.PageStatusCounts {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	counts := make([]string, 0, len(keys))
	for _, key := range keys {
		counts = append(counts, fmt.Sprintf("%s:%d", key, coverage.PageStatusCounts[key]))
	}
	parts = append(parts, "page_status_counts={"+strings.Join(counts, ",")+"}")
	return strings.Join(parts, " ")
}

func PDFIntegerList(value any) []int {
	values := anySlice(value)
	out := make([]int, 0, len(values))
	for _, item := range values {
		if index := intLikeValue(item); index > 0 {
			out = append(out, index)
		}
	}
	sort.Ints(out)
	return out
}

func DocumentPageEvidence(document map[string]any) string {
	pages, ok := document["pages"].([]any)
	if !ok || len(pages) == 0 {
		return ""
	}
	lines := []string{}
	for i, item := range pages {
		if i >= 5 {
			break
		}
		page, ok := anyMap(item)
		if !ok {
			continue
		}
		text := strings.TrimSpace(stringValue(page["text"]))
		if text == "" {
			continue
		}
		pageNumber := firstNonEmptyString(page["index"], page["page"])
		if pageNumber == "" || pageNumber == "<nil>" {
			pageNumber = fmt.Sprintf("%d", i+1)
		}
		status := firstNonEmptyString(page["text_status"])
		source := firstNonEmptyString(page["text_source"])
		prefix := fmt.Sprintf("page %s", pageNumber)
		if status != "" {
			prefix += " status=" + status
		}
		if source != "" {
			prefix += " source=" + source
		}
		lines = append(lines, prefix+": "+text)
	}
	return strings.Join(lines, "\n")
}
