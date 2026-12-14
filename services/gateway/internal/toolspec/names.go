package toolspec

// Built-in tool names. Every name here has exactly one Spec in specs; the
// toolhub registry refuses a tool without one, and a test refuses a Spec
// without a registered tool.
const (
	// Workspace and governed files.
	WorkspaceDataAccess = "workspace.data.access"
	ObservationRead     = "observation.read"
	FilesSearch         = "files.search"
	FilesRead           = "files.read"
	FilesWriteDraft     = "files.write_draft"
	FileDelete          = "file.delete"
	ImagesInspect       = "images.inspect"

	// Document retrieval over the index of a large document.
	DocumentOutline   = "document.outline"
	DocumentSearch    = "document.search"
	DocumentReadRange = "document.read_range"
	DocumentSummarize = "document.summarize"

	// Document editors.
	TextReplaceText      = "text.replace_text"
	OfficeReplaceText    = "office.replace_text"
	DOCXReplaceParagraph = "docx.replace_paragraph"
	DOCXInsertParagraph  = "docx.insert_paragraph"
	DOCXDeleteParagraph  = "docx.delete_paragraph"
	DOCXSetTextStyle     = "docx.set_text_style"
	XLSXUpdateCell       = "xlsx.update_cell"
	XLSXInsertRow        = "xlsx.insert_row"
	XLSXDeleteRow        = "xlsx.delete_row"
	XLSXUpdateRow        = "xlsx.update_row"
	XLSXAppendRow        = "xlsx.append_row"
	PPTXReplaceText      = "pptx.replace_text"
	PPTXAddSlide         = "pptx.add_slide"
	PPTXUpdateSlide      = "pptx.update_slide"
	PPTXUpdateDeck       = "pptx.update_deck"
	PPTXDuplicateSlide   = "pptx.duplicate_slide"
	PPTXDeleteSlide      = "pptx.delete_slide"
	PDFExtractText       = "pdf.extract_text"
	PDFTransform         = "pdf.transform"

	// Public web, weather and the managed browser.
	WebSearch                   = "web.search"
	WeatherLookup               = "weather.lookup"
	MediaRenderWeatherCard      = "media.render_weather_card"
	BrowserRead                 = "browser.read"
	BrowserIdentifyPublicTarget = "browser.identify_public_target"
	BrowserVisualInspect        = "browser.visual_inspect"
	BrowserStatus               = "browser.status"
	BrowserListTabs             = "browser.list_tabs"
	BrowserOpen                 = "browser.open"
	BrowserFocus                = "browser.focus"
	BrowserClose                = "browser.close"
	BrowserNavigate             = "browser.navigate"
	BrowserSnapshot             = "browser.snapshot"
	BrowserScreenshot           = "browser.screenshot"
	BrowserWait                 = "browser.wait"
	BrowserValidateTransition   = "browser.validate_transition"
	BrowserAssessGoal           = "browser.assess_goal"
	BrowserClick                = "browser.click"
	BrowserType                 = "browser.type"
	BrowserSelect               = "browser.select"
	BrowserFinish               = "browser.finish"
	BrowserRequestUser          = "browser.request_user"
	BrowserVisualLocate         = "browser.visual_locate"
	BrowserClickPoint           = "browser.click_point"

	// Mail.
	EmailSend = "email.send"
	EmailRead = "email.read"
	EmailList = "email.list"

	// McDonald's.
	MCDSelectionRead  = "mcd.selection.read"
	MCDCartRead       = "mcd.cart.read"
	MCDCartWrite      = "mcd.cart.write"
	MCDQuotePrepare   = "mcd.quote.prepare"
	MCDPurchaseCommit = "mcd.purchase.commit"
	MCDPurchaseStatus = "mcd.purchase.status"

	// Medicine box.
	MedicineBoxRead  = "medicine.box.read"
	MedicineBoxWrite = "medicine.box.write"
	MedicineDrugInfo = "medicine.drug_info"

	// Memory.
	MemorySearch         = "memory.search"
	MemoryWriteCandidate = "memory.write_candidate"
	MemoryPropose        = "memory.propose"
	MemoryWriteSensitive = "memory.write_sensitive"

	// Schedules.
	RemindersCreate = "reminders.create"
	RemindersList   = "reminders.list"
	RemindersUpdate = "reminders.update"
	RemindersCancel = "reminders.cancel"

	// Everything else.
	ShellExecSandboxed = "shell.exec_sandboxed"
	AIChatExport       = "ai_chat.export"
	NotifyAskApproval  = "notify.ask_approval"
)
