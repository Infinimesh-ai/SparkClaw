package nasdrive

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/text/unicode/norm"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/workspacefiles"
)

// MirrorDir is the workspace directory that holds local copies of drive
// files. Drive path P is copied to MirrorDir/P.
const MirrorDir = "nas"

const (
	listingTTL      = 60 * time.Second
	walkMaxEntries  = 20000
	walkMaxDepth    = 16
	walkTimeout     = 8 * time.Second
	maxSaveAttempts = 50
	maxLocalNames   = 50
	sidecarDir      = ".sparkclaw/state/nas"
	// refreshStatTimeout keeps an unreachable drive from stalling a
	// workflow that already has a local copy.
	refreshStatTimeout = 5 * time.Second
)

// Drive finds drive files by name, copies them into a workspace and saves
// workflow outputs back as new drive files.
type Drive struct {
	client    *Client
	writeBack bool
	now       func() time.Time

	listMu   sync.Mutex
	listing  []Entry
	listedAt time.Time

	// copyMu serializes workspace copies and saves so two runs never write
	// the same local file or sidecar at once.
	copyMu sync.Mutex
}

// New returns a drive over client. writeBack enables SaveBack.
func New(client *Client, writeBack bool) *Drive {
	return &Drive{client: client, writeBack: writeBack, now: time.Now}
}

// WriteBack reports whether workflow outputs are saved back to the drive.
func (d *Drive) WriteBack() bool { return d != nil && d.writeBack }

// IsMirrorPath reports whether a workspace-relative path is inside MirrorDir.
func IsMirrorPath(localRel string) bool {
	return strings.HasPrefix(filepath.ToSlash(filepath.Clean(localRel)), MirrorDir+"/")
}

// Find returns the drive file a filename token from the owner's sentence
// names. The token may carry words written right before the name ("看看我
// NAS里的年报.pdf"); the file whose longest path suffix ends the token wins.
// It fails with not_found, or ambiguous when several files tie.
func (d *Drive) Find(ctx context.Context, token string) (Entry, error) {
	token = normalizeToken(token)
	if !documentExtensions[path.Ext(token)] {
		return Entry{}, newError(CodeNotFound, "find", "", nil)
	}
	listing, cached, err := d.files(ctx, false)
	if err != nil {
		return Entry{}, err
	}
	matches := bestMatches(token, listing)
	if len(matches) == 0 && cached {
		if listing, _, err = d.files(ctx, true); err != nil {
			return Entry{}, err
		}
		matches = bestMatches(token, listing)
	}
	matches = preferOutermost(token, matches)
	switch len(matches) {
	case 0:
		return Entry{}, newError(CodeNotFound, "find", "", nil)
	case 1:
		return matches[0], nil
	default:
		paths := make([]string, 0, len(matches))
		for _, match := range matches {
			paths = append(paths, match.Path)
		}
		return Entry{}, newError(CodeAmbiguous, "find", "", fmt.Errorf("candidates %q", paths))
	}
}

// documentExtensions are the file types a name lookup considers: the
// documents and images the document pipeline reads. Other names, such as a
// bare domain ("example.org"), never reach the drive.
var documentExtensions = map[string]bool{
	".pdf": true, ".doc": true, ".docx": true, ".xls": true, ".xlsx": true, ".ppt": true, ".pptx": true,
	".txt": true, ".md": true, ".markdown": true, ".csv": true, ".tsv": true, ".json": true, ".rtf": true,
	".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".webp": true, ".bmp": true, ".tif": true, ".tiff": true, ".heic": true,
}

func normalizeToken(token string) string {
	token = strings.ToLower(norm.NFC.String(strings.TrimSpace(token)))
	token = strings.ReplaceAll(token, "\\", "/")
	return strings.Trim(token, "/ ")
}

// bestMatches returns the files whose matched path suffix is longest.
func bestMatches(token string, listing []Entry) []Entry {
	best := 0
	var matches []Entry
	for _, entry := range listing {
		score := matchScore(token, entry.Path)
		switch {
		case score == 0 || score < best:
		case score > best:
			best, matches = score, []Entry{entry}
		default:
			matches = append(matches, entry)
		}
	}
	return matches
}

