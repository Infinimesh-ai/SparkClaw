package xfeed

// Pictures and videos of the posts (docs/xfeed-media-design.md). The phone
// never gets X's addresses: each picture, poster, avatar and chosen video
// variant is handed out as an opaque key ("xm_" + 32 hex digits of the
// source URL's SHA-256), which is also the object id object.read serves.
// Gateway fetches a key's source from X's CDN when the phone asks for it,
// or ahead of time for the thumbnails and avatars of a page it answers, and
// keeps the files in a cache with a size limit.

import (
	"container/list"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	mediaKeyPrefix = "xm_"
	// maxMediaSources is how many handed-out keys Gateway remembers.
	maxMediaSources = 8192
	// videoTargetShortSide is the largest video short side chosen.
	videoTargetShortSide = 720
)

var (
	mediaKeyPattern = regexp.MustCompile(`^xm_[0-9a-f]{32}$`)
	variantSize     = regexp.MustCompile(`/(\d{2,5})x(\d{2,5})/`)
	pictureSize     = regexp.MustCompile(`name=[a-z0-9x]+`)
)

// Media is one picture, video or GIF of a post, as keys the phone asks
// xfeed.media for. Video is empty when no variant fits the download limit
// (VideoTooLarge) or X gave none.
type Media struct {
	Kind          string `json:"kind"`
	Width         int    `json:"width,omitempty"`
	Height        int    `json:"height,omitempty"`
	DurationMS    int64  `json:"duration_ms,omitempty"`
	Thumb         string `json:"thumb"`
	Large         string `json:"large"`
	Video         string `json:"video,omitempty"`
	VideoTooLarge bool   `json:"video_too_large,omitempty"`
}

// MediaArgs is a phone's xfeed.media request.
type MediaArgs struct {
	Key string `json:"key"`
}

// MediaObject describes a cached file; ObjectID is the key.
type MediaObject struct {
	ObjectID    string `json:"object_id"`
	Size        int64  `json:"size"`
	ContentType string `json:"content_type"`
	SHA256      string `json:"sha256"`
}

// MediaState answers xfeed.media: ready with the object to read, loading
// while it downloads, or failed with why.
type MediaState struct {
	Key    string       `json:"key"`
	State  string       `json:"state"`
	Object *MediaObject `json:"object,omitempty"`
	Error  *Problem     `json:"error,omitempty"`
}

type mediaClass int

const (
	classPicture mediaClass = iota
	classVideo
)

type mediaSource struct {
	key   string
	url   string
	class mediaClass
}

type cacheEntry struct {
	MediaObject
	Source string `json:"source"`
	used   time.Time
}

type mediaFailure struct {
	problem Problem
	until   time.Time
}

type mediaQueue struct {
	asked    chan string
	prefetch chan string
}

// MediaConfig bounds the media cache and downloads. Zero values take the
// defaults of the design.
type MediaConfig struct {
	Dir          string
	MaxBytes     int64         // whole cache (1 GiB)
	TTL          time.Duration // unused entries (7 days)
	PictureLimit int64         // one picture (16 MiB)
	VideoLimit   int64         // one video (48 MiB)
	FailFor      time.Duration // a failure is remembered (2 min)
	GoneFor      time.Duration // X answered gone (30 min)
	// Client fetches from X's CDN (tests point it elsewhere with AllowHost).
	Client *http.Client
	// AllowHost decides which hosts are fetched (default pbs/video.twimg.com).
	AllowHost func(host string) bool
	// PictureWorkers and VideoWorkers download at once (4 and 1).
	PictureWorkers int
	VideoWorkers   int
}

type mediaStore struct {
	cfg MediaConfig
	now func() time.Time

	mu      sync.Mutex
	sources map[string]*list.Element // key -> element of order (value *mediaSource)
	order   *list.List
	entries map[string]*cacheEntry
	total   int64
	pending map[string]string // key -> "prefetch", "asked" or "running"
	failed  map[string]mediaFailure
	queues  [2]mediaQueue
	// inflight counts queued and running downloads (tests wait on it).
	inflight sync.WaitGroup
}

func twimgHost(host string) bool { return host == "pbs.twimg.com" || host == "video.twimg.com" }

