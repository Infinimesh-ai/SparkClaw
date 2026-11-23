package agent

import "github.com/Chiiz0/SparkClaw/services/gateway/internal/app"

func documentReadRoutingSemantics() workflowRoutingSemantics {
	embedTexts := []string{"读取这个文档"}
	embedTexts = append(embedTexts, documentPDFReadRoutingExamples()...)
	embedTexts = append(embedTexts, documentXLSXReadRoutingExamples()...)
	embedTexts = append(embedTexts, documentPPTXReadRoutingExamples()...)
	embedTexts = append(embedTexts, "检查工作区中的 notes.md")
	embedTexts = append(embedTexts, documentImageReadRoutingExamples()...)
	return workflowRoutingSemantics{Variants: []workflowRoutingVariant{{
		Key: "read", ClarifyLabel: workflowClarifyLabel{ZH: "阅读并说明文档内容", EN: "Read and explain the document"}, Route: workflowRouteTemplate{Operation: app.RouteOperationRead},
		EmbedTexts: embedTexts,
		TreeDescription: "Read, inspect, summarize, explain, recognize scanned text, or extract the text of a page from exactly one governed workspace document or attachment without modifying it. " +
			"This includes an image, photo, or screenshot attached in the current turn or named in the workspace: describe what it shows, read the text in it, or answer a question about its content. " +
			"Optional OCR is evidence inside this workflow, not a separate route. Exporting a page as a new PDF is a transform. " +
			"A question about images or photography in general, with no attached or named image, is not document reading.",
		HardNegatives: []string{
			"修改这个文档", "打开网页", "搜索整个代码仓库", "创建一个新文件",
			"把 report.pdf 第 3 页导出为新 PDF", "删除 report.pdf 的第 3 页", "旋转 PDF 页面", "把 PDF 按页拆开",
			"提取 report.pdf 的第 3 页", "处理一下这个扫描 PDF",
			"常见的图片格式有哪些", "教我怎么修图", "How do I make an image file smaller?",
		},
	}}}
}

// documentImageReadRoutingExamples are questions about one attached image,
// photo or screenshot; images.inspect reads them inside document.read.
func documentImageReadRoutingExamples() []string {
	return []string{
		"这张图里是什么", "图片里写了什么", "看看这张截图说的是什么", "识别照片上的文字", "这张照片里有几个人",
		"Describe this picture", "What does this screenshot say?", "Read the text in this photo", "What is shown in the attached image?",
	}
}

func documentEditRoutingSemantics() workflowRoutingSemantics {
	embedTexts := []string{}
	embedTexts = append(embedTexts, documentDOCXEditRoutingExamples()...)
	embedTexts = append(embedTexts, documentXLSXEditRoutingExamples()...)
	embedTexts = append(embedTexts, documentPPTXEditRoutingExamples()...)
	embedTexts = append(embedTexts, "Edit notes.md and replace the heading")
	hardNegatives := []string{"读取并总结文档", "删除整个文件", "创建新文档", "新建一个演示文稿", "修改网页内容"}
	hardNegatives = append(hardNegatives, documentDOCXEditRoutingHardNegatives()...)
	return workflowRoutingSemantics{Variants: []workflowRoutingVariant{
		{
			Key: "edit", ClarifyLabel: workflowClarifyLabel{ZH: "修改文档并返回新版本", EN: "Edit the document and return a new version"}, Route: workflowRouteTemplate{Operation: app.RouteOperationEdit},
			EmbedTexts:      embedTexts,
			TreeDescription: "Edit a copy of one governed text, Word, spreadsheet, or presentation document. The request changes document content rather than deleting the file itself.",
			HardNegatives:   hardNegatives,
		},
		documentPDFTransformRoutingVariant(),
	}}
}
