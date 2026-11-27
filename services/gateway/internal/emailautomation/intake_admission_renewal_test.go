package emailautomation

import (
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

func warmIntakeRequest(binding AdmissionResult) ReadRequest {
	request := pageRequest()
	request.SettingVersion = binding.SettingVersion
	request.Account = binding.Account
	request.BrowserCredentialGeneration = binding.BrowserCredentialGeneration
	request.ProbeRevision = binding.ProbeRevision
	request.Discovery.ProviderMode = app.EmailProviderModeTimeRange
	return request
}

// warmIntakeWire is the collect_page handler result of a complete, empty
// timeline read observed at observed.
func warmIntakeWire(t *testing.T, request ReadRequest, observed time.Time) map[string]any {
	t.Helper()
	discovery := app.EmailDiscoveryResult{SchemaVersion: 1, Provider: request.Provider, Status: "empty", AccountAddress: request.Discovery.AccountAddress, Candidates: []app.EmailCaptureTarget{}, ObservedAt: observed,
		Coverage: app.EmailDiscoveryCoverage{Scope: "inbound_received", Lane: "recent_inbound", ScanComplete: true, BoundaryQualified: true}}
	return map[string]any{"schema_version": 1, "provider": request.Provider, "account_address": request.Discovery.AccountAddress, "discovery": discovery, "captures": []any{}, "failures": []any{}}
}

func TestIntakeCompleteTimelineRenewsAcrossTwentyMinutePolls(t *testing.T) {
	controller, browser, st, now := intakeCacheFixture(t)
	first, err := controller.AdmitIntake(t.Context(), "owner", "gmail")
	if err != nil {
		t.Fatal(err)
	}
	before, _, _ := st.GetEmailProviderSetting(t.Context(), "owner", "gmail")
	for round := 0; round < 3; round++ {
		*now = now.Add(20 * time.Minute)
		binding, err := controller.AdmitIntake(t.Context(), "owner", "gmail")
		if err != nil || !binding.ValidatedAt.Equal(first.ValidatedAt) {
			t.Fatalf("warm admission changed actual probe timestamp: %v", err)
		}
		request := warmIntakeRequest(binding)
		// Each polling round is its own timeline batch.
		request.InvocationID = fmt.Sprintf("email_page_job_%d_recent_inbound", round)
		wire := warmIntakeWire(t, request, *now)
		browser.result = func(string, map[string]any) any { return wire }
		if _, err := controller.CollectPageForOwner(t.Context(), "owner", request); err != nil {
			t.Fatal(err)
		}
	}
	if probes := browser.count("probe"); probes != 1 {
		t.Fatalf("normal twenty-minute rounds launched %d probes", probes)
	}
	after, _, _ := st.GetEmailProviderSetting(t.Context(), "owner", "gmail")
	if !reflect.DeepEqual(before, after) {
		t.Fatal("read health modified human send approval or settings")
	}
	*now = now.Add(intakeProbeTTL)
	browser.result = nil
	if _, err := controller.AdmitIntake(t.Context(), "owner", "gmail"); err != nil || browser.last() != "probe" {
		t.Fatalf("idle expiry did not re-probe: %v", err)
	}
}

func TestIntakeTimelineUnhealthyOrReplayedResultsDoNotRenew(t *testing.T) {
	for _, mode := range []string{"replay", "future", "partial", "failure", "account_mismatch", "invalid", "script_error"} {
		t.Run(mode, func(t *testing.T) {
			controller, browser, _, now := intakeCacheFixture(t)
			binding, err := controller.AdmitIntake(t.Context(), "owner", "gmail")
			if err != nil {
				t.Fatal(err)
			}
			*now = now.Add(20 * time.Minute)
			request := warmIntakeRequest(binding)
			wire := warmIntakeWire(t, request, *now)
			d := wire["discovery"].(app.EmailDiscoveryResult)
			switch mode {
			case "replay":
				d.ObservedAt = now.Add(-time.Minute)
			case "future":
				d.ObservedAt = now.Add(time.Minute)
			case "partial":
				d.Status, d.Coverage.ScanComplete, d.Coverage.BoundaryQualified = "partial", false, false
				d.Coverage.Limited, d.Coverage.Reason = true, "network_page_continues"
			case "failure":
				target := app.EmailCaptureTarget{AccountAddress: request.Discovery.AccountAddress, ProviderMessageID: "mail", ProviderSelectionID: "mail", Folder: "inbox"}
				d.Status, d.Candidates, d.Coverage.ScannedRows = "listed", []app.EmailCaptureTarget{target}, 1
				wire["failures"] = []any{map[string]any{"target": target, "error_code": "email_script_timeout", "failure_scope": app.EmailSyncFailureProviderOperational}}
			case "account_mismatch":
				d.AccountAddress = "other@example.test"
			case "invalid":
				delete(wire, "captures")
			}
			wire["discovery"] = d
			browser.result = func(string, map[string]any) any {
				if mode == "script_error" {
					return map[string]any{"schema_version": 1, "status": "error", "provider": "gmail", "code": "email_script_timeout"}
				}
				return wire
			}
			_, err = controller.CollectPageForOwner(t.Context(), "owner", request)
			if (mode == "replay" || mode == "future" || mode == "partial" || mode == "failure") && err != nil {
				t.Fatalf("valid non-renewable output rejected: %v", err)
			}
			if (mode == "account_mismatch" || mode == "invalid" || mode == "script_error") && err == nil {
				t.Fatal("invalid output accepted")
			}
			*now = now.Add(10 * time.Minute)
			browser.result = nil
			if _, err := controller.AdmitIntake(t.Context(), "owner", "gmail"); err != nil || browser.last() != "probe" {
				t.Fatalf("non-fresh result renewed proof: %v", err)
			}
		})
	}
}

func TestIntakeRenewalCannotReviveExpiredOrMismatchedBindings(t *testing.T) {
	for _, mode := range []string{"owner", "provider", "setting", "account", "credential", "revision", "expired", "clock_rollback", "legacy", "partial_capture"} {
		t.Run(mode, func(t *testing.T) {
			controller, _, _, now := intakeCacheFixture(t)
			binding, err := controller.AdmitIntake(t.Context(), "owner", "gmail")
			if err != nil {
				t.Fatal(err)
			}
			key := intakeProbeKey{ownerID: "owner", providerID: "gmail"}
			original := controller.intakeProbes[key]
			*now = now.Add(20 * time.Minute)
			request := warmIntakeRequest(binding)
			owner := "owner"
			switch mode {
			case "owner":
				owner = "other"
			case "provider":
				request.Provider = "outlook"
			case "setting":
				request.SettingVersion++
			case "account":
				request.Account = "other"
			case "credential":
				request.BrowserCredentialGeneration++
			case "revision":
				request.ProbeRevision++
			case "expired":
				*now = original.cachedAt.Add(intakeProbeTTL)
			case "clock_rollback":
				*now = original.cachedAt.Add(-time.Second)
			case "legacy":
				request.Discovery.ProviderMode = ""
			}
			output := app.EmailPageResult{Status: "empty", Discovery: app.EmailDiscoveryResult{ObservedAt: *now, Coverage: app.EmailDiscoveryCoverage{ScanComplete: true, BoundaryQualified: true}}}
			if mode == "partial_capture" {
				output.Status = "collected"
				output.Captures = []app.EmailPageCapture{{Result: ReadResult{Status: "partial"}}}
			}
			controller.renewIntakeProbe(owner, request, output, *now)
			if !reflect.DeepEqual(original, controller.intakeProbes[key]) {
				t.Fatal("unbound result renewed proof")
			}
		})
	}
}