func openMediaStore(cfg MediaConfig, now func() time.Time) (*mediaStore, error) {
	if strings.TrimSpace(cfg.Dir) == "" {
		return nil, errors.New("media directory is required")
	}
	if err := os.MkdirAll(cfg.Dir, 0o700); err != nil {
		return nil, err
	}
	defaults := []struct {
		value *int64
		def   int64
	}{{&cfg.MaxBytes, 1 << 30}, {&cfg.PictureLimit, 16 << 20}, {&cfg.VideoLimit, 48 << 20}}
	for _, d := range defaults {
		if *d.value <= 0 {
			*d.value = d.def
		}
	}
	durations := []struct {
		value *time.Duration
		def   time.Duration
	}{{&cfg.TTL, 7 * 24 * time.Hour}, {&cfg.FailFor, 2 * time.Minute}, {&cfg.GoneFor, 30 * time.Minute}}
	for _, d := range durations {
		if *d.value <= 0 {
			*d.value = d.def
		}
	}
	if cfg.PictureWorkers <= 0 {
		cfg.PictureWorkers = 4
	}
	if cfg.VideoWorkers <= 0 {
		cfg.VideoWorkers = 1
	}
	if cfg.AllowHost == nil {
		cfg.AllowHost = twimgHost
	}
	allow := cfg.AllowHost
	client := &http.Client{}
	if cfg.Client != nil {
		*client = *cfg.Client
	}
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 || req.URL.Scheme != "https" || !allow(req.URL.Hostname()) {
			return errors.New("redirect leaves X's media hosts")
		}
		return nil
	}
	cfg.Client = client
	m := &mediaStore{cfg: cfg, now: now, sources: map[string]*list.Element{}, order: list.New(),
		entries: map[string]*cacheEntry{}, pending: map[string]string{}, failed: map[string]mediaFailure{}}
	m.load()
	for class, workers := range []int{cfg.PictureWorkers, cfg.VideoWorkers} {
		m.queues[class] = mediaQueue{asked: make(chan string, 256), prefetch: make(chan string, 512)}
		for i := 0; i < workers; i++ {
			go m.work(mediaClass(class))
		}
	}
	return m, nil
}

// mediaKey names a source URL.
func mediaKey(source string) string {
	sum := sha256.Sum256([]byte(source))
	return mediaKeyPrefix + hex.EncodeToString(sum[:16])
}

func (m *mediaStore) binPath(key string) string  { return filepath.Join(m.cfg.Dir, key+".bin") }
func (m *mediaStore) metaPath(key string) string { return filepath.Join(m.cfg.Dir, key+".json") }

// load reads the cache left by an earlier run, dropping what is incomplete
// or expired, then trims it to the limit.
func (m *mediaStore) load() {
	files, _ := os.ReadDir(m.cfg.Dir)
	now := m.now()
	for _, f := range files {
		name := f.Name()
		key := strings.TrimSuffix(name, filepath.Ext(name))
		if !mediaKeyPattern.MatchString(key) {
			_ = os.Remove(filepath.Join(m.cfg.Dir, name))
			continue
		}
		if filepath.Ext(name) != ".json" {
			continue
		}
		raw, err := os.ReadFile(m.metaPath(key))
		var e cacheEntry
		info, serr := os.Stat(m.binPath(key))
		if err != nil || json.Unmarshal(raw, &e) != nil || e.ObjectID != key || serr != nil || info.Size() != e.Size || now.Sub(info.ModTime()) > m.cfg.TTL {
			m.removeFiles(key)
			continue
		}
		e.used = info.ModTime()
		m.entries[key] = &e
		m.total += e.Size
	}
	for _, f := range files {
		key := strings.TrimSuffix(f.Name(), ".bin")
		if filepath.Ext(f.Name()) == ".bin" && m.entries[key] == nil {
			_ = os.Remove(m.binPath(key))
		}
	}
	m.mu.Lock()
	m.evictLocked(0)
	m.mu.Unlock()
}

func (m *mediaStore) removeFiles(key string) {
	_ = os.Remove(m.binPath(key))
	_ = os.Remove(m.metaPath(key))
}

