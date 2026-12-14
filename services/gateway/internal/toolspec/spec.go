// Package toolspec is the single declaration of every built-in tool's
// identity and static metadata: name, risk, approval requirement, execution
// grant, operator switches, outcome adapter, result category and approval
// wording.
//
// It is a leaf next to app, so every layer (toolhub, agent, gateway, channels,
// adapters, mocks and evals) names tools through these identifiers instead of
// restating string literals. The toolhub registry builds its definitions'
// metadata from the Specs here and refuses to start with a tool that has none;
// the tool's schema and executor stay with its implementation.
package toolspec

import (
	"slices"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

// Spec is the static metadata of one built-in tool.
type Spec struct {
	Name             string
	Risk             app.RiskLevel
	RequiresApproval bool
	// Grant is the execution authorization bit callers must hold; empty
	// means none.
	Grant app.ToolGrant
	// OperatorControls are the owner switches that govern the tool.
	OperatorControls []app.OperatorControl
	// OutcomeAdapter turns the tool's result into a typed Workflow outcome;
	// empty for tools no Workflow binds.
	OutcomeAdapter app.ToolOutcomeAdapter
	// ResultCategory classifies the tool result message the model sees.
	ResultCategory ResultCategory
	// Approval is the owner-facing wording of an approval for the tool.
	Approval Approval
}

// ResultCategory is the category of a model-visible tool result message.
type ResultCategory string

const (
	ResultGeneric          ResultCategory = "generic"
	ResultImage            ResultCategory = "image"
	ResultObservation      ResultCategory = "observation"
	ResultFile             ResultCategory = "file"
	ResultWeather          ResultCategory = "weather"
	ResultWebSearch        ResultCategory = "web_search"
	ResultBrowserRead      ResultCategory = "browser_read"
	ResultBrowser          ResultCategory = "browser"
	ResultDocumentMutation ResultCategory = "document_mutation"
	ResultExecution        ResultCategory = "execution"
)

var (
	controlWeb       = []app.OperatorControl{app.OperatorControlWebAccess}
	controlWebAction = []app.OperatorControl{app.OperatorControlWebAccess, app.OperatorControlExternalActions}
	controlFiles     = []app.OperatorControl{app.OperatorControlWorkspaceFiles}
	controlShell     = []app.OperatorControl{app.OperatorControlShellCommands}
	controlAction    = []app.OperatorControl{app.OperatorControlExternalActions}
)

func fileReader(name string, adapter app.ToolOutcomeAdapter, category ResultCategory) Spec {
	return Spec{Name: name, Risk: app.RiskRead, OperatorControls: controlFiles, OutcomeAdapter: adapter, ResultCategory: category}
}

func documentEditor(name string, category ResultCategory, approval Approval) Spec {
	return Spec{
		Name: name, Risk: app.RiskReversible, RequiresApproval: true, OperatorControls: controlFiles,
		OutcomeAdapter: app.OutcomeAdapterDocumentEdit, ResultCategory: category, Approval: approval,
	}
}

func browserTool(name string, risk app.RiskLevel, controls []app.OperatorControl, adapter app.ToolOutcomeAdapter) Spec {
	return Spec{Name: name, Risk: risk, OperatorControls: controls, OutcomeAdapter: adapter, ResultCategory: ResultBrowser}
}

func mcdTool(name string, risk app.RiskLevel, approval bool, grant app.ToolGrant, controls []app.OperatorControl) Spec {
	return Spec{Name: name, Risk: risk, RequiresApproval: approval, Grant: grant, OperatorControls: controls, OutcomeAdapter: app.OutcomeAdapterGeneric}
}

var specs = []Spec{
	{Name: WorkspaceDataAccess, Risk: app.RiskRead, OperatorControls: controlFiles},
	{Name: ObservationRead, Risk: app.RiskRead, OutcomeAdapter: app.OutcomeAdapterGeneric, ResultCategory: ResultObservation},
	fileReader(FilesSearch, app.OutcomeAdapterWorkspaceSearch, ResultFile),
	fileReader(FilesRead, app.OutcomeAdapterWorkspaceRead, ResultFile),
	{Name: FilesWriteDraft, Risk: app.RiskDraft, OperatorControls: controlFiles, OutcomeAdapter: app.OutcomeAdapterGeneric, ResultCategory: ResultDocumentMutation},
	{
		Name: FileDelete, Risk: app.RiskDangerous, RequiresApproval: true, OperatorControls: controlFiles, OutcomeAdapter: app.OutcomeAdapterGeneric,
		Approval: Approval{Summary: "Move file to SparkClaw trash: {path}", Action: "删除文件到回收区"},
	},
	fileReader(ImagesInspect, app.OutcomeAdapterWorkspaceRead, ResultImage),

	fileReader(DocumentOutline, app.OutcomeAdapterDocumentRetrieval, ""),
	fileReader(DocumentSearch, app.OutcomeAdapterDocumentRetrieval, ""),
	fileReader(DocumentReadRange, app.OutcomeAdapterDocumentRetrieval, ""),
	fileReader(DocumentSummarize, app.OutcomeAdapterDocumentRetrieval, ""),

	documentEditor(TextReplaceText, "", Approval{Summary: "修改文本文件内容：{path}"}),
	documentEditor(OfficeReplaceText, ResultDocumentMutation, Approval{Summary: "修改 Office 文档文本：{path}", Action: "替换 Office 文档中的指定文本"}),
	documentEditor(DOCXReplaceParagraph, ResultDocumentMutation, Approval{Summary: "修改 Word 文档段落：{path}", Action: "修改 Word 文档中的一段正文"}),
	documentEditor(DOCXInsertParagraph, ResultDocumentMutation, Approval{Summary: "在 Word 文档中插入段落：{path}", Action: "在 Word 文档中插入一段正文"}),
	documentEditor(DOCXDeleteParagraph, ResultDocumentMutation, Approval{Summary: "删除 Word 文档段落：{path}", Action: "删除 Word 文档中的一段正文"}),
	documentEditor(DOCXSetTextStyle, ResultDocumentMutation, Approval{Summary: "调整 Word 文档段落样式：{path}", Action: "调整 Word 文档段落样式"}),
	documentEditor(XLSXUpdateCell, ResultDocumentMutation, Approval{Summary: "修改 Excel 表格单元格：{path}"}),
	documentEditor(XLSXInsertRow, ResultDocumentMutation, Approval{Summary: "在 Excel 表格中插入行：{path}"}),
	documentEditor(XLSXDeleteRow, ResultDocumentMutation, Approval{Summary: "删除 Excel 表格行：{path}"}),
	documentEditor(XLSXUpdateRow, ResultDocumentMutation, Approval{Summary: "修改 Excel 表格行：{path}"}),
	documentEditor(XLSXAppendRow, ResultDocumentMutation, Approval{Summary: "在 Excel 表格末尾追加行：{path}"}),
	documentEditor(PPTXReplaceText, ResultDocumentMutation, Approval{Summary: "替换演示文稿中的明确文本：{path:trim}"}),
	documentEditor(PPTXAddSlide, ResultDocumentMutation, Approval{Summary: "在演示文稿第 {after_slide_index:int} 页后新增一页：{path:trim}"}),
	documentEditor(PPTXUpdateSlide, ResultDocumentMutation, Approval{Summary: "修改演示文稿第 {slide_index:int} 页：{path:trim}"}),
	documentEditor(PPTXUpdateDeck, ResultDocumentMutation, Approval{Composer: ComposerPPTXDeckSlides}),
	documentEditor(PPTXDuplicateSlide, ResultDocumentMutation, Approval{Summary: "复制演示文稿第 {slide_index:int} 页：{path:trim}"}),
	documentEditor(PPTXDeleteSlide, ResultDocumentMutation, Approval{Summary: "删除演示文稿第 {slide_index:int} 页：{path:trim}"}),
	fileReader(PDFExtractText, app.OutcomeAdapterWorkspaceRead, ResultDocumentMutation),
	documentEditor(PDFTransform, ResultDocumentMutation, Approval{Summary: "对 PDF 文档执行 {operation} 操作：{path}"}),

	{Name: WebSearch, Risk: app.RiskRead, OperatorControls: controlWeb, OutcomeAdapter: app.OutcomeAdapterWebSearch, ResultCategory: ResultWebSearch},
	{Name: WeatherLookup, Risk: app.RiskRead, OperatorControls: controlWeb, OutcomeAdapter: app.OutcomeAdapterWeatherPayload, ResultCategory: ResultWeather},
	{Name: MediaRenderWeatherCard, Risk: app.RiskDraft, OutcomeAdapter: app.OutcomeAdapterWeatherCard},
	{Name: BrowserRead, Risk: app.RiskRead, OperatorControls: controlWeb, OutcomeAdapter: app.OutcomeAdapterWebPage, ResultCategory: ResultBrowserRead},
	browserTool(BrowserIdentifyPublicTarget, app.RiskRead, controlWeb, app.OutcomeAdapterBrowserPublicTarget),
	browserTool(BrowserVisualInspect, app.RiskRead, controlWeb, app.OutcomeAdapterBrowserVisual),
	browserTool(BrowserStatus, app.RiskRead, controlWeb, app.OutcomeAdapterBrowserHealth),
	browserTool(BrowserListTabs, app.RiskRead, controlWeb, app.OutcomeAdapterBrowserTabs),
	browserTool(BrowserOpen, app.RiskRead, controlWeb, app.OutcomeAdapterBrowserOpen),
	browserTool(BrowserFocus, app.RiskRead, controlWeb, app.OutcomeAdapterBrowserFocus),
	browserTool(BrowserClose, app.RiskDraft, controlWeb, app.OutcomeAdapterBrowserClose),
	browserTool(BrowserNavigate, app.RiskRead, controlWeb, app.OutcomeAdapterBrowserNavigate),
	browserTool(BrowserSnapshot, app.RiskRead, controlWeb, app.OutcomeAdapterBrowserSnapshot),
	browserTool(BrowserScreenshot, app.RiskRead, controlWeb, app.OutcomeAdapterGeneric),
	browserTool(BrowserWait, app.RiskRead, controlWeb, app.OutcomeAdapterBrowserWait),
	browserTool(BrowserValidateTransition, app.RiskRead, controlWeb, app.OutcomeAdapterBrowserTransition),
	browserTool(BrowserAssessGoal, app.RiskRead, controlWeb, app.OutcomeAdapterBrowserGoal),
	browserTool(BrowserClick, app.RiskDraft, controlWebAction, app.OutcomeAdapterBrowserClick),
	browserTool(BrowserType, app.RiskDraft, controlWebAction, app.OutcomeAdapterBrowserForm),
	browserTool(BrowserSelect, app.RiskDraft, controlWebAction, app.OutcomeAdapterBrowserForm),
	browserTool(BrowserFinish, app.RiskRead, controlWeb, app.OutcomeAdapterBrowserLoopEnd),
	browserTool(BrowserRequestUser, app.RiskRead, controlWeb, app.OutcomeAdapterBrowserLoopEnd),
	browserTool(BrowserVisualLocate, app.RiskRead, controlWeb, app.OutcomeAdapterBrowserVisualLocate),
	browserTool(BrowserClickPoint, app.RiskDraft, controlWebAction, app.OutcomeAdapterBrowserClick),

	{
		Name: EmailSend, Risk: app.RiskDangerous, RequiresApproval: true, OperatorControls: controlAction,
		OutcomeAdapter: app.OutcomeAdapterBrowserEmailSend, Approval: Approval{Composer: ComposerEmailSend},
	},
	{Name: EmailRead, Risk: app.RiskRead, OutcomeAdapter: app.OutcomeAdapterBrowserEmailRead},
	{Name: EmailList, Risk: app.RiskRead, OutcomeAdapter: app.OutcomeAdapterEmailList},

	mcdTool(MCDSelectionRead, app.RiskRead, false, app.ToolGrantMCDSelection, nil),
	mcdTool(MCDCartRead, app.RiskRead, false, app.ToolGrantMCDSelection, nil),
	mcdTool(MCDCartWrite, app.RiskReversible, false, app.ToolGrantMCDSelection, controlAction),
	mcdTool(MCDQuotePrepare, app.RiskRead, false, app.ToolGrantMCDPrepare, nil),
	func() Spec {
		spec := mcdTool(MCDPurchaseCommit, app.RiskDangerous, true, app.ToolGrantMCDPurchase, controlAction)
		spec.Approval = Approval{Composer: ComposerMCDPayment}
		return spec
	}(),
	mcdTool(MCDPurchaseStatus, app.RiskRead, false, app.ToolGrantMCDStatus, nil),

	{Name: MedicineBoxRead, Risk: app.RiskRead, OutcomeAdapter: app.OutcomeAdapterGeneric},
	{Name: MedicineBoxWrite, Risk: app.RiskReversible, OutcomeAdapter: app.OutcomeAdapterGeneric, Approval: Approval{Composer: ComposerMedicineBatch}},
	{Name: MedicineDrugInfo, Risk: app.RiskRead, OutcomeAdapter: app.OutcomeAdapterGeneric},

	{Name: MemorySearch, Risk: app.RiskRead},
	{Name: MemoryWriteCandidate, Risk: app.RiskDraft},
	{Name: MemoryPropose, Risk: app.RiskDraft},
	{
		Name: MemoryWriteSensitive, Risk: app.RiskDangerous, RequiresApproval: true,
		Approval: Approval{Summary: "Write sensitive memory after owner approval", Action: "写入敏感记忆"},
	},

	{Name: RemindersCreate, Risk: app.RiskReversible, OutcomeAdapter: app.OutcomeAdapterGeneric},
	{Name: RemindersList, Risk: app.RiskRead, OutcomeAdapter: app.OutcomeAdapterScheduleList},
	{Name: RemindersUpdate, Risk: app.RiskReversible, OutcomeAdapter: app.OutcomeAdapterScheduleChange},
	{Name: RemindersCancel, Risk: app.RiskReversible, OutcomeAdapter: app.OutcomeAdapterScheduleChange, Approval: Approval{Composer: ComposerReminderCancel}},

	{
		Name: ShellExecSandboxed, Risk: app.RiskDangerous, RequiresApproval: true, OperatorControls: controlShell, ResultCategory: ResultExecution,
		Approval: Approval{Summary: "Run sandboxed shell command: {command}", Action: "执行一条沙箱命令"},
	},
	{Name: AIChatExport, Risk: app.RiskDraft, OutcomeAdapter: app.OutcomeAdapterGeneric},
	{Name: NotifyAskApproval, Risk: app.RiskDraft, OutcomeAdapter: app.OutcomeAdapterGeneric},
}

var byName = func() map[string]int {
	index := make(map[string]int, len(specs))
	for i, spec := range specs {
		if spec.Name == "" || spec.Risk == "" {
			panic("toolspec: incomplete spec " + spec.Name)
		}
		if _, duplicate := index[spec.Name]; duplicate {
			panic("toolspec: tool " + spec.Name + " is declared twice")
		}
		if spec.ResultCategory == "" {
			specs[i].ResultCategory = ResultGeneric
		}
		index[spec.Name] = i
	}
	return index
}()

// Lookup returns the Spec of a built-in tool.
func Lookup(name string) (Spec, bool) {
	i, ok := byName[name]
	if !ok {
		return Spec{}, false
	}
	return clone(specs[i]), true
}

// All returns every Spec in declaration order.
func All() []Spec {
	all := make([]Spec, len(specs))
	for i, spec := range specs {
		all[i] = clone(spec)
	}
	return all
}

// Names returns every built-in tool name in declaration order.
func Names() []string {
	names := make([]string, len(specs))
	for i, spec := range specs {
		names[i] = spec.Name
	}
	return names
}

func clone(spec Spec) Spec {
	spec.OperatorControls = slices.Clone(spec.OperatorControls)
	return spec
}
