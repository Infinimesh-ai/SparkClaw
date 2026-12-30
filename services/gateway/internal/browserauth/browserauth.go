// Package browserauth classifies what a browser page shows about sign-in.
//
// Every reader reports the same typed Assessment: the rendered page read
// (toolhub browser.read), the accessibility snapshot (browserautomation) and
// the Runtime's view of a finished browser tool call (agent). The readers'
// evidence vocabularies live together here but stay separate: they differ in
// details, and merging them into one list would change what each reader
// detects.
package browserauth

import (
	"net/url"
	"regexp"
	"strings"
)

// State is the sign-in state a page shows.
type State string

const (
	Unknown       State = "unknown"
	Challenged    State = "challenged"
	Authenticated State = "authenticated"
)

// Assessment is one reader's classification of a page.
type Assessment struct {
	State      State
	Confidence string
	Signals    []string
}

// Rendered page text (browser.read) -----------------------------------------

var pageSignOutMarkers = []string{
	"sign out", "log out", "退出登录", "安全退出", "注销登录",
}

var pageChallengeMarkers = []string{
	"please sign in", "sign in to continue", "login required", "log in to view", "log in to continue",
	"enter your password", "password required",
	"captcha", "verification code", "sms code", "two-factor",
	"paywall", "subscribe to continue", "members only", "access denied",
	"请登录", "请先登录", "登录后查看", "登录后访问", "未登录", "重新登录",
	"账号登录", "密码登录", "扫码登录", "登录qq邮箱", "验证码", "短信验证码", "付费墙",
}

// twoFactorPattern takes "2fa" only as a word: tool results carry random ids
// and digests, and three hex digits of one are no request to sign in.
var twoFactorPattern = regexp.MustCompile(`(?i)\b2fa\b`)

// ClassifyPageText classifies the title and text of a read page. A visible
// sign-out control wins over any challenge wording.
func ClassifyPageText(text string) Assessment {
	text = strings.ToLower(text)
	for _, marker := range pageSignOutMarkers {
		if strings.Contains(text, marker) {
			return Assessment{State: Authenticated, Confidence: "explicit_text", Signals: []string{"visible_sign_out_text"}}
		}
	}
	challenged := twoFactorPattern.MatchString(text)
	for _, marker := range pageChallengeMarkers {
		challenged = challenged || strings.Contains(text, marker)
	}
	if challenged {
		return Assessment{State: Challenged, Confidence: "explicit_text", Signals: []string{"explicit_login_instruction"}}
	}
	return Assessment{State: Unknown, Confidence: "insufficient", Signals: []string{}}
}

// Tool observation text (agent) ---------------------------------------------

var observationChallengeMarkers = []string{
	"please sign in", "sign in to continue", "login required", "log in to view", "authentication required",
	"captcha", "verification code", "sms code", "two-factor", "sso login", "cas login",
	"access denied", "members only", "paywall", "subscribe to continue",
	"请登录", "登录后查看", "未登录", "验证码", "短信验证码", "扫码登录", "账号密码",
	"访问受限", "vpn登录", "cas登录", "cas认证",
}

// ObservationChallenge reports whether text gathered from a browser tool
// observation asks for sign-in or verification.
func ObservationChallenge(text string) bool {
	text = strings.ToLower(strings.TrimSpace(text))
	if text == "" {
		return false
	}
	if twoFactorPattern.MatchString(text) {
		return true
	}
	for _, marker := range observationChallengeMarkers {
		if strings.Contains(text, marker) {
			return true
		}
	}
	limitedResource := containsAny(text, "本资源仅限内网访问", "仅限内网", "内网访问", "restricted resource")
	authInstruction := containsAny(text,
		"请您使用校园网", "请使用校园网", "登录 sslvpn", "登录sslvpn", "login with vpn", "connect to vpn",
	)
	if limitedResource && authInstruction {
		return true
	}
	return containsAny(text, "password", "密码") &&
		containsAny(text, "enter", "input", "textbox", "username", "account", "请输入", "输入", "用户名", "账号")
}

// ObservationSignedIn reports whether observation text shows a signed-in
// control.
func ObservationSignedIn(text string) bool {
	text = strings.ToLower(strings.TrimSpace(text))
	return containsAny(text,
		"sign out", "log out", "signed in as",
		"退出登录", "安全退出", "注销登录",
	)
}

// TitleChallenge reports whether a structured page title is itself a sign-in
// gate.
func TitleChallenge(title string) bool {
	title = strings.ToLower(strings.TrimSpace(title))
	return title == "login required" || title == "sign in" ||
		strings.Contains(title, "登录qq邮箱") || strings.Contains(title, "qq邮箱登录")
}

// Opened page (agent) --------------------------------------------------------

