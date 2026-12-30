package agent

import (
	"context"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/browserautomation"
)

// A decision on a run that works in a device's built-in browser continues in
// that browser. After a browser handoff the run resumes on the pages the
// device handed back, under a task binding of its own (the approval). The entry point that received the
// decision carries the device browser on the context; Runtime applies it to
// the decided run whichever approval service routed the decision there.
type deviceBrowserKey struct{}

// WithDeviceBrowser returns ctx carrying the device browser that continues a
// decided browser handoff.
func WithDeviceBrowser(ctx context.Context, adapter browserautomation.Adapter) context.Context {
	if adapter == nil {
		return ctx
	}
	return context.WithValue(ctx, deviceBrowserKey{}, adapter)
}

// DeviceBrowser is the device browser ctx carries, if any.
func DeviceBrowser(ctx context.Context) (browserautomation.Adapter, bool) {
	adapter, ok := ctx.Value(deviceBrowserKey{}).(browserautomation.Adapter)
	return adapter, ok && adapter != nil
}

// withDeviceBrowser binds the device browser ctx carries to the runtime.
func (r Runtime) withDeviceBrowser(ctx context.Context) Runtime {
	if adapter, ok := DeviceBrowser(ctx); ok {
		return r.WithBrowser(adapter)
	}
	return r
}
