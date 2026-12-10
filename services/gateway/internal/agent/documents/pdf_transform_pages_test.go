package documents

import (
	"slices"
	"strings"
	"testing"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

func TestRequestedPDFPagesReadsOneExplicitPageGroup(t *testing.T) {
	cases := map[string][]int{
		"把 uploads/合同.pdf 的第 2 页删掉":      {2},
		"把这个 PDF 的第 2 页删掉。":              {2},
		"删除 report-3.pdf 的第二页":           {2},
		"删除第1、3页":                        {1, 3},
		"把第 2 到 4 页导出为新 PDF":             {2, 3, 4},
		"删除第十二页":                         {12},
		"Delete page 2 of report.pdf":    {2},
		"Rotate pages 2 and 4 clockwise": {2, 4},
		"extract pages 3-5":              {3, 4, 5},
	}
	for request, want := range cases {
		got, ok := requestedPDFPages(request)
		if !ok || !slices.Equal(got, want) {
			t.Errorf("%q: got %v %v, want %v", request, got, ok, want)
		}
	}
	for _, request := range []string{
		"只保留第 2 页",         // keep semantics
		"删除除了第 1 页以外的所有页",  // exclusion
		"删除最后一页",           // relative position
		"删除第 2 页，再旋转第 3 页", // two groups
		"Keep page 2 and delete the rest",
		"把 report-3.pdf 按页拆开", // no page group
	} {
		if got, ok := requestedPDFPages(request); ok {
			t.Errorf("%q should be left to the model, got %v", request, got)
		}
	}
}

func TestValidatePDFTransformRequestPagesRejectsRemainingPages(t *testing.T) {
	request := "把这个 PDF 的第 2 页删掉。"
	err := ValidatePDFTransformRequestPages(request, app.DocumentOperationDeletePages, map[string]any{"pages": []any{float64(1), float64(3)}})
	if err == nil || !strings.Contains(err.Error(), "pages to remove") || !strings.Contains(err.Error(), "[2]") {
		t.Fatalf("remaining pages were accepted as pages to delete: %v", err)
	}
	if err := ValidatePDFTransformRequestPages(request, app.DocumentOperationDeletePages, map[string]any{"pages": []any{float64(2)}}); err != nil {
		t.Fatalf("the requested page was rejected: %v", err)
	}
	if err := ValidatePDFTransformRequestPages("只保留第 2 页", app.DocumentOperationDeletePages, map[string]any{"pages": []any{float64(1), float64(3)}}); err != nil {
		t.Fatalf("a keep request was second-guessed: %v", err)
	}
	if err := ValidatePDFTransformRequestPages(request, app.DocumentOperationSplit, map[string]any{}); err != nil {
		t.Fatalf("split takes no pages: %v", err)
	}
}

func TestPDFTransformSchemaDescribesPagesPerOperation(t *testing.T) {
	for operation, phrase := range map[string]string{
		app.DocumentOperationDeletePages:  "pages to remove",
		app.DocumentOperationExtractPages: "pages to copy",
		app.DocumentOperationRotatePages:  "pages to rotate",
	} {
		schema := pdfTransformOperationSchema(operation)
		pages, _ := schema["properties"].(map[string]any)["pages"].(map[string]any)
		if description, _ := pages["description"].(string); !strings.Contains(description, phrase) {
			t.Errorf("%s pages description %q does not say %q", operation, description, phrase)
		}
	}
}
