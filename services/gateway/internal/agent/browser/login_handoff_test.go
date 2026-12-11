package browser

import (
	"testing"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/browserauth"
)

func TestBrowserLoginReplyIntentAcceptsLoginPunctuationVariants(t *testing.T) {
	for _, reply := range []string{"登陆成功‘", "登陆完成。", "登录成功！"} {
		if got := browserLoginReplyIntent(reply, ""); got != browserLoginReplyCompleted {
			t.Fatalf("reply %q classified as %q", reply, got)
		}
	}
}

func TestBrowserAuthAssessmentUsesEvidencePriority(t *testing.T) {
	profileVerified := app.ToolCall{
		Tool:   "browser.read",
		Status: app.ToolCallStatusCompleted,
		Result: map[string]any{
			"browser_auth_status":     "profile_verified",
			"auth_challenge_detected": false,
			"rendered":                true,
			"text":                    "软件正版化（激活需登录SSLVPN）",
		},
	}
	assessment := assessBrowserAuthentication(profileVerified, browserLoginToolFields(profileVerified))
	if assessment.State != browserauth.Authenticated || assessment.Confidence != "provider" {
		t.Fatalf("structured profile verification must outrank weak page text: %#v", assessment)
	}

	structuredApp := app.ToolCall{
		Tool:   "browser.read",
		Status: app.ToolCallStatusCompleted,
		Result: map[string]any{
			"browser_page_auth_state":      "authenticated",
			"browser_page_auth_confidence": "application_continuity",
			"browser_page_auth_signals":    []string{"usable_application_shell"},
			"auth_challenge_detected":      false,
			"text":                         "Password login styles and account settings",
		},
	}
	assessment = assessBrowserAuthentication(structuredApp, browserLoginToolFields(structuredApp))
	if assessment.State != browserauth.Authenticated || assessment.Confidence != "application_continuity" {
		t.Fatalf("structured application continuity must outrank unrelated login text: %#v", assessment)
	}

	structuredUnknown := app.ToolCall{
		Tool:   "browser.read",
		Status: app.ToolCallStatusCompleted,
		Result: map[string]any{
			"browser_page_auth_state":      "unknown",
			"browser_page_auth_confidence": "insufficient",
			"browser_page_auth_signals":    []string{"application_shell_too_weak"},
			"auth_challenge_detected":      false,
			"rendered":                     true,
		},
	}
	assessment = assessBrowserAuthentication(structuredUnknown, browserLoginToolFields(structuredUnknown))
	if assessment.State != browserauth.Unknown || assessment.Confidence != "insufficient" {
		t.Fatalf("structured unknown must not be upgraded by a negative Boolean: %#v", assessment)
	}

	conflicting := app.ToolCall{
		Tool:   "browser.snapshot",
		Status: app.ToolCallStatusCompleted,
		Result: map[string]any{
			"text": "退出登录。请登录后查看此页面。",
		},
	}
	assessment = assessBrowserAuthentication(conflicting, browserLoginToolFields(conflicting))
	if assessment.State != browserauth.Unknown || assessment.Confidence != "conflicting" {
		t.Fatalf("conflicting visible evidence must remain unknown: %#v", assessment)
	}

	insufficient := app.ToolCall{Tool: "browser.snapshot", Status: app.ToolCallStatusCompleted, Result: map[string]any{"text": "欢迎访问"}}
	assessment = assessBrowserAuthentication(insufficient, browserLoginToolFields(insufficient))
	if assessment.State != browserauth.Unknown || assessment.Confidence != "insufficient" {
		t.Fatalf("insufficient evidence must not be treated as authenticated: %#v", assessment)
	}
}

func TestAuthenticatedSnapshotUsesStructuredPageEvidence(t *testing.T) {
	call := app.ToolCall{
		Tool: "browser.snapshot", Status: app.ToolCallStatusCompleted,
		Result: map[string]any{"output": map[string]any{
			"snapshot": map[string]any{
				"browser_page_auth_state":      "authenticated",
				"browser_page_auth_confidence": "application_continuity",
				"browser_page_auth_signals":    []string{"visible_identity_control", "usable_application_shell"},
			},
			"text": "Workspace content containing unrelated sign-in and sign-out documentation",
		}},
	}
	assessment := assessBrowserAuthentication(call, browserLoginToolFields(call))
	if assessment.State != browserauth.Authenticated || assessment.Confidence != "application_continuity" {
		t.Fatalf("authenticated application shell was not recognized from structured snapshot evidence: %#v", assessment)
	}
}
