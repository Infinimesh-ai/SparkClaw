package documents

func documentDOCXEditRoutingExamples() []string {
	return []string{
		"修改这个 Word 文档",
		"Replace every exact occurrence of the old product name in report.docx",
		"改写 季度报告.docx 第 4 段的总结内容",
		"在 report.docx 第 2 段后插入一个新段落",
		"删除 合同.docx 第 5 段，但保留文档文件",
		"给 周报.docx 第 3 段的文字加粗",
	}
}

func documentDOCXEditRoutingHardNegatives() []string {
	return []string{
		"总结 report.docx，不要修改内容",
		"Summarize report.docx without changing it",
		"从工作区删除 report.docx 文件",
		"新建一个 Word 文档",
		"点击当前 Word 在线页面的粗体按钮",
	}
}