// ClassifyRedirect classifies a page that was asked for at requested and
// arrived at landed with title. It reports a challenge only when the site
// sent the request elsewhere, to a sign-in route whose title is a sign-in
// title; a page the caller asked for by its own sign-in address is not a
// redirect.
func ClassifyRedirect(requested, landed, title string) Assessment {
	unknown := Assessment{State: Unknown, Confidence: "insufficient", Signals: []string{}}
	from, fromOK := redirectLocation(requested)
	to, toOK := redirectLocation(landed)
	if !fromOK || !toOK || from == to {
		return unknown
	}
	if snapshotRoutePattern.MatchString(from) || !snapshotRoutePattern.MatchString(to) {
		return unknown
	}
	title = strings.TrimSpace(title)
	if !snapshotTitlePattern.MatchString(title) || snapshotDocumentationPattern.MatchString(title) {
		return unknown
	}
	return Assessment{State: Challenged, Confidence: "structured_redirect", Signals: []string{"auth_redirect_route", "auth_redirect_title"}}
}

// redirectLocation is the host and path of an http(s) address, the part a
// sign-in redirect changes.
func redirectLocation(raw string) (string, bool) {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Hostname() == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return "", false
	}
	return strings.ToLower(parsed.Hostname()) + "/" + strings.ToLower(strings.Trim(parsed.Path, "/")), true
}

func containsAny(content string, needles ...string) bool {
	lower := strings.ToLower(content)
	for _, needle := range needles {
		if strings.Contains(lower, strings.ToLower(needle)) {
			return true
		}
	}
	return false
}

// Accessibility snapshot (browserautomation) --------------------------------

var (
	snapshotTitlePattern               = regexp.MustCompile(`(?i)(?:登录|登陆|sign[[:space:]-]*in|log[[:space:]-]*in|login)`)
	snapshotRoutePattern               = regexp.MustCompile(`(?i)(?:[/#?&=._-])(?:login|signin|sign-in|logon|auth|oauth|sso|verify|verification|captcha)(?:[/#?&=._-]|$)`)
	snapshotAuthControlPattern         = regexp.MustCompile(`(?i)(?:登录|登陆|sign[[:space:]-]*in|log[[:space:]-]*in|login|password|passcode|验证码|verification[[:space:]-]*code|one[[:space:]-]*time[[:space:]-]*code|captcha)`)
	snapshotSignOutControlPattern      = regexp.MustCompile(`(?i)(?:退出登录|安全退出|注销登录|sign[[:space:]-]*out|log[[:space:]-]*out|logout)`)
	snapshotAccountControlPattern      = regexp.MustCompile(`(?i)(?:个人中心|我的账户|账户设置|账号设置|用户菜单|个人资料|my[[:space:]-]*account|account[[:space:]-]*settings|profile|user[[:space:]-]*menu|avatar)`)
	snapshotCredentialControlPattern   = regexp.MustCompile(`(?i)(?:账号|帐号|用户名|邮箱|手机号|username|email|phone|password|passcode)`)
	snapshotVerificationControlPattern = regexp.MustCompile(`(?i)(?:验证码|短信验证|verification[[:space:]-]*code|one[[:space:]-]*time[[:space:]-]*code|captcha|\botp\b)`)
	snapshotAccountHeadingPattern      = regexp.MustCompile(`^账号[：:]\s*[^[:space:]：:][^\r\n]{0,79}$`)
	snapshotIdentityPattern            = regexp.MustCompile(`(?i)[a-z0-9.!#$%&'*+/=?^_{|}~-]+@[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?)+`)
	snapshotLoginPromptPattern         = regexp.MustCompile(`(?i)(?:请(?:先)?登录|登录后(?:查看|访问|继续)|未登录|重新登录|账号登录|密码登录|扫码登录|please[[:space:]]+sign[[:space:]]+in|sign[[:space:]]+in[[:space:]]+to[[:space:]]+continue|login[[:space:]]+required|log[[:space:]]+in[[:space:]]+to[[:space:]]+(?:view|continue)|enter[[:space:]]+(?:your[[:space:]]+)?password)`)
	snapshotDocumentationPattern       = regexp.MustCompile(`(?i)(?:documentation|developer[[:space:]]+guide|api[[:space:]]+reference|文档|开发指南|接口说明)`)
	snapshotApplicationLandmarkPattern = regexp.MustCompile(`(?im)^\s*-\s+(?:main|navigation|menubar|tree|complementary)(?:\s|$)`)
)

// SnapshotControl is one control of an accessibility snapshot.
type SnapshotControl struct {
	Name        string
	Role        string
	Interactive bool
}

// Snapshot is the page evidence of an accessibility snapshot. Signals and
// Confidence are what the page provider already reported.
type Snapshot struct {
	Title      string
	URL        string
	Text       string
	Tree       string
	Controls   []SnapshotControl
	Signals    []string
	Confidence string
}

