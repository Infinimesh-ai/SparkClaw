package documents

import (
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

func documentReadRoutingSemantics() workflowRoutingSemantics {
	embedTexts := []string{"帮我看看这份文件讲了什么"}
	embedTexts = append(embedTexts, documentPDFReadRoutingExamples()...)
	embedTexts = append(embedTexts, documentXLSXReadRoutingExamples()...)
	embedTexts = append(embedTexts, documentPPTXReadRoutingExamples()...)
	embedTexts = append(embedTexts, documentImageReadRoutingExamples()...)
	return workflowRoutingSemantics{Variants: []workflowRoutingVariant{{
		Key: "read", ClarifyLabel: workflowClarifyLabel{ZH: "阅读并说明文档内容", EN: "Read and explain the document"}, Route: workflowRouteTemplate{Operation: app.RouteOperationRead},
		EmbedTexts: embedTexts,
		TreeDescription: "Read governed workspace documents or attachments (one, or up to eight named together) without changing them: summarize, explain, inspect structure, read a page's text, or recognize scanned text with optional OCR. " +
			"This includes an image, photo, or screenshot attached in the current turn or named in the workspace: describe what it shows, read the text in it, or answer any question about its content.",
		HardNegatives: []string{
			"修改这个文档", "把 report.pdf 第 3 页导出为新 PDF", "删除 report.pdf 的第 3 页", "把 PDF 按页拆开", "提取 report.pdf 的第 3 页",
			"处理一下这个扫描 PDF", "常见的图片格式有哪些", "How do I make an image file smaller?", "打开这个网页链接", "新建一个文件",
		},
	}}}
}

// documentImageReadRoutingExamples are questions about one attached image,
// photo or screenshot; images.inspect reads them inside document.read.
func documentImageReadRoutingExamples() []string {
	return []string{"这张图里是什么", "看看这张截图说的是什么", "识别照片上的文字"}
}

func documentEditRoutingSemantics() workflowRoutingSemantics {
	embedTexts := []string{}
	embedTexts = append(embedTexts, documentDOCXEditRoutingExamples()...)
	embedTexts = append(embedTexts, documentXLSXEditRoutingExamples()...)
	embedTexts = append(embedTexts, documentPPTXEditRoutingExamples()...)
	embedTexts = append(embedTexts, "Edit notes.md and replace the heading")
	hardNegatives := []string{"新建一个演示文稿", "修改网页内容", "把 PDF 第 2 页旋转一下", "帮我润色这段话：我们下周见"}
	hardNegatives = append(hardNegatives, documentDOCXEditRoutingHardNegatives()...)
	return workflowRoutingSemantics{Variants: []workflowRoutingVariant{
		{
			Key: "edit", ClarifyLabel: workflowClarifyLabel{ZH: "修改文档并返回新版本", EN: "Edit the document and return a new version"}, Route: workflowRouteTemplate{Operation: app.RouteOperationEdit},
			EmbedTexts:      embedTexts,
			TreeDescription: "Edit a copy of one governed text, Word, spreadsheet, or presentation document and return the new version. It changes content; the file itself is kept.",
			HardNegatives:   hardNegatives,
		},
		documentPDFTransformRoutingVariant(),
	}}
}
