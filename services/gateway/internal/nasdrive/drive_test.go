package nasdrive

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"golang.org/x/net/webdav"
	"golang.org/x/text/unicode/norm"
)

const (
	testUser     = "sparkclaw"
	testPassword = "secret"
	testShare    = "/共享/文件"
)

// testServer is a WebDAV share at testShare backed by a temporary folder.
type testServer struct {
	dir string
	url string

	mu       sync.Mutex
	requests map[string]int
	// failMove makes MOVE run but answer 502, as if the reply was lost.
	failMove bool
	down     bool
}

func newTestServer(t *testing.T) *testServer {
	t.Helper()
	server := &testServer{dir: t.TempDir(), requests: map[string]int{}}
	handler := &webdav.Handler{Prefix: testShare, FileSystem: webdav.Dir(server.dir), LockSystem: webdav.NewMemLS()}
	httpServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		server.mu.Lock()
		server.requests[r.Method]++
		down, failMove := server.down, server.failMove
		server.mu.Unlock()
		if down {
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return
		}
		if user, password, ok := r.BasicAuth(); !ok || user != testUser || password != testPassword {
			w.Header().Set("WWW-Authenticate", `Basic realm="nas"`)
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if r.Method == "MOVE" && failMove {
			handler.ServeHTTP(httptest.NewRecorder(), r)
			http.Error(w, "bad gateway", http.StatusBadGateway)
			return
		}
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(httpServer.Close)
	server.url = httpServer.URL + testShare
	return server
}

func (s *testServer) put(t *testing.T, rel, content string) {
	t.Helper()
	name := filepath.Join(s.dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func (s *testServer) read(t *testing.T, rel string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(s.dir, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func (s *testServer) count(method string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.requests[method]
}

func (s *testServer) set(apply func(*testServer)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	apply(s)
}

func newTestClient(t *testing.T, server *testServer, password string) *Client {
	t.Helper()
	client, err := NewClient(ClientConfig{URL: server.url, Username: testUser, Password: password, MaxFileBytes: 1 << 20}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return client
}

func TestNewClientRequiresHTTPSOffLoopback(t *testing.T) {
	cases := map[string]bool{
		"http://127.0.0.1:15005/share":            true,
		"http://localhost:15005/share":            true,
		"http://host.docker.internal:15005/share": true,
		"https://nas.example.org/share":           true,
		"http://192.168.20.252:5005/share":        false,
		"ftp://127.0.0.1/share":                   false,
		"http://user:pw@127.0.0.1/share":          false,
		"/share":                                  false,
	}
	for raw, ok := range cases {
		_, err := NewClient(ClientConfig{URL: raw, Username: "u", Password: "p"}, nil)
		if (err == nil) != ok {
			t.Errorf("NewClient(%q) error = %v, want ok=%v", raw, err, ok)
		}
	}
	if _, err := NewClient(ClientConfig{URL: "http://127.0.0.1/share", Username: "u"}, nil); err == nil {
		t.Error("NewClient without password succeeded")
	}
}

func TestCleanPathRejectsEscapes(t *testing.T) {
	for _, bad := range []string{"", "/", "a/../b", "a//b", "./a", `a\b`, "a/\x00b"} {
		if _, err := CleanPath(bad); err == nil {
			t.Errorf("CleanPath(%q) succeeded", bad)
		}
	}
	nfd := norm.NFD.String("合同/café.pdf")
	got, err := CleanPath("/" + nfd + "/")
	if err != nil || got != "合同/café.pdf" {
		t.Fatalf("CleanPath(nfd) = %q, %v", got, err)
	}
}

func TestClientStatListAndDownloadEncodeNames(t *testing.T) {
	server := newTestServer(t)
	server.put(t, "合同 2025/租房 #1 100%.docx", "lease")
	server.put(t, norm.NFD.String("café.pdf"), "menu")
	client := newTestClient(t, server, testPassword)
	ctx := t.Context()

	entries, err := client.List(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, entry := range entries {
		names[entry.Path] = entry.Dir
	}
	if dir, ok := names["合同 2025"]; !ok || !dir || len(names) != 2 {
		t.Fatalf("root listing = %#v", names)
	}
	if _, ok := names["café.pdf"]; !ok {
		t.Fatalf("NFD name not normalized: %#v", names)
	}

	entry, err := client.Stat(ctx, "合同 2025/租房 #1 100%.docx")
	if err != nil || entry.Dir || entry.Size != 5 || entry.Version() == "" {
		t.Fatalf("Stat = %#v, %v", entry, err)
	}
	var body bytes.Buffer
	if _, err := client.Download(ctx, entry.Path, entry.Size, &body); err != nil || body.String() != "lease" {
		t.Fatalf("Download = %q, %v", body.String(), err)
	}
	if _, err := client.Stat(ctx, "合同 2025/missing.docx"); ErrorCode(err) != CodeNotFound {
		t.Fatalf("missing Stat error = %v", err)
	}
}

func TestClientClassifiesAuthAndLimits(t *testing.T) {
	server := newTestServer(t)
	server.put(t, "big.bin", strings.Repeat("x", 2<<20))
	if _, err := newTestClient(t, server, "wrong").List(t.Context(), ""); ErrorCode(err) != CodeAuthFailed {
		t.Fatalf("wrong password error = %v", err)
	}
	client := newTestClient(t, server, testPassword)
	var sink bytes.Buffer
	if _, err := client.Download(t.Context(), "big.bin", -1, &sink); ErrorCode(err) != CodeTooLarge {
		t.Fatalf("oversized download error = %v", err)
	}
	server.put(t, "small.txt", "abc")
	if _, err := client.Download(t.Context(), "small.txt", 4, &sink); ErrorCode(err) != CodeInvalid {
		t.Fatalf("size mismatch error = %v", err)
	}
	server.set(func(s *testServer) { s.down = true })
	if _, err := client.List(t.Context(), ""); ErrorCode(err) != CodeUnavailable {
		t.Fatalf("server down error = %v", err)
	}
}

func TestClientCreateNeverOverwrites(t *testing.T) {
	server := newTestServer(t)
	server.put(t, "合同/年报.docx", "original")
	client := newTestClient(t, server, testPassword)
	ctx := t.Context()

	if _, err := client.Create(ctx, "合同/年报.docx", strings.NewReader("edited"), 6); ErrorCode(err) != CodeExists {
		t.Fatalf("Create over existing error = %v", err)
	}
	if got := server.read(t, "合同/年报.docx"); got != "original" {
		t.Fatalf("original changed to %q", got)
	}
	entry, err := client.Create(ctx, "合同/年报-2.docx", strings.NewReader("edited"), 6)
	if err != nil || entry.Size != 6 {
		t.Fatalf("Create = %#v, %v", entry, err)
	}
	if got := server.read(t, "合同/年报-2.docx"); got != "edited" {
		t.Fatalf("created content = %q", got)
	}
	assertNoTemporaryUploads(t, server)
}

func TestClientCreateReconcilesLostMoveReply(t *testing.T) {
	server := newTestServer(t)
	server.put(t, "docs/keep.txt", "x")
	client := newTestClient(t, server, testPassword)
	server.set(func(s *testServer) { s.failMove = true })
	entry, err := client.Create(t.Context(), "docs/new.txt", strings.NewReader("hello"), 5)
	if err != nil || entry.Size != 5 {
		t.Fatalf("Create with lost MOVE reply = %#v, %v", entry, err)
	}
	if got := server.read(t, "docs/new.txt"); got != "hello" {
		t.Fatalf("content = %q", got)
	}
	assertNoTemporaryUploads(t, server)
}

func assertNoTemporaryUploads(t *testing.T, server *testServer) {
	t.Helper()
	_ = filepath.WalkDir(server.dir, func(name string, entry os.DirEntry, err error) error {
		if err == nil && strings.HasPrefix(entry.Name(), ".sparkclaw-upload-") {
			t.Errorf("temporary upload left behind: %s", name)
		}
		return nil
	})
}

func newTestDrive(t *testing.T, server *testServer, writeBack bool) *Drive {
	t.Helper()
	return New(newTestClient(t, server, testPassword), writeBack)
}

func TestFindPicksLongestPathSuffix(t *testing.T) {
	server := newTestServer(t)
	for _, rel := range []string{"年报.pdf", "合同/年报.pdf", "2024年报.pdf", "@eaDir/缩略图.pdf", "#recycle/已删.pdf", ".git/隐藏.pdf", "Notes/Q3 Plan.DOCX", "example.org"} {
		server.put(t, rel, rel)
	}
	drive := newTestDrive(t, server, false)
	ctx := t.Context()

	cases := map[string]string{
		"看看我NAS里的2024年报.pdf": "2024年报.pdf",
		"合同/年报.pdf":          "合同/年报.pdf",
		"总结一下nas里的合同/年报.pdf": "合同/年报.pdf",
		"打开q3 plan.docx":     "Notes/Q3 Plan.DOCX",
	}
	for token, want := range cases {
		entry, err := drive.Find(ctx, token)
		if err != nil || entry.Path != want {
			t.Errorf("Find(%q) = %q, %v; want %q", token, entry.Path, err, want)
		}
	}
	if _, err := drive.Find(ctx, "看看我NAS里的年报.pdf"); ErrorCode(err) != CodeAmbiguous {
		t.Errorf("tied names error = %v", err)
	}
	for _, token := range []string{"看看根目录的年报.pdf", "总结 nas/年报.pdf", "summarize the root 年报.pdf"} {
		if entry, err := drive.Find(ctx, token); err != nil || entry.Path != "年报.pdf" {
			t.Errorf("Find(%q) = %q, %v; want the outermost 年报.pdf", token, entry.Path, err)
		}
	}
	for _, token := range []string{"缩略图.pdf", "已删.pdf", "隐藏.pdf", "2023年报.pdf", "q3年报.pdf", "年报", "无关.xlsx", "example.org"} {
		if _, err := drive.Find(ctx, token); ErrorCode(err) != CodeNotFound {
			t.Errorf("Find(%q) error = %v, want not_found", token, err)
		}
	}
}

func TestFindRelistsWhenCachedListingMisses(t *testing.T) {
	server := newTestServer(t)
	server.put(t, "a.txt", "a")
	drive := newTestDrive(t, server, false)
	if _, err := drive.Find(t.Context(), "a.txt"); err != nil {
		t.Fatal(err)
	}
	server.put(t, "新文件.txt", "b")
	if entry, err := drive.Find(t.Context(), "新文件.txt"); err != nil || entry.Path != "新文件.txt" {
		t.Fatalf("Find after upload = %#v, %v", entry, err)
	}
}

func TestFetchReusesUnchangedCopyAndRefetchesChanges(t *testing.T) {
	server := newTestServer(t)
	server.put(t, "合同/年报.pdf", "v1")
	drive := newTestDrive(t, server, false)
	root := t.TempDir()
	ctx := t.Context()

	entry, err := drive.Find(ctx, "合同/年报.pdf")
	if err != nil {
		t.Fatal(err)
	}
	localRel, err := drive.Fetch(ctx, root, entry)
	if err != nil || localRel != "nas/合同/年报.pdf" {
		t.Fatalf("Fetch = %q, %v", localRel, err)
	}
	assertLocal(t, root, localRel, "v1")
	gets := server.count(http.MethodGet)
	if again, err := drive.Fetch(ctx, root, entry); err != nil || again != localRel || server.count(http.MethodGet) != gets {
		t.Fatalf("unchanged Fetch = %q, %v, GETs %d -> %d", again, err, gets, server.count(http.MethodGet))
	}

	server.put(t, "合同/年报.pdf", "v2 longer")
	if err := drive.Refresh(ctx, root, localRel); err != nil {
		t.Fatal(err)
	}
	assertLocal(t, root, localRel, "v2 longer")

	server.set(func(s *testServer) { s.down = true })
	if err := drive.Refresh(ctx, root, localRel); err != nil {
		t.Fatalf("Refresh with drive down = %v", err)
	}
	assertLocal(t, root, localRel, "v2 longer")
	if err := drive.Refresh(ctx, root, "uploads/report.pdf"); err != nil {
		t.Fatalf("Refresh outside mirror = %v", err)
	}
}

func TestFetchNeverReplacesLocalFilesItDoesNotMirror(t *testing.T) {
	server := newTestServer(t)
	server.put(t, "报告.docx", "remote")
	drive := newTestDrive(t, server, false)
	root := t.TempDir()
	// A workflow output that was not saved back sits at the natural name.
	if err := os.MkdirAll(filepath.Join(root, "nas"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "nas", "报告.docx"), []byte("local output"), 0o644); err != nil {
		t.Fatal(err)
	}
	entry, err := drive.Find(t.Context(), "报告.docx")
	if err != nil {
		t.Fatal(err)
	}
	localRel, err := drive.Fetch(t.Context(), root, entry)
	if err != nil || localRel != "nas/报告-2.docx" {
		t.Fatalf("Fetch = %q, %v", localRel, err)
	}
	assertLocal(t, root, "nas/报告.docx", "local output")
	assertLocal(t, root, localRel, "remote")
	if again, err := drive.Fetch(t.Context(), root, entry); err != nil || again != localRel {
		t.Fatalf("second Fetch = %q, %v", again, err)
	}
}

func TestSaveBackCreatesNewDriveFiles(t *testing.T) {
	server := newTestServer(t)
	server.put(t, "合同/年报.docx", "original")
	server.put(t, "合同/年报-2.docx", "someone else")
	drive := newTestDrive(t, server, true)
	root := t.TempDir()
	ctx := t.Context()

	entry, err := drive.Find(ctx, "合同/年报.docx")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := drive.Fetch(ctx, root, entry); err != nil {
		t.Fatal(err)
	}
	output := "nas/合同/年报-2.docx"
	if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(output)), []byte("edited"), 0o644); err != nil {
		t.Fatal(err)
	}
	remote, err := drive.SaveBack(ctx, root, output)
	if err != nil || remote != "合同/年报-3.docx" {
		t.Fatalf("SaveBack = %q, %v", remote, err)
	}
	if server.read(t, "合同/年报.docx") != "original" || server.read(t, "合同/年报-2.docx") != "someone else" || server.read(t, remote) != "edited" {
		t.Fatal("SaveBack changed an existing drive file")
	}
	puts := server.count(http.MethodPut)
	if again, err := drive.SaveBack(ctx, root, output); err != nil || again != remote || server.count(http.MethodPut) != puts {
		t.Fatalf("repeated SaveBack = %q, %v, PUTs %d -> %d", again, err, puts, server.count(http.MethodPut))
	}
	// The saved output is a mirror now: its drive file is found and reused.
	found, err := drive.Find(ctx, "年报-3.docx")
	if err != nil {
		t.Fatal(err)
	}
	if localRel, err := drive.Fetch(ctx, root, found); err != nil || localRel != "nas/合同/年报-3.docx" {
		// The drive name differs from the local output name, so the copy
		// takes its own local name; the output stays untouched.
		t.Fatalf("Fetch saved output = %q, %v", localRel, err)
	}
	assertLocal(t, root, output, "edited")
	assertNoTemporaryUploads(t, server)
}

func TestSaveBackRefusesWhenOffOrOutsideMirror(t *testing.T) {
	server := newTestServer(t)
	root := t.TempDir()
	if _, err := newTestDrive(t, server, false).SaveBack(t.Context(), root, "nas/a.txt"); ErrorCode(err) != CodeInvalid {
		t.Fatalf("SaveBack with write-back off = %v", err)
	}
	if _, err := newTestDrive(t, server, true).SaveBack(t.Context(), root, "uploads/a.txt"); ErrorCode(err) != CodeInvalid {
		t.Fatalf("SaveBack outside mirror = %v", err)
	}
}

func assertLocal(t *testing.T, root, rel, want string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil || string(data) != want {
		t.Fatalf("%s = %q, %v; want %q", rel, data, err, want)
	}
}
