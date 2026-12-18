package xfeed

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// cdn is a stand-in for X's CDN: paths ending .jpg are pictures, .mp4
// videos, /gone answers 404 and /html the wrong type. gate, when set,
// holds every request until it is closed.
type cdn struct {
	mu    sync.Mutex
	hits  []string
	gate  chan struct{}
	large int
}

func (c *cdn) serve(w http.ResponseWriter, r *http.Request) {
	c.mu.Lock()
	c.hits = append(c.hits, r.URL.Path)
	gate := c.gate
	c.mu.Unlock()
	if gate != nil {
		<-gate
	}
	switch {
	case r.URL.Path == "/gone":
		http.NotFound(w, r)
	case r.URL.Path == "/html":
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("<html>"))
	case r.URL.Path == "/big.jpg":
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = w.Write(make([]byte, c.large))
	case strings.HasSuffix(r.URL.Path, ".jpg"):
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = w.Write([]byte("jpeg:" + r.URL.Path))
	case strings.HasSuffix(r.URL.Path, ".mp4"):
		w.Header().Set("Content-Type", "video/mp4")
		_, _ = w.Write([]byte("mp4:" + r.URL.Path))
	}
}

func (c *cdn) paths() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string{}, c.hits...)
}

func newMediaStore(t *testing.T, dir string, change func(*MediaConfig)) (*mediaStore, *cdn, string) {
	t.Helper()
	c := &cdn{}
	server := httptest.NewTLSServer(http.HandlerFunc(c.serve))
	t.Cleanup(server.Close)
	host, _ := url.Parse(server.URL)
	cfg := MediaConfig{Dir: dir, Client: server.Client(), AllowHost: func(h string) bool { return h == host.Hostname() }}
	if change != nil {
		change(&cfg)
	}
	m, err := openMediaStore(cfg, time.Now)
	if err != nil {
		t.Fatal(err)
	}
	return m, c, server.URL
}

func TestChooseVariant(t *testing.T) {
	const v = "https://video.twimg.com/ext_tw_video/1/pu/vid/avc1/"
	variants := []rawVariant{
		{URL: v + "480x270/a.mp4", Bitrate: 256000},
		{URL: v + "1280x720/c.mp4", Bitrate: 2176000},
		{URL: v + "1920x1080/d.mp4", Bitrate: 10368000},
		{URL: v + "640x360/b.mp4", Bitrate: 832000},
		{URL: "https://evil.example/e.mp4", Bitrate: 99000000},
	}
	// 30 s: 720p is about 8 MB and is taken over 1080p.
	if got, ok := chooseVariant(variants, 30000, 48<<20); !ok || !strings.HasSuffix(got, "1280x720/c.mp4") {
		t.Fatalf("30 s = %q %v", got, ok)
	}
	// 5 min: 720p is about 82 MB, 360p about 31 MB.
	if got, ok := chooseVariant(variants, 300000, 48<<20); !ok || !strings.HasSuffix(got, "640x360/b.mp4") {
		t.Fatalf("5 min = %q %v", got, ok)
	}
	// 30 min: even 270p (about 58 MB) is too large.
	if got, ok := chooseVariant(variants, 1800000, 48<<20); ok {
		t.Fatalf("30 min = %q", got)
	}
	// A GIF has one variant without bitrate or duration.
	if got, ok := chooseVariant([]rawVariant{{URL: "https://video.twimg.com/tweet_video/g.mp4"}}, 0, 48<<20); !ok || got == "" {
		t.Fatalf("gif = %q %v", got, ok)
	}
}

