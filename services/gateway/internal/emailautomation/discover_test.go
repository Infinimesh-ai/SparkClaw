package emailautomation

import (
	"encoding/json"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
	"strings"
	"testing"
	"time"
)

func TestDiscoveryAdmissionAndSpecifiedCaptureRequireOwnerBinding(t *testing.T) {
	st := store.NewMemoryStore()
	at := time.Now().UTC()
	setting, err := st.UpdateEmailProviderSetting(t.Context(), app.EmailProviderSetting{OwnerID: "owner", Provider: "gmail", Account: "default", Enabled: true, State: app.EmailStateReady, LastCheckedAt: &at}, 0)
	if err != nil {
		t.Fatal(err)
	}
	runner := &fakeScriptRunner{}
	controller := NewController(st, DefaultRegistry(), nil, runner)
	request := validReadRequest()
	request.SettingVersion = setting.Version
	if _, err := controller.DiscoverForOwner(t.Context(), "owner", request); err != nil {
		t.Fatal(err)
	}
	if len(runner.discoveryCalls) != 1 || runner.discoveryCalls[0].OwnerScope == request.OwnerScope {
		t.Fatal("owner scope was not derived")
	}
	if _, err := controller.DiscoverForOwner(t.Context(), "other", request); ErrorCode(err) != app.ToolErrorEmailAdmissionStale {
		t.Fatal(err)
	}
	if len(runner.discoveryCalls) != 1 {
		t.Fatal("stale admission reached browser")
	}
	if _, err := controller.CaptureForOwner(t.Context(), "owner", request); ErrorCode(err) != app.ToolErrorEmailInvalidInput || len(runner.readCalls) != 0 {
		t.Fatal("background capture chose first unread")
	}
	if !validMailTarget(app.EmailCaptureTarget{AccountAddress: "owner@example.test", ProviderMessageID: "qq~fixture", ProviderSelectionID: "qq~fixture"}) {
		t.Fatal("valid QQ locator rejected")
	}
}

// fixedMailResult answers every handler with raw, as a page script that
// returned exactly that operation result.
func fixedMailResult(raw string) func(string, map[string]any) any {
	return func(string, map[string]any) any { return json.RawMessage(raw) }
}

func TestDiscoveryRejectsMisleadingCoverageAndCrossAccountTargets(t *testing.T) {
	provider, _ := DefaultRegistry().Get(app.EmailProviderGmail)
	valid := `{"schema_version":1,"provider":"gmail","status":"listed","account_address":"owner@example.test","candidates":[{"account_address":"owner@example.test","provider_message_id":"a","provider_selection_id":"a"}],"coverage":{"scope":"inbound_received","lane":"recent_inbound","scan_complete":false,"scanned_rows":1,"unsupported_rows":0,"limited":true},"observed_at":"2026-09-08T00:00:00Z"}`
	request := validReadRequest()
	start := time.Date(2026, 9, 8, 0, 0, 0, 0, time.UTC)
	request.Discovery = &app.EmailDiscoveryOptions{Lane: "recent_inbound", AccountAddress: "owner@example.test", IntervalStart: start, IntervalEnd: start.Add(time.Hour), Limit: 50}
	for name, raw := range map[string]string{"valid": valid, "false empty": strings.Replace(valid, `"listed"`, `"empty"`, 1), "false complete": strings.Replace(valid, `"scan_complete":false`, `"scan_complete":true`, 1), "cross account": strings.Replace(valid, `"account_address":"owner@example.test"`, `"account_address":"other@example.test"`, 1), "missing candidates": strings.Replace(valid, `"candidates":[{"account_address":"owner@example.test","provider_message_id":"a","provider_selection_id":"a"}],`, ``, 1)} {
		t.Run(name, func(t *testing.T) {
			now := time.Now().UTC()
			browser := newMailFixture(t, provider.ID, &now)
			browser.result = fixedMailResult(raw)
			_, err := browser.runner.Discover(t.Context(), provider, request)
			if name == "valid" {
				if err != nil {
					t.Fatal(err)
				}
				if browser.count("discover") != 1 {
					t.Fatal("wrong script")
				}
			} else if ErrorCode(err) != app.ToolErrorEmailScriptInvalidOutput {
				t.Fatalf("err=%v", err)
			}
		})
	}
}

func TestSpecifiedCaptureUsesCaptureContractAndCannotReturnEmpty(t *testing.T) {
	provider, _ := DefaultRegistry().Get(app.EmailProviderGmail)
	// The userscript's empty answer, and an App-CLI-shaped empty receipt.
	for _, raw := range []string{`{"schema_version":1,"provider":"gmail","status":"empty"}`, `{"schema_version":1,"provider":"gmail","status":"empty","capture":null}`} {
		now := time.Now().UTC()
		browser := newMailFixture(t, provider.ID, &now)
		browser.result = fixedMailResult(raw)
		request := validReadRequest()
		request.Target = &app.EmailCaptureTarget{AccountAddress: "owner@example.test", ProviderMessageID: "a", ProviderSelectionID: "a"}
		_, err := browser.runner.Read(t.Context(), provider, request)
		if ErrorCode(err) != app.ToolErrorEmailScriptInvalidOutput || len(browser.handlers()) != 1 || browser.count("capture") != 1 {
			t.Fatalf("%s: err=%v handlers=%v", raw, err, browser.handlers())
		}
		request.Target.ProviderMessageID = `a"]`
		_, err = browser.runner.Read(t.Context(), provider, request)
		if ErrorCode(err) != app.ToolErrorEmailInvalidInput || len(browser.handlers()) != 1 {
			t.Fatalf("invalid target reached browser: %v", err)
		}
	}
}

