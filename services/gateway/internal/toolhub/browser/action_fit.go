package browser

import (
	"fmt"
	"strings"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

// BrowserControlAccepts lists the browser actions a snapshot control can
// take, derived only from its accessibility role and whether the snapshot
// shows an option list under it. It does not depend on the model or on the
// page: a text field takes typing, a control with an option list (a native
// <select> is a combobox with options) takes selection, and everything can
// be clicked. A combobox without options is an editable autocomplete field.
func BrowserControlAccepts(role string, optionCount int) []string {
	switch strings.ToLower(strings.TrimSpace(role)) {
	case "textbox", "searchbox":
		return []string{"type", "click"}
	case "combobox":
		if optionCount > 0 {
			return []string{"select", "click"}
		}
		return []string{"type", "click"}
	case "listbox":
		if optionCount > 0 {
			return []string{"select", "click"}
		}
		return []string{"click"}
	default:
		return []string{"click"}
	}
}

// BrowserActionFitsControl reports whether operation ("browser.type",
// "browser.select", "browser.click" or the bare verb) fits the control.
func BrowserActionFitsControl(operation, role string, optionCount int) bool {
	verb := strings.TrimPrefix(strings.TrimSpace(operation), "browser.")
	for _, accepted := range BrowserControlAccepts(role, optionCount) {
		if accepted == verb {
			return true
		}
	}
	return false
}

// BrowserActionTargetMismatchError is the correctable refusal of an action
// whose control does not accept it. The message names the control, what it
// accepts and how to choose again; it never contains a filled value.
func BrowserActionTargetMismatchError(operation, shortRef, role, label string, optionCount int) error {
	verb := strings.TrimPrefix(strings.TrimSpace(operation), "browser.")
	accepts := BrowserControlAccepts(role, optionCount)
	return &app.CodedToolError{
		Code: app.ToolErrorBrowserActionTargetMismatch,
		Err: fmt.Errorf("browser_action_target_mismatch: %s cannot act on %s (%s %q), which accepts only %s; nothing was sent to the page. Choose a control from the current snapshot whose accepts list contains %q, or use the action this control accepts",
			"browser."+verb, browserActionControlRef(shortRef), strings.ToLower(strings.TrimSpace(role)), label, strings.Join(accepts, ", "), verb),
	}
}

// BrowserRepeatedFieldClickError refuses a second click on a text field
// whose earlier click was already validated: the field is focused and the
// next step for it is typing.
func BrowserRepeatedFieldClickError(shortRef, role, label string) error {
	return &app.CodedToolError{
		Code: app.ToolErrorBrowserActionTargetMismatch,
		Err: fmt.Errorf("browser_action_target_mismatch: %s (%s %q) was already clicked and that click was validated; clicking it again changes nothing and was not sent. If the owner's text still has to be entered, call browser.type on this field; otherwise choose a different control",
			browserActionControlRef(shortRef), strings.ToLower(strings.TrimSpace(role)), label),
	}
}

func browserActionControlRef(ref string) string {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return "the chosen control"
	}
	return "control " + ref
}

func browserControlOptionCount(control map[string]any) int {
	options := control["options"]
	if options == nil {
		if evidence, ok := browserInteractionMap(control["evidence"]); ok {
			options = evidence["options"]
		}
	}
	return len(browserInteractionSlice(options))
}