// ClassifySnapshot classifies an accessibility snapshot. An empty Confidence
// in the result means the provider's own confidence stands.
func ClassifySnapshot(page Snapshot) Assessment {
	title := page.Title
	titleGate := snapshotTitlePattern.MatchString(strings.TrimSpace(title))
	routeGate := snapshotRoutePattern.MatchString(strings.ToLower(strings.TrimSpace(page.URL)))
	authControls := 0
	credentialControls := 0
	verificationControls := 0
	interactiveControls := 0
	applicationLandmarks := 0
	authFrame := false
	signOutControl := false
	accountControl := false
	identityControl := false
	// The Chaoxing workspace shows the signed-in identity in an account
	// heading. Limit this signal to its protected dashboard and the existing
	// application-shell check; never record the displayed account name.
	dashboardURL, parseErr := url.Parse(page.URL)
	chaoxingDashboard := parseErr == nil && dashboardURL.Scheme == "https" &&
		dashboardURL.Host == "i.chaoxing.com" && dashboardURL.User == nil &&
		dashboardURL.EscapedPath() == "/base" && strings.TrimSpace(title) == "个人空间"
	for _, control := range page.Controls {
		name := strings.TrimSpace(control.Name)
		if name == "" {
			continue
		}
		role := strings.ToLower(strings.TrimSpace(control.Role))
		if control.Interactive {
			interactiveControls++
		}
		if role == "main" || role == "navigation" || role == "menubar" || role == "tree" || role == "complementary" {
			applicationLandmarks++
		}
		if snapshotSignOutControlPattern.MatchString(name) {
			signOutControl = true
			continue
		}
		if snapshotAccountControlPattern.MatchString(name) {
			accountControl = true
		}
		if chaoxingDashboard && role == "heading" && snapshotAccountHeadingPattern.MatchString(name) {
			identityControl = true
		}
		if len(name) <= 200 && snapshotIdentityPattern.MatchString(name) {
			identityControl = true
		}
		if snapshotAuthControlPattern.MatchString(name) {
			authControls++
			if role == "iframe" {
				authFrame = true
			}
		}
		if (role == "textbox" || role == "input") && snapshotCredentialControlPattern.MatchString(name) {
			credentialControls++
		}
		if snapshotVerificationControlPattern.MatchString(name) {
			verificationControls++
		}
	}

	pageText := page.Text
	if snapshotApplicationLandmarkPattern.MatchString(page.Tree) {
		applicationLandmarks++
	}
	if snapshotDocumentationPattern.MatchString(title) && (titleGate || routeGate) {
		return Assessment{State: Unknown, Confidence: "insufficient", Signals: []string{}}
	}
	explicitLoginPrompt := snapshotLoginPromptPattern.MatchString(title + "\n" + pageText)
	challenge := verificationControls > 0 && (titleGate || routeGate || authControls > 0) ||
		credentialControls > 0 && (titleGate || routeGate || authControls > 0) ||
		authFrame && (titleGate || routeGate) ||
		authControls >= 2 && (titleGate || routeGate) ||
		explicitLoginPrompt && (titleGate || routeGate)

	signals := page.Signals
	usableApplicationShell := !titleGate && !routeGate && len([]rune(strings.TrimSpace(pageText))) >= 80 &&
		(applicationLandmarks > 0 && interactiveControls >= 4 || interactiveControls >= 6 || identityControl && interactiveControls >= 4)
	if usableApplicationShell {
		signals = appendUnique(signals, "usable_application_shell")
	}
	if signOutControl {
		signals = appendUnique(signals, "visible_sign_out_control")
	}
	if accountControl {
		signals = appendUnique(signals, "visible_account_control")
	}
	if identityControl && usableApplicationShell {
		signals = appendUnique(signals, "visible_identity_control")
	}
	authenticated := signOutControl || usableApplicationShell && (accountControl || identityControl)
	if challenge && authenticated {
		return Assessment{State: Unknown, Confidence: "conflicting", Signals: signals}
	}
	if authenticated {
		confidence := "explicit_ui"
		if identityControl && usableApplicationShell {
			confidence = "application_continuity"
		}
		return Assessment{State: Authenticated, Confidence: confidence, Signals: signals}
	}
	if !challenge {
		confidence := ""
		if usableApplicationShell {
			confidence = "application_shell"
		} else if page.Confidence == "" {
			confidence = "insufficient"
		}
		return Assessment{State: Unknown, Confidence: confidence, Signals: signals}
	}
	if titleGate {
		signals = appendUnique(signals, "snapshot_auth_title")
	}
	if routeGate {
		signals = appendUnique(signals, "snapshot_auth_route")
	}
	if authControls > 0 {
		signals = appendUnique(signals, "snapshot_auth_controls")
	}
	if authFrame {
		signals = appendUnique(signals, "snapshot_auth_frame")
	}
	if credentialControls > 0 {
		signals = appendUnique(signals, "snapshot_credential_controls")
	}
	if verificationControls > 0 {
		signals = appendUnique(signals, "snapshot_verification_controls")
	}
	return Assessment{State: Challenged, Confidence: "accessibility_tree", Signals: signals}
}

func appendUnique(values []string, value string) []string {
	for _, current := range values {
		if current == value {
			return values
		}
	}
	return append(values, value)
}
