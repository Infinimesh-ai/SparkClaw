package browser

import (
	"context"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/browserautomation"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/config"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub/core"
)

// testHost serves the Host methods the browser unit tests reach; the embedded
// nil Host panics if any other method is called.
type testHost struct {
	core.Host
	cfg     config.Config
	browser browserautomation.Adapter
}

func (h testHost) Config() config.Config                        { return h.cfg }
func (h testHost) BrowserAutomation() browserautomation.Adapter { return h.browser }
func (testHost) Repository() core.Repository                    { return nil }

// recordingAdapter records the last browser tool call.
type recordingAdapter struct {
	callTool string
}

func (*recordingAdapter) Health(context.Context, map[string]any) (browserautomation.Result, error) {
	return browserautomation.Result{Tool: "browser.status", Output: map[string]any{"ok": true}}, nil
}

func (a *recordingAdapter) Call(_ context.Context, tool string, _ map[string]any) (browserautomation.Result, error) {
	a.callTool = tool
	return browserautomation.Result{Tool: tool, Output: map[string]any{"ok": true}}, nil
}

func (*recordingAdapter) ReadPage(_ context.Context, url string, _ map[string]any) (browserautomation.PageReadResult, error) {
	return browserautomation.PageReadResult{URL: url}, nil
}

func (*recordingAdapter) Close() error { return nil }