// evictLocked drops expired entries, then the least recently used until
// room more bytes fit under the limit.
func (m *mediaStore) evictLocked(room int64) {
	now := m.now()
	keys := make([]string, 0, len(m.entries))
	for key, e := range m.entries {
		if now.Sub(e.used) > m.cfg.TTL {
			m.dropLocked(key)
			continue
		}
		keys = append(keys, key)
	}
	if m.total+room <= m.cfg.MaxBytes {
		return
	}
	sort.Slice(keys, func(i, j int) bool { return m.entries[keys[i]].used.Before(m.entries[keys[j]].used) })
	for _, key := range keys {
		if m.total+room <= m.cfg.MaxBytes {
			return
		}
		m.dropLocked(key)
	}
}

func (m *mediaStore) dropLocked(key string) {
	if e := m.entries[key]; e != nil {
		m.total -= e.Size
		delete(m.entries, key)
	}
	m.removeFiles(key)
}

// register remembers a source and returns its key; empty for an address
// Gateway will not fetch.
func (m *mediaStore) register(source string, class mediaClass) string {
	u, err := url.Parse(source)
	if err != nil || u.Scheme != "https" || u.User != nil || !m.cfg.AllowHost(u.Hostname()) {
		return ""
	}
	key := mediaKey(source)
	m.mu.Lock()
	defer m.mu.Unlock()
	if el, ok := m.sources[key]; ok {
		m.order.MoveToFront(el)
		return key
	}
	m.sources[key] = m.order.PushFront(&mediaSource{key: key, url: source, class: class})
	for m.order.Len() > maxMediaSources {
		last := m.order.Back()
		m.order.Remove(last)
		delete(m.sources, last.Value.(*mediaSource).key)
	}
	return key
}

// media turns the script's items into keys, choosing the video variant.
func (m *mediaStore) media(items []rawMedia) []Media {
	out := make([]Media, 0, len(items))
	for _, item := range items {
		if !strings.HasPrefix(item.URL, "https://pbs.twimg.com/") {
			continue
		}
		kind := map[string]string{"video": "video", "animated_gif": "gif"}[item.Type]
		if kind == "" {
			kind = "photo"
		}
		media := Media{Kind: kind, Width: max(item.Width, 0), Height: max(item.Height, 0),
			Thumb: m.register(pictureVariant(item.URL, "small"), classPicture),
			Large: m.register(pictureVariant(item.URL, "large"), classPicture)}
		if media.Thumb == "" || media.Large == "" {
			continue
		}
		if kind != "photo" {
			media.DurationMS = max(item.DurationMs, 0)
			if variant, ok := chooseVariant(item.Variants, media.DurationMS, m.cfg.VideoLimit); ok {
				media.Video = m.register(variant, classVideo)
			} else if len(item.Variants) > 0 {
				media.VideoTooLarge = true
			}
		}
		out = append(out, media)
	}
	return out
}

// avatar registers the 73 px avatar.
func (m *mediaStore) avatar(source string) string {
	if !strings.HasPrefix(source, "https://pbs.twimg.com/") {
		return ""
	}
	return m.register(strings.Replace(source, "_normal.", "_bigger.", 1), classPicture)
}

// pictureVariant asks X's image host for a named size.
func pictureVariant(source, name string) string {
	if pictureSize.MatchString(source) {
		return pictureSize.ReplaceAllString(source, "name="+name)
	}
	if strings.Contains(source, "?") {
		return source + "&name=" + name
	}
	return source + "?name=" + name
}

// chooseVariant takes the highest bitrate at most 720 px on its short side
// whose estimated size fits limit, else the smallest that fits. A variant
// of unknown size (a GIF: no bitrate or duration) is taken when it is the
// only one; the download limit still holds.
func chooseVariant(variants []rawVariant, durationMS, limit int64) (string, bool) {
	type option struct {
		url      string
		bitrate  int64
		short    int
		estimate int64
	}
	var options []option
	for _, v := range variants {
		if !strings.HasPrefix(v.URL, "https://video.twimg.com/") {
			continue
		}
		o := option{url: v.URL, bitrate: max(v.Bitrate, 0)}
		if m := variantSize.FindStringSubmatch(v.URL); m != nil {
			var w, h int
			fmt.Sscan(m[1], &w)
			fmt.Sscan(m[2], &h)
			o.short = min(w, h)
		}
		if o.bitrate > 0 && durationMS > 0 {
			o.estimate = o.bitrate * durationMS / 8000
		}
		options = append(options, o)
	}
	if len(options) == 0 {
		return "", false
	}
	if len(options) == 1 && options[0].estimate == 0 {
		return options[0].url, true
	}
	sort.Slice(options, func(i, j int) bool { return options[i].bitrate > options[j].bitrate })
	for _, o := range options {
		if o.estimate > 0 && o.estimate <= limit && (o.short == 0 || o.short <= videoTargetShortSide) {
			return o.url, true
		}
	}
	for i := len(options) - 1; i >= 0; i-- {
		if o := options[i]; o.estimate > 0 && o.estimate <= limit {
			return o.url, true
		}
	}
	return "", false
}

