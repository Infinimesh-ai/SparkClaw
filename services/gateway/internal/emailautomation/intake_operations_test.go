package emailautomation

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
)

func TestIntakeAdmissionDoesNotInvalidateHumanApprovalVersion(t *testing.T) {
	st := store.NewMemoryStore()
	at := time.Now().UTC()
	setting, err := st.UpdateEmailProviderSetting(t.Context(), app.EmailProviderSetting{OwnerID: "owner", Provider: "gmail", Account: "default", Enabled: true, State: app.EmailStateReady, LastCheckedAt: &at}, 0)
	if err != nil {
		t.Fatal(err)
	}
	runner := &fakeScriptRunner{probeResult: ProbeResult{Provider: "gmail", AccountHint: "o***@example.test", Generation: 7, Revision: 1, CheckedAt: at.Add(time.Minute)}}
	controller := NewController(st, DefaultRegistry(), nil, runner)
	for range 2 {
		binding, err := controller.AdmitIntake(t.Context(), "owner", "gmail")
		if err != nil {
			t.Fatal(err)
		}
		if binding.SettingVersion != setting.Version || binding.BrowserCredentialGeneration != 7 {
			t.Fatalf("invalid intake binding: %#v", binding)
		}
	}
	current, _, err := st.GetEmailProviderSetting(t.Context(), "owner", "gmail")
	if err != nil {
		t.Fatal(err)
	}
	if current.Version != setting.Version || !current.LastCheckedAt.Equal(*setting.LastCheckedAt) || current.AccountHint != setting.AccountHint {
		t.Fatal("background probe rewrote human configuration")
	}
	if _, err := controller.AdmitIntake(t.Context(), "other", "gmail"); ErrorCode(err) != app.ToolErrorEmailNotConfigured {
		t.Fatal(err)
	}
	if len(runner.probeCalls) != 2 {
		t.Fatal("unauthorized intake reached the browser")
	}
}

func TestRecentDiscoveryRejectsUnqualifiedCompletedBoundary(t *testing.T) {
	provider, _ := DefaultRegistry().Get("gmail")
	request := validReadRequest()
	start := time.Date(2026, 9, 8, 0, 0, 0, 0, time.UTC)
	request.Discovery = &app.EmailDiscoveryOptions{Lane: "recent_inbound", AccountAddress: "owner@example.test", IntervalStart: start, IntervalEnd: start.Add(time.Hour), Limit: 50}
	raw := `{"schema_version":1,"provider":"gmail","status":"partial","account_address":"owner@example.test","candidates":[],"coverage":{"scope":"inbound_received","lane":"recent_inbound","scan_complete":false,"scanned_rows":10,"unsupported_rows":10,"limited":true,"reason":"receipt_order_unqualified"},"observed_at":"2026-09-08T01:00:00Z"}`
	var output map[string]any
	_ = json.Unmarshal([]byte(raw), &output)
	now := time.Now().UTC()
	browser := newMailFixture(t, provider.ID, &now)
	for _, complete := range []bool{false, true} {
		coverage := output["coverage"].(map[string]any)
		coverage["scan_complete"] = complete
		coverage["limited"] = !complete
		if complete {
			output["status"] = "empty"
			coverage["unsupported_rows"] = 0
		}
		bytes, _ := json.Marshal(output)
		browser.result = fixedMailResult(string(bytes))
		_, err := browser.runner.Discover(t.Context(), provider, request)
		if !complete && err != nil || complete && ErrorCode(err) != app.ToolErrorEmailScriptInvalidOutput {
			t.Fatal(err)
		}
	}
	if browser.count("discover") != 2 {
		t.Fatalf("handlers = %v", browser.handlers())
	}
}