// preferOutermost settles a tie between files of the same name when the
// owner points at the outermost one: the sentence says 根目录 (or "root")
// before the name, or names a folder that is not one of theirs
// ("NAS/会议纪要.docx"). Only files whose whole path was matched stay.
func preferOutermost(token string, matches []Entry) []Entry {
	if len(matches) < 2 {
		return matches
	}
	score := matchScore(token, matches[0].Path)
	rest := token[:len(token)-score]
	if !strings.HasSuffix(rest, "/") && !strings.Contains(rest, "根目录") && !strings.Contains(rest, "root") {
		return matches
	}
	var outermost []Entry
	for _, entry := range matches {
		if len(entry.Path) == score {
			outermost = append(outermost, entry)
		}
	}
	if len(outermost) == 0 {
		return matches
	}
	return outermost
}

// matchScore is the byte length of the longest suffix of rel, taken in whole
// segments from the filename up, that ends token; 0 when even the filename
// does not. A suffix glued to a preceding ASCII letter or digit does not
// count: "2023年报.pdf" does not name "年报.pdf".
func matchScore(token, rel string) int {
	segments := strings.Split(strings.ToLower(rel), "/")
	score := 0
	for count := 1; count <= len(segments); count++ {
		suffix := strings.Join(segments[len(segments)-count:], "/")
		if !strings.HasSuffix(token, suffix) {
			break
		}
		if rest := token[:len(token)-len(suffix)]; rest != "" && !strings.HasSuffix(rest, "/") {
			if last := rest[len(rest)-1]; last < 0x80 && (last >= '0' && last <= '9' || last >= 'a' && last <= 'z') {
				break
			}
		}
		score = len(suffix)
	}
	return score
}

// files returns every regular file on the drive, from a listing cached for
// listingTTL unless fresh is set. cached reports a cached answer.
func (d *Drive) files(ctx context.Context, fresh bool) ([]Entry, bool, error) {
	d.listMu.Lock()
	defer d.listMu.Unlock()
	if !fresh && d.listing != nil && d.now().Sub(d.listedAt) < listingTTL {
		return d.listing, true, nil
	}
	listing, err := d.walk(ctx)
	if err != nil {
		return nil, false, err
	}
	d.listing, d.listedAt = listing, d.now()
	return listing, false, nil
}

// walk lists the drive breadth-first within the walk bounds. Only a failure
// to list the root is an error; unreadable subfolders are skipped.
func (d *Drive) walk(ctx context.Context) ([]Entry, error) {
	ctx, cancel := context.WithTimeout(ctx, walkTimeout)
	defer cancel()
	type folder struct {
		path  string
		depth int
	}
	queue := []folder{{path: "", depth: 0}}
	files := []Entry{}
	seen := 0
	for len(queue) > 0 && seen < walkMaxEntries {
		current := queue[0]
		queue = queue[1:]
		children, err := d.client.List(ctx, current.path)
		if err != nil {
			if current.path == "" {
				return nil, err
			}
			if ctx.Err() != nil {
				break
			}
			continue
		}
		for _, child := range children {
			seen++
			if seen > walkMaxEntries {
				break
			}
			name := child.Name()
			if child.Dir {
				if !skippedFolder(name) && current.depth+1 < walkMaxDepth {
					queue = append(queue, folder{path: child.Path, depth: current.depth + 1})
				}
				continue
			}
			if !hiddenFile(name) {
				files = append(files, child)
			}
		}
	}
	return files, nil
}

// sidecar records which drive file a local copy mirrors.
type sidecar struct {
	RemotePath string    `json:"remote_path"`
	Version    string    `json:"version"`
	Size       int64     `json:"size"`
	SHA256     string    `json:"sha256"`
	SyncedAt   time.Time `json:"synced_at"`
}

func sidecarPath(root, localRel string) string {
	sum := sha256.Sum256([]byte(filepath.ToSlash(localRel)))
	return filepath.Join(root, filepath.FromSlash(sidecarDir), hex.EncodeToString(sum[:])+".json")
}

func readSidecar(root, localRel string) (sidecar, bool, error) {
	data, err := os.ReadFile(sidecarPath(root, localRel))
	if errors.Is(err, fs.ErrNotExist) {
		return sidecar{}, false, nil
	}
	if err != nil {
		return sidecar{}, false, err
	}
	var record sidecar
	if err := json.Unmarshal(data, &record); err != nil || record.RemotePath == "" {
		return sidecar{}, false, nil
	}
	return record, true, nil
}

