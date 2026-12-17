package agent

import (
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/browserautomation"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/mcddining"
)

// WithMCDSelection returns a runtime whose McDonald's tools use selection,
// the ordering resources the run's device is authorized for.
func (r Runtime) WithMCDSelection(selection *mcddining.Selection) Runtime {
	if r.tools == nil || selection == nil {
		return r
	}
	r.tools = r.tools.WithMCDSelection(selection)
	r.exposure = newToolExposureEngine(r.store, r.tools, r.policy)
	return r
}

// WithBrowser returns a runtime whose browser tools drive adapter (a
// device's built-in browser); the rest of the resident runtime is shared.
func (r Runtime) WithBrowser(adapter browserautomation.Adapter) Runtime {
	if r.tools == nil || adapter == nil {
		return r
	}
	r.deviceBrowserBound = true
	r.tools = r.tools.WithBrowser(adapter)
	r.exposure = newToolExposureEngine(r.store, r.tools, r.policy)
	return r
}