// state answers xfeed.media. With ask a missing file is queued at asked
// priority.
func (m *mediaStore) state(key string, ask bool) MediaState {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := MediaState{Key: key}
	if e := m.entries[key]; e != nil {
		m.touchLocked(key, e)
		object := e.MediaObject
		out.State, out.Object = "ready", &object
		return out
	}
	if f, ok := m.failed[key]; ok && m.now().Before(f.until) {
		problem := f.problem
		out.State, out.Error = "failed", &problem
		return out
	}
	el, ok := m.sources[key]
	if !ok {
		out.State, out.Error = "failed", &Problem{Code: "x_media_unknown", Message: "这项媒体已过期，请刷新推文。"}
		return out
	}
	if ask {
		m.enqueueLocked(el.Value.(*mediaSource), true)
	}
	out.State = "loading"
	return out
}

func (m *mediaStore) touchLocked(key string, e *cacheEntry) {
	now := m.now()
	if now.Sub(e.used) < time.Minute {
		return
	}
	e.used = now
	_ = os.Chtimes(m.binPath(key), now, now)
}

// prefetch queues keys at prefetch priority.
func (m *mediaStore) prefetch(keys ...string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now()
	for _, key := range keys {
		if key == "" || m.entries[key] != nil {
			continue
		}
		if f, ok := m.failed[key]; ok && now.Before(f.until) {
			continue
		}
		if el, ok := m.sources[key]; ok {
			m.enqueueLocked(el.Value.(*mediaSource), false)
		}
	}
}

// enqueueLocked queues a download unless it is queued or running; a
// prefetch that is asked for is queued again at asked priority.
func (m *mediaStore) enqueueLocked(src *mediaSource, asked bool) {
	switch m.pending[src.key] {
	case "running", "asked":
		return
	case "prefetch":
		if !asked {
			return
		}
	}
	q := m.queues[src.class].prefetch
	priority := "prefetch"
	if asked {
		q, priority = m.queues[src.class].asked, "asked"
	}
	select {
	case q <- src.key:
		m.pending[src.key] = priority
		m.inflight.Add(1)
	default:
	}
}

func (m *mediaStore) work(class mediaClass) {
	q := m.queues[class]
	for {
		var key string
		select {
		case key = <-q.asked:
		default:
			select {
			case key = <-q.asked:
			case key = <-q.prefetch:
			}
		}
		m.run(key)
		m.inflight.Done()
	}
}

func (m *mediaStore) run(key string) {
	m.mu.Lock()
	el, known := m.sources[key]
	if m.pending[key] == "running" || m.entries[key] != nil || !known {
		if m.pending[key] != "running" {
			delete(m.pending, key)
		}
		m.mu.Unlock()
		return
	}
	m.pending[key] = "running"
	src := *el.Value.(*mediaSource)
	m.mu.Unlock()

	entry, problem, gone := m.fetch(src)

	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.pending, key)
	if problem != nil {
		until := m.cfg.FailFor
		if gone {
			until = m.cfg.GoneFor
		}
		m.failed[key] = mediaFailure{problem: *problem, until: m.now().Add(until)}
		slog.Warn("X media download failed", "code", problem.Code, "message", problem.Message)
		return
	}
	delete(m.failed, key)
	m.evictLocked(entry.Size)
	if err := os.Rename(m.binPath(key)+".part", m.binPath(key)); err != nil {
		_ = os.Remove(m.binPath(key) + ".part")
		m.failed[key] = mediaFailure{problem: Problem{Code: "x_media_failed", Message: "媒体文件保存失败。"}, until: m.now().Add(m.cfg.FailFor)}
		return
	}
	raw, _ := json.Marshal(entry)
	if err := os.WriteFile(m.metaPath(key), raw, 0o600); err != nil {
		m.removeFiles(key)
		return
	}
	entry.used = m.now()
	m.entries[key] = entry
	m.total += entry.Size
}

