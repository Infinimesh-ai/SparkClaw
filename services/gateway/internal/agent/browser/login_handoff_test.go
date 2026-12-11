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

// The result shape is the one the embedded Controller returned when
// github.com/settings/profile redirected a signed-out session to /login.
func TestOpenRedirectedToSignInAsksForALoginHandoff(t *testing.T) {
	opened := func(requested, landed, title string, extra map[string]any) app.ToolCall {
		page := map[string]any{"url": landed, "title": title, "page_id": "page_1", "selected": true, "presentation": "hidden"}
		result := map[string]any{
			"tool": "browser.open", "provider": "playwright-extension", "untrusted": true,
			"text":   "1 browser tab(s)\n- page_id=page_1 selected=true url=" + landed + " title=\"" + title + "\"",
			"pages":  []any{page},
			"output": map[string]any{"pages": []any{page}, "owner_id": "owner", "profile_id": "client_embedded", "session_generation": 1},
		}
		for key, value := range extra {
			result[key] = value
		}
		return app.ToolCall{
			ID: "tc_open", Tool: "browser.open", Status: app.ToolCallStatusCompleted,
			Arguments: map[string]any{"url": requested, "owner_id": "owner", "browser_profile_id": "client_embedded"},
			Result:    result,
		}
	}

	call := opened("https://github.com/settings/profile", "https://github.com/login", "Sign in to GitHub · GitHub", nil)
	assessment, block, handoff, err := loginHandoff{}.LoginChallenge(call, map[string]any{"url": "https://github.com/settings/profile"}, nil)
	if err != nil || !handoff {
		t.Fatalf("a redirect to the sign-in page must ask for a handoff: handoff=%v err=%v fields=%#v", handoff, err, assessment.Fields)
	}
	if assessment.Fields["state"] != "challenged" || assessment.Fields["confidence"] != "structured_redirect" {
		t.Fatalf("assessment = %#v", assessment.Fields)
	}
	if block.LoginHandoffURL != "https://github.com/settings/profile" || block.SiteOrigin != "https://github.com" {
		t.Fatalf("the handoff must reopen the page the owner asked for: %#v", block)
	}

	// The provider not knowing does not hide the redirect.
	call = opened("https://github.com/settings/profile", "https://github.com/login", "Sign in to GitHub · GitHub",
		map[string]any{"browser_page_auth_state": "unknown", "browser_page_auth_confidence": "insufficient"})
	if _, _, handoff, _ := (loginHandoff{}).LoginChallenge(call, nil, nil); !handoff {
		t.Fatal("a provider that cannot tell must not hide a sign-in redirect")
	}
	// A provider that saw a signed-in page wins.
	call = opened("https://github.com/settings/profile", "https://github.com/login", "Sign in to GitHub · GitHub",
		map[string]any{"browser_page_auth_state": "authenticated"})
	if _, _, handoff, _ := (loginHandoff{}).LoginChallenge(call, nil, nil); handoff {
		t.Fatal("provider evidence of a signed-in page must outrank the redirect")
	}

	for name, call := range map[string]app.ToolCall{
		"the page asked for":            opened("https://github.com/login", "https://github.com/login", "Sign in to GitHub · GitHub", nil),
		"an ordinary redirect":          opened("https://example.org/old", "https://example.org/new", "Example Domain", nil),
		"page text that mentions login": opened("https://example.org/a", "https://example.org/a", "How to sign in", nil),
	} {
		if _, _, handoff, _ := (loginHandoff{}).LoginChallenge(call, nil, nil); handoff {
			t.Errorf("%s must not ask for a handoff", name)
		}
	}
}