func writeSidecar(root, localRel string, record sidecar) error {
	target := sidecarPath(root, localRel)
	if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
		return err
	}
	data, err := json.Marshal(record)
	if err != nil {
		return err
	}
	temporary, err := os.CreateTemp(filepath.Dir(target), ".sidecar-*")
	if err != nil {
		return err
	}
	if _, err := temporary.Write(data); err != nil {
		_ = temporary.Close()
		_ = os.Remove(temporary.Name())
		return err
	}
	if err := temporary.Close(); err != nil {
		_ = os.Remove(temporary.Name())
		return err
	}
	return os.Rename(temporary.Name(), target)
}

// Fetch copies the drive file entry into the workspace and returns its
// workspace-relative path, normally MirrorDir/entry.Path. An unchanged local
// copy is reused. A local file that mirrors another drive file, or is not a
// mirror at all, is never replaced; the copy then takes the next free
// version name in the same folder.
func (d *Drive) Fetch(ctx context.Context, workspaceRoot string, entry Entry) (string, error) {
	if entry.Dir {
		return "", newError(CodeInvalid, "fetch", entry.Path, errors.New("not a file"))
	}
	if entry.Size > d.client.MaxFileBytes() {
		return "", newError(CodeTooLarge, "fetch", entry.Path, nil)
	}
	root, err := canonicalRoot(workspaceRoot)
	if err != nil {
		return "", err
	}
	d.copyMu.Lock()
	defer d.copyMu.Unlock()
	localRel, err := localNameFor(root, entry.Path)
	if err != nil {
		return "", err
	}
	return localRel, d.copyInto(ctx, root, localRel, entry)
}

// localNameFor returns the local path that mirrors remote, or the first free
// version name when the natural one is taken by something else.
func localNameFor(root, remote string) (string, error) {
	natural := MirrorDir + "/" + remote
	dir, name := path.Split(natural)
	base, sequence := workspacefiles.VersionFamily(name)
	candidate := natural
	for attempt := 0; attempt < maxLocalNames; attempt++ {
		if attempt > 0 {
			candidate = dir + workspacefiles.VersionedName(base, sequence+attempt-1)
		}
		record, ok, err := readSidecar(root, candidate)
		if err != nil {
			return "", err
		}
		if ok && record.RemotePath == remote {
			return candidate, nil
		}
		if ok {
			continue
		}
		if _, err := os.Lstat(filepath.Join(root, filepath.FromSlash(candidate))); errors.Is(err, fs.ErrNotExist) {
			return candidate, nil
		} else if err != nil {
			return "", err
		}
	}
	return "", newError(CodeExists, "fetch", remote, errors.New("no free local name"))
}

func (d *Drive) copyInto(ctx context.Context, root, localRel string, entry Entry) error {
	local := filepath.Join(root, filepath.FromSlash(localRel))
	if record, ok, err := readSidecar(root, localRel); err != nil {
		return err
	} else if ok && record.RemotePath == entry.Path && record.Version == entry.Version() {
		if sum, err := fileSHA256(local); err == nil && sum == record.SHA256 {
			return nil
		}
	}
	dir := filepath.Dir(local)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if err := insideRoot(root, dir); err != nil {
		return err
	}
	temporary, err := os.CreateTemp(dir, ".sparkclaw-fetch-*")
	if err != nil {
		return err
	}
	keep := false
	defer func() {
		if !keep {
			_ = os.Remove(temporary.Name())
		}
	}()
	hash := sha256.New()
	received, err := d.client.Download(ctx, entry.Path, entry.Size, io.MultiWriter(temporary, hash))
	if closeErr := temporary.Close(); err == nil && closeErr != nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if info, err := os.Lstat(local); err == nil && !info.Mode().IsRegular() {
		return newError(CodeInvalid, "fetch", entry.Path, errors.New("local copy is not a regular file"))
	}
	if err := os.Chmod(temporary.Name(), 0o644); err != nil {
		return err
	}
	if err := os.Rename(temporary.Name(), local); err != nil {
		return err
	}
	keep = true
	version := entry.Version()
	if entry.ETag == "" && received.ETag != "" {
		version = received.Version()
	}
	return writeSidecar(root, localRel, sidecar{
		RemotePath: entry.Path, Version: version, Size: entry.Size,
		SHA256: hex.EncodeToString(hash.Sum(nil)), SyncedAt: d.now().UTC(),
	})
}

