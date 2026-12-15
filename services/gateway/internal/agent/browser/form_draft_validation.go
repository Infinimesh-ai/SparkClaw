package browser

import (
	"strconv"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	toolbrowser "github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub/browser"
)

// browserElementAcceptsAction applies the role/option-list fit recorded on a
// snapshot element. Elements persisted before the record carried it are
// judged by the role allowlist alone, as before.
func browserElementAcceptsAction(element app.ResourceRef, tool string) bool {
	raw, recorded := element.Attributes["option_count"]
	if !recorded {
		return true
	}
	optionCount, err := strconv.Atoi(raw)
	if err != nil {
		return true
	}
	return toolbrowser.BrowserActionFitsControl(tool, element.Attributes["role"], optionCount)
}