func TestPostsCarryKeysNotAddresses(t *testing.T) {
	m, err := openMediaStore(MediaConfig{Dir: t.TempDir()}, time.Now)
	if err != nil {
		t.Fatal(err)
	}
	raw := `{"posts":[{"id":"1","url":"https://x.com/a/status/1","avatar":"https://pbs.twimg.com/profile_images/1/a_normal.jpg","media":[
		{"type":"photo","url":"https://pbs.twimg.com/media/P.jpg","width":1200,"height":675},
		{"type":"video","url":"https://pbs.twimg.com/ext_tw_video_thumb/1/pu/img/V.jpg","durationMs":20000,"variants":[
			{"url":"https://video.twimg.com/ext_tw_video/1/pu/vid/avc1/640x360/v.mp4","bitrate":832000}]},
		{"type":"animated_gif","url":"https://pbs.twimg.com/tweet_video_thumb/G.jpg","variants":[{"url":"https://video.twimg.com/tweet_video/G.mp4","bitrate":0}]},
		{"type":"video","url":"https://pbs.twimg.com/ext_tw_video_thumb/2/pu/img/L.jpg","durationMs":7200000,"variants":[
			{"url":"https://video.twimg.com/ext_tw_video/2/pu/vid/avc1/480x270/l.mp4","bitrate":256000}]},
		{"type":"photo","url":"https://evil.example/x.jpg"}]}],"hasMore":false}`
	page, problem := decodeTimeline(json.RawMessage(raw), m)
	if problem != nil || len(page.Posts) != 1 {
		t.Fatalf("page = %+v %v", page, problem)
	}
	p := page.Posts[0]
	encoded, _ := json.Marshal(p)
	if strings.Contains(string(encoded), "twimg") || strings.Contains(string(encoded), "evil") {
		t.Fatalf("post carries an address: %s", encoded)
	}
	if len(p.Media) != 4 || p.AvatarKey != mediaKey("https://pbs.twimg.com/profile_images/1/a_bigger.jpg") {
		t.Fatalf("post = %+v", p)
	}
	photo, video, gif, long := p.Media[0], p.Media[1], p.Media[2], p.Media[3]
	if photo.Kind != "photo" || photo.Width != 1200 || photo.Thumb != mediaKey("https://pbs.twimg.com/media/P.jpg?name=small") ||
		photo.Large != mediaKey("https://pbs.twimg.com/media/P.jpg?name=large") || photo.Video != "" {
		t.Fatalf("photo = %+v", photo)
	}
	if video.Kind != "video" || video.DurationMS != 20000 || video.Video != mediaKey("https://video.twimg.com/ext_tw_video/1/pu/vid/avc1/640x360/v.mp4") {
		t.Fatalf("video = %+v", video)
	}
	if gif.Kind != "gif" || gif.Video == "" {
		t.Fatalf("gif = %+v", gif)
	}
	if long.Video != "" || !long.VideoTooLarge {
		t.Fatalf("two-hour video = %+v", long)
	}
	// Every key is known: the phone may ask for it.
	for _, key := range []string{photo.Thumb, photo.Large, video.Video, gif.Video, p.AvatarKey} {
		if _, ok := m.sources[key]; !ok {
			t.Fatalf("key %s not registered", key)
		}
	}
	if m.register("http://pbs.twimg.com/media/P.jpg", classPicture) != "" || m.register("https://evil.example/a.jpg", classPicture) != "" {
		t.Fatal("registered an address outside X's CDN")
	}
}

func TestMediaDownloadsOnAskAndServesAfterRestart(t *testing.T) {
	dir := t.TempDir()
	m, c, base := newMediaStore(t, dir, nil)
	key := m.register(base+"/p.jpg", classPicture)
	if got := m.state(key, true); got.State != "loading" {
		t.Fatalf("first ask = %+v", got)
	}
	m.wait()
	got := m.state(key, true)
	sum := sha256.Sum256([]byte("jpeg:/p.jpg"))
	if got.State != "ready" || got.Object == nil || got.Object.ObjectID != key || got.Object.ContentType != "image/jpeg" ||
		got.Object.SHA256 != hex.EncodeToString(sum[:]) || got.Object.Size != int64(len("jpeg:/p.jpg")) {
		t.Fatalf("ready = %+v", got)
	}
	if hits := c.paths(); len(hits) != 1 {
		t.Fatalf("hits = %v", hits)
	}
	// A new process no longer knows the source but serves the file.
	again, _, _ := newMediaStore(t, dir, nil)
	object, path, ok := again.object(key)
	data, _ := os.ReadFile(path)
	if !ok || object.SHA256 != got.Object.SHA256 || string(data) != "jpeg:/p.jpg" {
		t.Fatalf("after restart = %+v %q %v", object, data, ok)
	}
	if got := again.state(mediaKey(base+"/other.jpg"), true); got.State != "failed" || got.Error.Code != "x_media_unknown" {
		t.Fatalf("unknown key = %+v", got)
	}
}

func TestMediaFailures(t *testing.T) {
	m, c, base := newMediaStore(t, t.TempDir(), func(cfg *MediaConfig) { cfg.PictureLimit = 1000 })
	c.large = 2000
	cases := map[string]string{"/gone": "x_media_gone", "/html": "x_media_failed", "/big.jpg": "x_media_too_large"}
	for path, code := range cases {
		key := m.register(base+path, classPicture)
		m.state(key, true)
		m.wait()
		if got := m.state(key, true); got.State != "failed" || got.Error == nil || got.Error.Code != code {
			t.Fatalf("%s = %+v", path, got)
		}
	}
	// A remembered failure is not fetched again while it lasts.
	before := len(c.paths())
	m.state(mediaKey(base+"/gone"), true)
	m.wait()
	if len(c.paths()) != before {
		t.Fatal("a remembered failure was fetched again")
	}
	if entries, _ := os.ReadDir(m.cfg.Dir); len(entries) != 0 {
		t.Fatalf("failed downloads left files: %v", entries)
	}
}

