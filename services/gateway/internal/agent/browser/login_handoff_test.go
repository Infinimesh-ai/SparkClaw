package browser

import (
	"testing"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/browserauth"
)

func TestBrowserLoginReplyIntentAcceptsLoginPunctuationVariants(t *testing.T) {
	for _, reply := range []string{"登陆成功‘", "登陆完成。", "登录成功！"} {
		if got := BrowserLoginReplyIntent(reply, ""); got != BrowserLoginReplyCompleted {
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
	assessment := AssessBrowserAuthentication(profileVerified, BrowserLoginToolFields(profileVerified))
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
	assessment = AssessBrowserAuthentication(structuredApp, BrowserLoginToolFields(structuredApp))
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
	assessment = AssessBrowserAuthentication(structuredUnknown, BrowserLoginToolFields(structuredUnknown))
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
	assessment = AssessBrowserAuthentication(conflicting, BrowserLoginToolFields(conflicting))
	if assessment.State != browserauth.Unknown || assessment.Confidence != "conflicting" {
		t.Fatalf("conflicting visible evidence must remain unknown: %#v", assessment)
	}

	insufficient := app.ToolCall{Tool: "browser.snapshot", Status: app.ToolCallStatusCompleted, Result: map[string]any{"text": "欢迎访问"}}
	assessment = AssessBrowserAuthentication(insufficient, BrowserLoginToolFields(insufficient))
	if assessment.State != browserauth.Unknown || assessment.Confidence != "insufficient" {
		t.Fatalf("insufficient evidence must not be treated as authenticated: %#v", assessment)
	}
}
