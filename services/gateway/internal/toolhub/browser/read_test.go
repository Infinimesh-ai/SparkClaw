package browser

import (
	"context"
	"testing"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/config"
)

func TestExtractReadableText(t *testing.T) {
	title, text := extractReadableText("<html><head><title>Test Page</title></head><body><h1>Hello</h1><script>ignore()</script></body></html>", "text/html")
	if title != "Test Page" {
		t.Fatalf("unexpected title: %q", title)
	}
	if text != "Test Page Hello" {
		t.Fatalf("unexpected text: %q", text)
	}
}

func TestBrowserReadUserAgentTargetsLinux(t *testing.T) {
	const want = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/125.0.0.0 Safari/537.36"
	if browserReadUserAgent != want {
		t.Fatalf("browser.read user agent = %q, want %q", browserReadUserAgent, want)
	}
}

func TestBrowserReadAuthDetectionDoesNotTreatAuthenticatedNavigationAsLoginWall(t *testing.T) {
	authenticated := "浙江理工大学 WebVPN 退出登录 软件正版化（激活需登录SSLVPN） 电子资源导航"
	if browserReadDetectAuthChallenge(authenticated) {
		t.Fatalf("authenticated navigation text must not reopen login handoff: %q", authenticated)
	}
	if !browserReadDetectAuthChallenge("Login Required. Please sign in to continue.") {
		t.Fatal("explicit login prompt should remain an auth challenge")
	}
	if !browserReadDetectAuthChallenge("登录QQ邮箱") {
		t.Fatal("QQ Mail login page should remain an auth challenge")
	}
}

func TestBrowserReadAllowsExplicitFixtureHost(t *testing.T) {
	cfg := config.Default()
	cfg.Security.BrowserReadAllowHosts = []string{"127.0.0.1"}
	h := hub{testHost{cfg: cfg}}
	blocked, err := h.isBlockedBrowserHost(context.Background(), "127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	if blocked {
		t.Fatal("explicitly allowlisted fixture host was blocked")
	}
}

func TestBrowserReadDoesNotStartLoginHandoffWhenAutomationIsDisabled(t *testing.T) {
	cfg := config.Default()
	cfg.Tools.BrowserAutomation.Enabled = false
	adapter := &recordingAdapter{}
	h := hub{testHost{cfg: cfg, browser: adapter}}
	state := &browserAuthRunState{OwnerID: "owner", BrowserProfileID: "default"}
	out := map[string]any{"final_url": "https://example.com/login"}
	h.openBrowserLoginHandoff(context.Background(), out, state, map[string]any{}, browserModeMetadata{}, "session", "run")
	if adapter.callTool != "" {
		t.Fatalf("disabled browser automation unexpectedly started %q", adapter.callTool)
	}
	if out["login_handoff_error"] != "browser automation adapter unavailable" {
		t.Fatalf("disabled handoff did not return an explicit error: %#v", out)
	}
}
