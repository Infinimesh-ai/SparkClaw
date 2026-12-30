package browserauth

import "testing"

// The readers' vocabularies were moved here unchanged. These cases pin the
// places where they disagree, so a later merge is a visible behavior change.
func TestReaderVocabulariesKeepTheirFormerResults(t *testing.T) {
	for _, tc := range []struct {
		text        string
		page        State
		observation bool
		signedIn    bool
	}{
		{"Please sign in to continue", Challenged, true, false},
		{"验证码", Challenged, true, false},
		{"请先登录", Challenged, false, false},
		{"Log in to continue", Challenged, false, false},
		{"Password required", Challenged, false, false},
		{"登录QQ邮箱", Challenged, false, false},
		{"Enter your password", Challenged, true, false},
		{"SSO login", Unknown, true, false},
		{"账号密码", Unknown, true, false},
		{"本资源仅限内网访问，请您使用校园网或登录 SSLVPN 后访问。", Unknown, true, false},
		{"请输入用户名和密码", Unknown, true, false},
		{"Signed in as alice", Unknown, false, true},
		{"Sign out | Please sign in", Authenticated, true, true},
		{"", Unknown, false, false},
	} {
		if got := ClassifyPageText(tc.text).State; got != tc.page {
			t.Errorf("ClassifyPageText(%q) = %s, want %s", tc.text, got, tc.page)
		}
		if got := ObservationChallenge(tc.text); got != tc.observation {
			t.Errorf("ObservationChallenge(%q) = %v, want %v", tc.text, got, tc.observation)
		}
		if got := ObservationSignedIn(tc.text); got != tc.signedIn {
			t.Errorf("ObservationSignedIn(%q) = %v, want %v", tc.text, got, tc.signedIn)
		}
	}
	for title, want := range map[string]bool{"Sign in": true, " LOGIN REQUIRED ": true, "QQ邮箱登录": true, "Sign in help": false} {
		if got := TitleChallenge(title); got != want {
			t.Errorf("TitleChallenge(%q) = %v, want %v", title, got, want)
		}
	}
}

func TestClassifySnapshot(t *testing.T) {
	login := ClassifySnapshot(Snapshot{Title: "Sign in", URL: "https://example.com/login", Controls: []SnapshotControl{{Name: "Email", Role: "textbox", Interactive: true}, {Name: "Password", Role: "textbox", Interactive: true}}})
	if login.State != Challenged || login.Confidence != "accessibility_tree" {
		t.Fatalf("login form = %#v", login)
	}
	signedIn := ClassifySnapshot(Snapshot{Title: "Inbox", Controls: []SnapshotControl{{Name: "Sign out", Role: "button", Interactive: true}}})
	if signedIn.State != Authenticated || signedIn.Confidence != "explicit_ui" {
		t.Fatalf("sign-out control = %#v", signedIn)
	}
	docs := ClassifySnapshot(Snapshot{Title: "Login API reference", Controls: []SnapshotControl{{Name: "Password", Role: "textbox"}}})
	if docs.State != Unknown || docs.Confidence != "insufficient" {
		t.Fatalf("documentation page = %#v", docs)
	}
	kept := ClassifySnapshot(Snapshot{Title: "Home", Confidence: "provider"})
	if kept.State != Unknown || kept.Confidence != "" {
		t.Fatalf("provider confidence must stand: %#v", kept)
	}
}

func TestClassifyRedirect(t *testing.T) {
	cases := []struct {
		name, requested, landed, title string
		want                           State
	}{
		{"sign-in redirect", "https://github.com/settings/profile", "https://github.com/login", "Sign in to GitHub · GitHub", Challenged},
		{"sign-in redirect on another host", "https://mail.example.cn/inbox", "https://passport.example.cn/sso/login?service=mail", "用户登录", Challenged},
		{"same page", "https://github.com/login", "https://github.com/login", "Sign in to GitHub · GitHub", Unknown},
		{"only the query changed", "https://example.org/a?x=1", "https://example.org/a/", "Sign in", Unknown},
		{"asked for a sign-in page", "https://example.org/login", "https://example.org/session/login", "Sign in", Unknown},
		{"redirect to an ordinary page", "https://example.org/old", "https://example.org/new", "Sign in to continue", Unknown},
		{"sign-in route without a sign-in title", "https://example.org/a", "https://example.org/auth/callback", "Dashboard", Unknown},
		{"documentation about sign-in", "https://example.org/a", "https://example.org/docs/login", "Login API reference", Unknown},
		{"no requested address", "", "https://github.com/login", "Sign in to GitHub · GitHub", Unknown},
		{"not a web address", "https://example.org/a", "about:blank", "Sign in", Unknown},
	}
	for _, tc := range cases {
		got := ClassifyRedirect(tc.requested, tc.landed, tc.title)
		if got.State != tc.want {
			t.Errorf("%s: ClassifyRedirect state = %q, want %q", tc.name, got.State, tc.want)
		}
		if tc.want == Challenged && got.Confidence != "structured_redirect" {
			t.Errorf("%s: confidence = %q", tc.name, got.Confidence)
		}
	}
}

func TestChaoxingDashboardRequiresAccountHeadingAndApplicationShell(t *testing.T) {
	dashboard := Snapshot{
		Title: "个人空间", URL: "https://i.chaoxing.com/base",
		Text:     "Your workspace contains courses, incoming messages, course notes and the cloud drive for your account.",
		Controls: []SnapshotControl{{Name: "账号：测试用户", Role: "heading"}},
	}
	for _, name := range []string{"Courses", "Notes", "Inbox", "Cloud Drive", "消息", "课表"} {
		dashboard.Controls = append(dashboard.Controls, SnapshotControl{Name: name, Role: "menuitem", Interactive: true})
	}
	if got := ClassifySnapshot(dashboard); got.State != Authenticated {
		t.Fatal(got)
	}
	for _, change := range []func(*Snapshot){
		func(s *Snapshot) { s.URL = "https://example.org/base" },
		func(s *Snapshot) { s.Title = "公共课程" },
		func(s *Snapshot) { s.Controls = s.Controls[1:] },
		func(s *Snapshot) { s.Controls = s.Controls[:1] },
	} {
		page := dashboard
		change(&page)
		if got := ClassifySnapshot(page); got.State == Authenticated {
			t.Fatal(got)
		}
	}
}

func TestTwoFactorIsAWordNotPartOfAnID(t *testing.T) {
	for _, text := range []string{"draft_action_id: browser_draft_1ff2fe0edbb32fa9", "digest 2fa01c6fae33d529"} {
		if ObservationChallenge(text) || ClassifyPageText(text).State != Unknown {
			t.Errorf("%q was taken for a sign-in", text)
		}
	}
	for _, text := range []string{"Enter your 2FA code", "请完成2FA验证", "2fa"} {
		if !ObservationChallenge(text) || ClassifyPageText(text).State != Challenged {
			t.Errorf("%q was not taken for a sign-in", text)
		}
	}
}
