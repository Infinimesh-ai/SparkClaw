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
