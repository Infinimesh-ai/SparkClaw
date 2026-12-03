package agent

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

// pdf.transform takes page numbers whose meaning depends on the operation: a
// model asked to "delete page 2" of a three-page PDF has answered with the
// pages that remain ([1, 3]), and an approved run then removed the wrong
// pages. When the request names its pages once and plainly, the call must list
// exactly those pages.

const pdfPagesContradictRequest = "pdf_pages_contradict_request"

var (
	pdfRequestPageKeepWords = []string{
		"保留", "只留", "留下", "只要", "除了", "除去", "以外", "之外", "其余", "其他", "其它", "剩下", "剩余", "以后", "之后", "以前", "之前", "最后", "倒数",
		"keep", "except", "other than", "all but", "remaining", "rest of", "besides", "last", "after", "before",
	}
	pdfChinesePageGroup = regexp.MustCompile(`第\s*([0-9一二两三四五六七八九十百]+(?:\s*(?:[、,，和及与跟]|以及|-|—|–|~|～|到|至)\s*第?\s*[0-9一二两三四五六七八九十百]+)*)\s*页`)
	pdfEnglishPageGroup = regexp.MustCompile(`(?i)\bpages?\s+(\d+(?:\s*(?:,|&|-|–|\band\b|\bto\b|\bthrough\b)\s*\d+)*)\b`)
	pdfPageGroupSplit   = regexp.MustCompile(`(?i)\s*(?:[、,，和及与跟&]|以及|\band\b)\s*`)
	pdfPageRangeSplit   = regexp.MustCompile(`(?i)\s*(?:-|—|–|~|～|到|至|\bto\b|\bthrough\b)\s*`)
)

// requestedPDFPages returns the page numbers named by the request when it
// names exactly one page group ("第 2 页", "第 1、3 页", "pages 2-4") and says
// nothing about keeping, excluding or counting from the end. Otherwise the
// request is left to the model.
func requestedPDFPages(request string) ([]int, bool) {
	lower := strings.ToLower(request)
	for _, word := range pdfRequestPageKeepWords {
		if strings.Contains(lower, word) {
			return nil, false
		}
	}
	groups := append(pdfChinesePageGroup.FindAllStringSubmatch(request, -1), pdfEnglishPageGroup.FindAllStringSubmatch(request, -1)...)
	if len(groups) != 1 {
		return nil, false
	}
	pages := []int{}
	for _, item := range pdfPageGroupSplit.Split(strings.TrimSpace(groups[0][1]), -1) {
		item = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(item), "第"))
		if item == "" {
			continue
		}
		bounds := pdfPageRangeSplit.Split(item, -1)
		if len(bounds) > 2 {
			return nil, false
		}
		first, ok := pdfPageNumber(bounds[0])
		if !ok {
			return nil, false
		}
		last := first
		if len(bounds) == 2 {
			if last, ok = pdfPageNumber(bounds[1]); !ok || last < first || last-first > 500 {
				return nil, false
			}
		}
		for page := first; page <= last; page++ {
			if !slices.Contains(pages, page) {
				pages = append(pages, page)
			}
		}
	}
	slices.Sort(pages)
	return pages, len(pages) > 0
}

func pdfPageNumber(text string) (int, bool) {
	text = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(text), "第"))
	if value, err := strconv.Atoi(text); err == nil {
		return value, value > 0
	}
	digits := map[rune]int{'一': 1, '二': 2, '两': 2, '三': 3, '四': 4, '五': 5, '六': 6, '七': 7, '八': 8, '九': 9}
	total, current := 0, 0
	for _, char := range text {
		switch {
		case digits[char] > 0:
			current = digits[char]
		case char == '十':
			if current == 0 {
				current = 1
			}
			total += current * 10
			current = 0
		case char == '百':
			if current == 0 {
				current = 1
			}
			total += current * 100
			current = 0
		default:
			return 0, false
		}
	}
	total += current
	return total, total > 0
}

func pdfTransformPagesMeaning(operation string) string {
	switch operation {
	case app.DocumentOperationDeletePages:
		return "the pages to remove; every other page stays in the new copy"
	case app.DocumentOperationExtractPages:
		return "the pages to copy into the new PDF; every other page is left out"
	case app.DocumentOperationRotatePages:
		return "the pages to rotate; every other page keeps its orientation"
	default:
		return ""
	}
}

func validatePDFTransformRequestPages(request, operation string, args map[string]any) error {
	// All pdf.transform capabilities share one tool, so the operation the
	// runtime bound into the arguments is the selected one.
	if bound, _ := args["operation"].(string); strings.TrimSpace(bound) != "" {
		operation = strings.TrimSpace(bound)
	}
	meaning := pdfTransformPagesMeaning(operation)
	if meaning == "" {
		return nil
	}
	requested, ok := requestedPDFPages(request)
	if !ok {
		return nil
	}
	supplied := []int{}
	for _, raw := range anySliceValue(args["pages"]) {
		page, ok := pdfArgumentPage(raw)
		if !ok {
			return nil // the tool schema rejects malformed pages
		}
		if !slices.Contains(supplied, page) {
			supplied = append(supplied, page)
		}
	}
	slices.Sort(supplied)
	if slices.Equal(supplied, requested) {
		return nil
	}
	return fmt.Errorf("pdf.transform %s pages are %s; the request names page(s) %s, so pages must be %s, not %s",
		operation, meaning, pdfPageList(requested), pdfPageList(requested), pdfPageList(supplied))
}

func pdfArgumentPage(raw any) (int, bool) {
	switch value := raw.(type) {
	case int:
		return value, value > 0
	case int64:
		return int(value), value > 0
	case float64:
		return int(value), value > 0 && value == float64(int(value))
	default:
		return 0, false
	}
}

func anySliceValue(raw any) []any {
	switch value := raw.(type) {
	case []any:
		return value
	case []int:
		out := make([]any, len(value))
		for index, item := range value {
			out[index] = item
		}
		return out
	case []float64:
		out := make([]any, len(value))
		for index, item := range value {
			out[index] = item
		}
		return out
	default:
		return nil
	}
}

func pdfPageList(pages []int) string {
	parts := make([]string, len(pages))
	for index, page := range pages {
		parts[index] = strconv.Itoa(page)
	}
	return "[" + strings.Join(parts, ", ") + "]"
}

func (r Runtime) validatePDFTransformEvidence(_ context.Context, run app.AgentRun, operation string, args map[string]any) error {
	if run.Workflow == nil {
		return nil
	}
	return validatePDFTransformRequestPages(run.Workflow.Route.Slots.Query, operation, args)
}
