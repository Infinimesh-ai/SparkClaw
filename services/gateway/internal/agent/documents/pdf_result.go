package documents

import (
	"fmt"
	"sort"
	"strings"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
)

type DocumentReadCoverage = workflowprofile.DocumentReadCoverage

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
