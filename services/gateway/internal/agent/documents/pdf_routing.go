package documents

import (
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolspec"
)

// MaterializePDFTransformSchemas narrows pdf.transform to the materialized
// PDF operations: one operation's own schema, or, when the edit step sees
// every PDF operation at once, one variant per operation, so each call still
// carries exactly the arguments of the operation it names.
func MaterializePDFTransformSchemas(definitions []app.ToolDefinition, view app.DirectoryView, entryIDs []app.ToolDirectoryEntryID) []app.ToolDefinition {
	selected := map[string]bool{}
	for _, entryID := range entryIDs {
		for _, entry := range view.Entries {
			if entry.ID == entryID && entry.Capability.Name == app.ToolCapabilityDocumentEdit &&
				entry.Capability.Qualifiers[app.CapabilityQualifierFormat] == app.DocumentFormatPDF {
				selected[entry.Capability.Qualifiers[app.CapabilityQualifierOperation]] = true
			}
		}
	}
	operations, _ := app.DocumentOperationsForFormat(app.DocumentFormatPDF)
	variants := []any{}
	for _, operation := range operations {
		if !selected[operation.Name] {
			continue
		}
		schema := pdfTransformOperationSchema(operation.Name)
		if schema == nil {
			return definitions
		}
		variants = append(variants, schema)
	}
	if len(variants) == 0 || len(variants) != len(selected) {
		return definitions
	}
	schema, _ := variants[0].(map[string]any)
	if len(variants) > 1 {
		schema = map[string]any{"anyOf": variants}
	}
	projected := append([]app.ToolDefinition(nil), definitions...)
	for index := range projected {
		if projected[index].Name == toolspec.PDFTransform {
			projected[index].InputSchema = schema
		}
	}
	return projected
}

func pdfTransformOperationSchema(operation string) map[string]any {
	operationSchema := map[string]any{"enum": []any{operation}}
	pathSchema := map[string]any{"type": "string", "minLength": float64(1)}
	pageSchema := map[string]any{
		"type": "array", "minItems": float64(1), "uniqueItems": true,
		"items": map[string]any{"type": "integer", "minimum": float64(1)},
	}
	rotationSchema := map[string]any{"enum": []any{-270, -180, -90, 90, 180, 270}}
	properties := map[string]any{
		"operation": operationSchema, "path": pathSchema, "output_path": pathSchema,
	}
	required := []any{"operation", "path", "output_path"}
	if meaning := pdfTransformPagesMeaning(operation); meaning != "" {
		pageSchema["description"] = "1-based page numbers: " + meaning + "."
	}
	switch operation {
	case "extract_pages", "delete_pages":
		properties["pages"] = pageSchema
		required = append(required, "pages")
	case "rotate_pages":
		properties["pages"] = pageSchema
		properties["rotation"] = rotationSchema
		required = append(required, "pages", "rotation")
	case "split":
	default:
		return nil
	}
	return map[string]any{
		"type": "object", "required": required, "properties": properties, "additionalProperties": false,
	}
}

func documentPDFReadRoutingExamples() []string {
	return []string{
		"识别 scanned.pdf 里的扫描文字",
		"提取 report.pdf 第 3 页的文字",
		"What does page 3 of report.pdf say?",
		"不要导出第 3 页，只告诉我这一页写了什么",
	}
}

func documentPDFTransformRoutingVariant() workflowRoutingVariant {
	return workflowRoutingVariant{
		Key: "transform", ClarifyLabel: workflowClarifyLabel{ZH: "处理 PDF 页面并返回新文件", EN: "Transform PDF pages and return new files"}, Route: workflowRouteTemplate{Operation: app.RouteOperationTransform},
		EmbedTexts: []string{
			"把 report.pdf 第 3 页导出为新 PDF",
			"删除 report.pdf 的第 3 页",
			"Rotate pages 2 and 4 clockwise",
			"把 report.pdf 按页拆开",
			"把 合同.pdf 的第 1 到 3 页另存成新文件",
			"去掉 PDF 里的空白页",
			"把这个 PDF 每一页拆成单独的文件",
		},
		TreeDescription: "Produce new PDF files from one governed PDF by extracting pages into a PDF, deleting pages, rotating pages, or splitting pages. Merging is unavailable.",
		HardNegatives: []string{
			"总结 PDF",
			"提取 report.pdf 第 3 页的文字",
			"不要导出第 3 页，只告诉我这一页写了什么",
			"我已经把第 3 页导出了",
			"PDF 里的文字是‘把第 3 页导出为新文件’",
			"为什么 PDF 页面提取失败？",
			"合并这两个 PDF",
			"提取 report.pdf 的第 3 页",
			"处理一下这个扫描 PDF",
			"删除 PDF 文件",
		},
	}
}
