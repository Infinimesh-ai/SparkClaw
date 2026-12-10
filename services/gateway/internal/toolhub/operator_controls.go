package toolhub

import "github.com/Chiiz0/SparkClaw/services/gateway/internal/app"

var (
	controlWeb       = []app.OperatorControl{app.OperatorControlWebAccess}
	controlWebAction = []app.OperatorControl{app.OperatorControlWebAccess, app.OperatorControlExternalActions}
	controlFiles     = []app.OperatorControl{app.OperatorControlWorkspaceFiles}
	controlShell     = []app.OperatorControl{app.OperatorControlShellCommands}
	controlAction    = []app.OperatorControl{app.OperatorControlExternalActions}
	controlNone      = []app.OperatorControl{}
)

// staticOperatorControls is the one declaration of which owner switches
// govern each static tool. registry_test requires an entry for every tool,
// so a new tool cannot silently escape the switches.
var staticOperatorControls = withDomainOperatorControls(map[string][]app.OperatorControl{
	app.ToolWorkspaceDataAccess: controlFiles,
	"observation.read":          controlNone,
	"files.search":              controlFiles,
	"files.read":                controlFiles,
	"files.write_draft":         controlFiles,
	"file.delete":               controlFiles,
	"images.inspect":            controlFiles,
	"office.replace_text":       controlFiles,
	"document.outline":          controlFiles,
	"document.search":           controlFiles,
	"document.read_range":       controlFiles,
	"document.summarize":        controlFiles,
	"text.replace_text":         controlFiles,
	"docx.replace_paragraph":    controlFiles,
	"docx.insert_paragraph":     controlFiles,
	"docx.delete_paragraph":     controlFiles,
	"docx.set_text_style":       controlFiles,
	"xlsx.update_cell":          controlFiles,
	"xlsx.insert_row":           controlFiles,
	"xlsx.delete_row":           controlFiles,
	"xlsx.update_row":           controlFiles,
	"xlsx.append_row":           controlFiles,
	"pptx.replace_text":         controlFiles,
	"pptx.add_slide":            controlFiles,
	"pptx.update_slide":         controlFiles,
	"pptx.update_deck":          controlFiles,
	"pptx.duplicate_slide":      controlFiles,
	"pptx.delete_slide":         controlFiles,
	"pdf.extract_text":          controlFiles,
	"pdf.transform":             controlFiles,

	"weather.lookup":                 controlWeb,
	"media.render_weather_card":      controlNone,
	"web.search":                     controlWeb,
	"browser.read":                   controlWeb,
	"browser.identify_public_target": controlWeb,
	"browser.visual_inspect":         controlWeb,
	"browser.status":                 controlWeb,
	"browser.list_tabs":              controlWeb,
	"browser.open":                   controlWeb,
	"browser.focus":                  controlWeb,
	"browser.close":                  controlWeb,
	"browser.navigate":               controlWeb,
	"browser.snapshot":               controlWeb,
	"browser.screenshot":             controlWeb,
	"browser.wait":                   controlWeb,
	"browser.validate_transition":    controlWeb,
	"browser.assess_goal":            controlWeb,
	"browser.click":                  controlWebAction,
	"browser.type":                   controlWebAction,
	"browser.select":                 controlWebAction,

	"email.send":          controlAction,
	"email.read":          controlNone,
	"email.list":          controlNone,
	"mcd.selection.read":  controlNone,
	"mcd.cart.read":       controlNone,
	"mcd.cart.write":      controlAction,
	"mcd.quote.prepare":   controlNone,
	"mcd.purchase.commit": controlAction,
	"mcd.purchase.status": controlNone,

	"shell.exec_sandboxed":   controlShell,
	"ai_chat.export":         controlNone,
	"medicine.box.read":      controlNone,
	"medicine.box.write":     controlNone,
	"medicine.drug_info":     controlNone,
	"memory.search":          controlNone,
	"memory.write_candidate": controlNone,
	"memory.propose":         controlNone,
	"memory.write_sensitive": controlNone,
	"notify.ask_approval":    controlNone,
	"reminders.create":       controlNone,
	"reminders.list":         controlNone,
	"reminders.update":       controlNone,
	"reminders.cancel":       controlNone,
})

// dynamicOperatorControls derives the switches for MCP tools from the
// effects their contract classification declares.
func dynamicOperatorControls(definition app.ToolDefinition) []app.OperatorControl {
	controls := []app.OperatorControl{}
	add := func(control app.OperatorControl) {
		if !definition.HasOperatorControl(control) {
			for _, existing := range controls {
				if existing == control {
					return
				}
			}
			controls = append(controls, control)
		}
	}
	for _, effect := range definition.Directory.Effects {
		switch effect {
		case app.ToolEffectWorkspaceRead, app.ToolEffectWorkspaceWrite:
			add(app.OperatorControlWorkspaceFiles)
		case app.ToolEffectExternalRead:
			add(app.OperatorControlWebAccess)
		case app.ToolEffectExternalInteract:
			add(app.OperatorControlWebAccess)
			add(app.OperatorControlExternalActions)
		}
	}
	return append(definition.OperatorControls, controls...)
}