func TestDiscoveryCoverageAcceptsBoundedQQFolderCursorAndRejectsInvalidMetadata(t *testing.T) {
	target := app.EmailCaptureTarget{AccountAddress: "owner@example.test", ProviderMessageID: "qq~message", ProviderSelectionID: "qq~message", Folder: "qq:2000"}
	if !validMailTarget(target) || !validContinuation("q1:eyJiIjoiYWJjIn0") {
		t.Fatal("ordinary QQ folder or bounded cursor rejected")
	}
	for _, cursor := range []string{"q1:", "q1:" + strings.Repeat("a", 1001), "q1:../../secret", "bad:123"} {
		if validContinuation(cursor) {
			t.Fatal("unbounded or unsafe cursor accepted")
		}
	}
	at := time.Now().UTC()
	coverage := app.EmailDiscoveryCoverage{Scope: "inbox_loaded", ScannedRows: 1, Limited: true, OldestObservedAt: &at, Ordering: "qq_totime", Continuation: "q1:eyJiIjoiYWJjIn0"}
	if !validCoverage(coverage, 1) {
		t.Fatal("valid receipt metadata rejected")
	}
	coverage.Ordering = "raw private value"
	if validCoverage(coverage, 1) {
		t.Fatal("arbitrary ordering metadata accepted")
	}
	coverage.Ordering = "qq_totime"
	coverage.OldestObservedAt = &time.Time{}
	if validCoverage(coverage, 1) {
		t.Fatal("zero receipt timestamp accepted")
	}
}

func TestProductionDiscoveryRunnerRequiresRecentIntervalAndRejectsUnreadLane(t *testing.T) {
	for _, providerID := range []string{"qq_mail", "outlook", "gmail"} {
		t.Run(providerID, func(t *testing.T) {
			provider, _ := DefaultRegistry().Get(providerID)
			request := validReadRequest()
			request.Provider = providerID
			request.ScriptRevision = provider.Discover.Revision
			start := time.Date(2026, 9, 8, 0, 0, 0, 0, time.UTC)
			request.Discovery = &app.EmailDiscoveryOptions{Lane: "recent_inbound", AccountAddress: "owner@example.test", IntervalStart: start, IntervalEnd: start.Add(time.Hour), Limit: 50}
			value := app.EmailDiscoveryResult{SchemaVersion: 1, Provider: providerID, Status: "partial", AccountAddress: "owner@example.test", Candidates: []app.EmailCaptureTarget{{AccountAddress: "owner@example.test", ProviderMessageID: "mail", ProviderSelectionID: "mail", Folder: "inbox"}}, Coverage: app.EmailDiscoveryCoverage{Scope: "inbound_received", Lane: "recent_inbound", ScannedRows: 1, Limited: true, Reason: "network_page_continues"}, ObservedAt: time.Now().UTC()}
			now := time.Now().UTC()
			browser := newMailFixture(t, providerID, &now)
			var input map[string]any
			browser.handle = func(_ string, params map[string]any, _ func(int, []byte) pageOriginal) any {
				input = params
				return value
			}
			result, err := browser.runner.Discover(t.Context(), provider, request)
			if err != nil || len(result.Candidates) != 1 || browser.count("discover") != 1 {
				t.Fatalf("recent interval request rejected before script: %v", err)
			}
			discovery, ok := input["discovery"].(map[string]any)
			if !ok || discovery["lane"] != "recent_inbound" || discovery["interval_start"] != start.Format(time.RFC3339) || discovery["interval_end"] != start.Add(time.Hour).Format(time.RFC3339) {
				t.Fatalf("recent script request lost its time interval: %v", input["discovery"])
			}
			request.Discovery.IntervalStart = time.Time{}
			if _, err := browser.runner.Discover(t.Context(), provider, request); ErrorCode(err) != app.ToolErrorEmailInvalidInput || len(browser.handlers()) != 1 {
				t.Fatalf("recent request without interval reached script: %v", err)
			}
			request.Discovery.IntervalStart = start
			request.Discovery.Lane = "unread"
			request.Discovery.AccountAddress = ""
			if _, err := browser.runner.Discover(t.Context(), provider, request); ErrorCode(err) != app.ToolErrorEmailInvalidInput || len(browser.handlers()) != 1 {
				t.Fatalf("unread request reached script: %v", err)
			}
		})
	}
}
