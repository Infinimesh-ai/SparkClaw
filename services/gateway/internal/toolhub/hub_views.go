package toolhub

import (
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/browserautomation"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/mcddining"
)

// WithMCDSelection returns a hub whose McDonald's tools use selection, the
// ordering resources a run's device is authorized for; the rest of the hub
// is shared. The caller closes selection when the run ends.
func (h *ToolHub) WithMCDSelection(selection *mcddining.Selection) *ToolHub {
	if h == nil || selection == nil {
		return h
	}
	scoped := *h
	scoped.mcd = selection
	scoped.ownsProviders = false
	return &scoped
}

// WithBrowser returns a view of the hub whose browser tools drive adapter,
// for example a desktop's built-in browser reached over the link layer.
// Everything else (repository, workspace, connectors, memory) is the
// resident hub's.
func (h *ToolHub) WithBrowser(adapter browserautomation.Adapter) *ToolHub {
	if h == nil || adapter == nil {
		return h
	}
	scoped := *h
	scoped.browser = adapter
	scoped.managedBrowserWindows = scoped.newManagedWindows()
	scoped.ownsProviders = false
	return &scoped
}
