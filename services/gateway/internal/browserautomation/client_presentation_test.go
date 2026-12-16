package browserautomation

import (
	"testing"
)

// Result presentation focuses the page (browser.focus); browser.open always
// opens a new tab.
func TestExplicitOpenAlwaysOpensANewTab(t *testing.T) {
	for _, client := range []bool{true, false} {
		controller := newFakePlaywrightController()
		adapter := NewPlaywrightExtensionAdapter(playwrightAdapterTestConfig(), controller).(*PlaywrightExtensionAdapter)
		adapter.clientEmbedded = client
		t.Cleanup(func() { _ = adapter.Close() })
		args := map[string]any{"url": "https://example.com/form"}
		if _, err := adapter.Call(t.Context(), "browser.open", args); err != nil {
			t.Fatal(err)
		}
		if _, err := adapter.Call(t.Context(), "browser.open", args); err != nil {
			t.Fatal(err)
		}
		if len(controller.lastSession().pages) != 2 {
			t.Fatal("an explicit open must open a new tab")
		}
	}
}