func TestAskedDownloadsGoBeforePrefetches(t *testing.T) {
	m, c, base := newMediaStore(t, t.TempDir(), func(cfg *MediaConfig) { cfg.PictureWorkers = 1 })
	gate := make(chan struct{})
	c.mu.Lock()
	c.gate = gate
	c.mu.Unlock()
	var keys []string
	for _, name := range []string{"/1.jpg", "/2.jpg", "/3.jpg"} {
		keys = append(keys, m.register(base+name, classPicture))
	}
	asked := m.register(base+"/asked.jpg", classPicture)
	m.prefetch(keys...)
	// The only worker is held on the first prefetch; the rest wait behind the asked one.
	for len(c.paths()) == 0 {
		time.Sleep(time.Millisecond)
	}
	m.state(asked, true)
	close(gate)
	m.wait()
	if hits := c.paths(); strings.Join(hits, " ") != "/1.jpg /asked.jpg /2.jpg /3.jpg" {
		t.Fatalf("order = %v", hits)
	}
	// A prefetched key that is asked for is fetched once.
	if got := m.state(keys[1], true); got.State != "ready" {
		t.Fatalf("prefetched = %+v", got)
	}
}

func TestMediaCacheKeepsItsLimit(t *testing.T) {
	m, _, base := newMediaStore(t, t.TempDir(), func(cfg *MediaConfig) { cfg.MaxBytes = 25 })
	first := m.register(base+"/aaaa.jpg", classPicture)  // 14 bytes
	second := m.register(base+"/bbbb.jpg", classPicture) // 14 bytes
	m.state(first, true)
	m.wait()
	m.mu.Lock()
	m.entries[first].used = time.Now().Add(-time.Hour)
	m.mu.Unlock()
	m.state(second, true)
	m.wait()
	if _, _, ok := m.object(first); ok {
		t.Fatal("the least recently used file was kept over the limit")
	}
	if _, _, ok := m.object(second); !ok || m.total != 14 {
		t.Fatalf("total = %d", m.total)
	}
	if _, err := os.Stat(filepath.Join(m.cfg.Dir, first+".bin")); !os.IsNotExist(err) {
		t.Fatal("evicted file is still on disk")
	}
}

// The script's parse section, run in Node against a HomeTimeline-shaped
// response with a photo, a video and a GIF.
func TestScriptReadsStructuredMedia(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	start := strings.Index(userscript, "// --- parse:begin")
	end := strings.Index(userscript, "// --- parse:end")
	if start < 0 || end < start {
		t.Fatal("parse section not found")
	}
	tweet := map[string]any{"__typename": "Tweet", "rest_id": "7",
		"core": map[string]any{"user_results": map[string]any{"result": map[string]any{"core": map[string]any{"name": "A", "screen_name": "a"}}}},
		"legacy": map[string]any{"created_at": "Wed Dec 16 01:00:00 +0000 2026", "full_text": "hi", "extended_entities": map[string]any{"media": []any{
			map[string]any{"type": "photo", "media_url_https": "https://pbs.twimg.com/media/P.jpg", "original_info": map[string]any{"width": 1200, "height": 675}},
			map[string]any{"type": "video", "media_url_https": "https://pbs.twimg.com/ext_tw_video_thumb/1/pu/img/V.jpg",
				"video_info": map[string]any{"duration_millis": 20000, "variants": []any{
					map[string]any{"content_type": "application/x-mpegURL", "url": "https://video.twimg.com/ext_tw_video/1/pu/pl/v.m3u8"},
					map[string]any{"content_type": "video/mp4", "bitrate": 832000, "url": "https://video.twimg.com/ext_tw_video/1/pu/vid/avc1/640x360/v.mp4"}}}},
			map[string]any{"type": "animated_gif", "media_url_https": "https://pbs.twimg.com/tweet_video_thumb/G.jpg",
				"video_info": map[string]any{"variants": []any{map[string]any{"content_type": "video/mp4", "bitrate": 0, "url": "https://video.twimg.com/tweet_video/G.mp4"}}}},
			map[string]any{"type": "photo", "media_url_https": "https://evil.example/x.jpg"}}}}}
	input, _ := json.Marshal(tweet)
	program := userscript[start:end] + "\nprocess.stdout.write(JSON.stringify(toPost(" + string(input) + ").media));\n"
	script := filepath.Join(t.TempDir(), "parse.js")
	if err := os.WriteFile(script, []byte(program), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(node, script).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	var media []rawMedia
	if err := json.Unmarshal(out, &media); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if len(media) != 3 || media[0].Type != "photo" || media[0].Width != 1200 ||
		media[1].Type != "video" || media[1].DurationMs != 20000 || len(media[1].Variants) != 1 || media[1].Variants[0].Bitrate != 832000 ||
		media[2].Type != "animated_gif" || len(media[2].Variants) != 1 {
		t.Fatalf("media = %s", out)
	}
}