// fetch downloads a source into <key>.bin.part; gone says X answered that
// it no longer has it.
func (m *mediaStore) fetch(src mediaSource) (*cacheEntry, *Problem, bool) {
	limit, timeout := m.cfg.PictureLimit, 45*time.Second
	if src.class == classVideo {
		limit, timeout = m.cfg.VideoLimit, 5*time.Minute
	}
	failed := func(format string, args ...any) (*cacheEntry, *Problem, bool) {
		return nil, problemf("x_media_failed", format, args...), false
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, src.url, nil)
	if err != nil {
		return failed("媒体地址无效。")
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/159.0 Safari/537.36")
	resp, err := m.cfg.Client.Do(req)
	if err != nil {
		return failed("下载媒体失败：%v", err)
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone:
		return nil, problemf("x_media_gone", "X 上已没有这项媒体。"), true
	case resp.StatusCode != http.StatusOK:
		return failed("X 返回 HTTP %d。", resp.StatusCode)
	}
	contentType, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if !allowedType(src.class, contentType) {
		return failed("X 返回的内容类型 %q 不是%s。", contentType, map[mediaClass]string{classPicture: "图片", classVideo: "视频"}[src.class])
	}
	tooLarge := problemf("x_media_too_large", "媒体超过 %d MB，请在 X 中查看。", limit>>20)
	if resp.ContentLength > limit {
		return nil, tooLarge, false
	}
	part := m.binPath(src.key) + ".part"
	f, err := os.OpenFile(part, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return failed("媒体文件保存失败。")
	}
	hash := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, hash), io.LimitReader(resp.Body, limit+1))
	cerr := f.Close()
	if err != nil || cerr != nil || n > limit || n == 0 || (resp.ContentLength > 0 && n != resp.ContentLength) {
		_ = os.Remove(part)
		if n > limit {
			return nil, tooLarge, false
		}
		return failed("下载媒体中断。")
	}
	return &cacheEntry{MediaObject: MediaObject{ObjectID: src.key, Size: n, ContentType: contentType, SHA256: hex.EncodeToString(hash.Sum(nil))}, Source: src.url}, nil, false
}

func allowedType(class mediaClass, contentType string) bool {
	if class == classVideo {
		return contentType == "video/mp4"
	}
	switch contentType {
	case "image/jpeg", "image/png", "image/webp", "image/gif":
		return true
	}
	return false
}

// object returns a cached file for object.read.
func (m *mediaStore) object(key string) (MediaObject, string, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	e := m.entries[key]
	if e == nil {
		return MediaObject{}, "", false
	}
	m.touchLocked(key, e)
	return e.MediaObject, m.binPath(key), true
}

// wait blocks until no download is queued or running (tests).
func (m *mediaStore) wait() { m.inflight.Wait() }

// ---------- Service ----------

// IsMediaKey reports whether an object id names an X media file.
func IsMediaKey(id string) bool { return mediaKeyPattern.MatchString(id) }

// Media answers xfeed.media from the cache, queuing the download of a key
// that is not there yet.
func (s *Service) Media(args MediaArgs) (MediaState, error) {
	if !IsMediaKey(args.Key) {
		return MediaState{}, errors.New("key must be an xm_ media key")
	}
	if s.media == nil {
		return MediaState{Key: args.Key, State: "failed", Error: &Problem{Code: "x_unavailable", Message: "Gateway 没有配置媒体缓存。"}}, nil
	}
	return s.media.state(args.Key, true), nil
}

// MediaFile returns a cached media file for object.read.
func (s *Service) MediaFile(key string) (MediaObject, string, bool) {
	if s.media == nil || !IsMediaKey(key) {
		return MediaObject{}, "", false
	}
	return s.media.object(key)
}

// prefetchPosts queues the thumbnails and avatars of posts.
func (s *Service) prefetchPosts(posts ...Post) {
	if s.media == nil {
		return
	}
	keys := make([]string, 0, len(posts)*2)
	for _, p := range posts {
		keys = append(keys, p.AvatarKey)
		for _, item := range p.Media {
			keys = append(keys, item.Thumb)
		}
	}
	s.media.prefetch(keys...)
}