// Refresh brings a local copy up to date with its drive file. A path that
// is not a mirror, an unreachable drive and a removed drive file all leave
// the local copy as it is: it is the version already used in the
// conversation. Only local failures are returned.
func (d *Drive) Refresh(ctx context.Context, workspaceRoot, localRel string) error {
	if !IsMirrorPath(localRel) {
		return nil
	}
	root, err := canonicalRoot(workspaceRoot)
	if err != nil {
		return err
	}
	localRel = filepath.ToSlash(filepath.Clean(localRel))
	record, ok, err := readSidecar(root, localRel)
	if err != nil || !ok {
		return err
	}
	statCtx, cancel := context.WithTimeout(ctx, refreshStatTimeout)
	entry, err := d.client.Stat(statCtx, record.RemotePath)
	cancel()
	if err != nil || entry.Dir || entry.Version() == record.Version {
		return nil
	}
	d.copyMu.Lock()
	defer d.copyMu.Unlock()
	if err := d.copyInto(ctx, root, localRel, entry); err != nil && ErrorCode(err) == "" {
		return err
	}
	return nil
}

// SaveBack stores a workflow output under MirrorDir as a new drive file in
// the matching drive folder and returns its drive path. It never replaces a
// drive file: an occupied name moves on to the next version name. An output
// already saved (it has a sidecar) is not uploaded again.
func (d *Drive) SaveBack(ctx context.Context, workspaceRoot, localRel string) (string, error) {
	if !d.WriteBack() {
		return "", newError(CodeInvalid, "save", localRel, errors.New("write-back is off"))
	}
	localRel = filepath.ToSlash(filepath.Clean(localRel))
	if !IsMirrorPath(localRel) {
		return "", newError(CodeInvalid, "save", localRel, errors.New("output is outside the drive mirror"))
	}
	root, err := canonicalRoot(workspaceRoot)
	if err != nil {
		return "", err
	}
	d.copyMu.Lock()
	defer d.copyMu.Unlock()
	if record, ok, err := readSidecar(root, localRel); err != nil {
		return "", err
	} else if ok {
		return record.RemotePath, nil
	}
	target, err := CleanPath(strings.TrimPrefix(localRel, MirrorDir+"/"))
	if err != nil {
		return "", newError(CodeInvalid, "save", localRel, err)
	}
	local := filepath.Join(root, filepath.FromSlash(localRel))
	if err := insideRoot(root, local); err != nil {
		return "", err
	}
	file, err := os.Open(local)
	if err != nil {
		return "", err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", newError(CodeInvalid, "save", localRel, errors.New("output is not a regular file"))
	}
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return "", err
	}
	sum := hex.EncodeToString(hash.Sum(nil))
	dir, name := path.Split(target)
	base, sequence := workspacefiles.VersionFamily(name)
	candidate := target
	for attempt := 0; attempt < maxSaveAttempts; attempt++ {
		if attempt > 0 {
			candidate = dir + workspacefiles.VersionedName(base, sequence+attempt-1)
		}
		entry, err := d.client.Create(ctx, candidate, file, info.Size())
		if ErrorCode(err) == CodeExists {
			continue
		}
		if err != nil {
			return "", err
		}
		d.forgetListing()
		return candidate, writeSidecar(root, localRel, sidecar{
			RemotePath: candidate, Version: entry.Version(), Size: info.Size(), SHA256: sum, SyncedAt: d.now().UTC(),
		})
	}
	return "", newError(CodeExists, "save", target, errors.New("no free drive name"))
}

func (d *Drive) forgetListing() {
	d.listMu.Lock()
	d.listing = nil
	d.listMu.Unlock()
}

func canonicalRoot(workspaceRoot string) (string, error) {
	root, err := filepath.Abs(workspaceRoot)
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(root)
}

// insideRoot rejects a path that resolves outside root through a symlink.
func insideRoot(root, target string) error {
	resolved, err := filepath.EvalSymlinks(target)
	if err != nil {
		return err
	}
	if resolved != root && !strings.HasPrefix(resolved, root+string(os.PathSeparator)) {
		return errors.New("drive mirror path leaves the workspace")
	}
	return nil
}

func fileSHA256(name string) (string, error) {
	file, err := os.Open(name)
	if err != nil {
		return "", err
	}
	defer file.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}
