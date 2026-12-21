// Package nasdrive reaches the owner's NAS file drive over WebDAV: it finds
// files by name, copies them into the workspace for the document pipeline,
// and saves workflow outputs back as new files. See docs/nas-drive-design.md.
package nasdrive

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"
)

// Error codes of drive operations.
const (
	CodeAuthFailed  = "auth_failed"
	CodeNotFound    = "not_found"
	CodeExists      = "exists"
	CodeTooLarge    = "too_large"
	CodeUnavailable = "unavailable"
	CodeInvalid     = "invalid"
	CodeAmbiguous   = "ambiguous"
)

// Error is a classified drive failure. Its message never contains file
// content or credentials.
type Error struct {
	Code  string
	Op    string
	Path  string
	cause error
}

func (e *Error) Error() string {
	message := "nas " + e.Op + " " + e.Code
	if e.Path != "" {
		message += " " + strconv.Quote(e.Path)
	}
	if e.cause != nil {
		message += ": " + e.cause.Error()
	}
	return message
}

func (e *Error) Unwrap() error { return e.cause }

// ErrorCode returns the code of a drive error, or "" for other errors.
func ErrorCode(err error) string {
	var driveErr *Error
	if errors.As(err, &driveErr) {
		return driveErr.Code
	}
	return ""
}

func newError(code, op, rel string, cause error) error {
	return &Error{Code: code, Op: op, Path: rel, cause: cause}
}

// Entry is one file or folder on the drive. Path is relative to the drive
// root, slash-separated, NFC-normalized and without a leading slash; the root
// itself has Path "".
type Entry struct {
	Path        string
	Dir         bool
	Size        int64
	ModTime     time.Time
	ETag        string
	ContentType string
}

// Name is the last path segment.
func (e Entry) Name() string { return path.Base("/" + e.Path) }

// Version identifies the file content: the ETag when the server sends one,
// otherwise the modification time and size.
func (e Entry) Version() string {
	if e.ETag != "" {
		return "etag:" + e.ETag
	}
	return fmt.Sprintf("mtime:%d:size:%d", e.ModTime.UTC().Unix(), e.Size)
}

// ClientConfig configures one WebDAV endpoint.
type ClientConfig struct {
	// URL is the WebDAV address of the drive root, usually a shared folder.
	URL      string
	Username string
	Password string
	// RequestTimeout bounds metadata requests; downloads and uploads scale
	// with the transferred size. Zero means 30 seconds.
	RequestTimeout time.Duration
	// MaxFileBytes bounds downloads and uploads. Zero means 256 MiB.
	MaxFileBytes int64
}

const (
	defaultRequestTimeout = 30 * time.Second
	defaultMaxFileBytes   = 256 << 20
	// minTransferRate is the slowest accepted transfer rate when scaling
	// the timeout of a download or upload.
	minTransferRate = 1 << 20
	maxPropfindBody = 32 << 20
)

// Client is a minimal WebDAV client bound to one drive root.
type Client struct {
	base     *url.URL
	username string
	password string
	timeout  time.Duration
	maxBytes int64
	http     *http.Client
}

// NewClient validates cfg. Plain HTTP is accepted only for loopback hosts
// and host.docker.internal (an SSH tunnel endpoint); other hosts need HTTPS.
func NewClient(cfg ClientConfig, httpClient *http.Client) (*Client, error) {
	base, err := url.Parse(strings.TrimSpace(cfg.URL))
	if err != nil || base.Host == "" || (base.Scheme != "http" && base.Scheme != "https") {
		return nil, errors.New("nas webdav url must be an absolute http or https url")
	}
	if base.User != nil || base.RawQuery != "" || base.Fragment != "" {
		return nil, errors.New("nas webdav url must not carry credentials, a query or a fragment")
	}
	if base.Scheme == "http" && !plainHTTPAllowed(base.Hostname()) {
		return nil, errors.New("nas webdav url must use https unless it is a loopback or host.docker.internal address")
	}
	if strings.TrimSpace(cfg.Username) == "" || cfg.Password == "" {
		return nil, errors.New("nas webdav username and password are required")
	}
	base.Path = strings.TrimRight(base.Path, "/") + "/"
	base.RawPath = ""
	if httpClient == nil {
		httpClient = &http.Client{}
	}
	client := *httpClient
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	timeout := cfg.RequestTimeout
	if timeout <= 0 {
		timeout = defaultRequestTimeout
	}
	maxBytes := cfg.MaxFileBytes
	if maxBytes <= 0 {
		maxBytes = defaultMaxFileBytes
	}
	return &Client{base: base, username: cfg.Username, password: cfg.Password, timeout: timeout, maxBytes: maxBytes, http: &client}, nil
}

func plainHTTPAllowed(host string) bool {
	if strings.EqualFold(host, "localhost") || strings.EqualFold(host, "host.docker.internal") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// MaxFileBytes is the per-file transfer limit.
func (c *Client) MaxFileBytes() int64 { return c.maxBytes }

func (c *Client) resourceURL(rel string, dir bool) string {
	u := *c.base
	if rel != "" {
		segments := strings.Split(rel, "/")
		encoded := make([]string, len(segments))
		for i, segment := range segments {
			encoded[i] = url.PathEscape(segment)
		}
		u.RawPath = c.base.EscapedPath() + strings.Join(encoded, "/")
		u.Path = c.base.Path + rel
		if dir {
			u.RawPath += "/"
			u.Path += "/"
		}
	}
	return u.String()
}

func (c *Client) do(ctx context.Context, method, rel string, dir bool, body io.Reader, length int64, header http.Header, timeout time.Duration) (*http.Response, context.CancelFunc, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	request, err := http.NewRequestWithContext(ctx, method, c.resourceURL(rel, dir), body)
	if err != nil {
		cancel()
		return nil, nil, newError(CodeInvalid, strings.ToLower(method), rel, err)
	}
	if length >= 0 {
		request.ContentLength = length
	}
	for key, values := range header {
		request.Header[key] = values
	}
	request.SetBasicAuth(c.username, c.password)
	response, err := c.http.Do(request)
	if err != nil {
		cancel()
		return nil, nil, newError(CodeUnavailable, strings.ToLower(method), rel, err)
	}
	return response, cancel, nil
}

func statusError(op, rel string, status int) error {
	cause := fmt.Errorf("http status %d", status)
	switch {
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return newError(CodeAuthFailed, op, rel, cause)
	case status == http.StatusNotFound || status == http.StatusGone:
		return newError(CodeNotFound, op, rel, cause)
	case status == http.StatusPreconditionFailed:
		return newError(CodeExists, op, rel, cause)
	case status == http.StatusRequestEntityTooLarge || status == http.StatusInsufficientStorage:
		return newError(CodeTooLarge, op, rel, cause)
	case status >= 500 || status == http.StatusRequestTimeout || status == http.StatusTooManyRequests || status == http.StatusLocked:
		return newError(CodeUnavailable, op, rel, cause)
	default:
		return newError(CodeInvalid, op, rel, cause)
	}
}

const propfindBody = `<?xml version="1.0" encoding="utf-8"?>
<d:propfind xmlns:d="DAV:"><d:prop><d:resourcetype/><d:getcontentlength/><d:getlastmodified/><d:getetag/><d:getcontenttype/></d:prop></d:propfind>`

type multistatus struct {
	Responses []davResponse `xml:"DAV: response"`
}

type davResponse struct {
	Href      string        `xml:"DAV: href"`
	Propstats []davPropstat `xml:"DAV: propstat"`
}

type davPropstat struct {
	Status string  `xml:"DAV: status"`
	Prop   davProp `xml:"DAV: prop"`
}

type davProp struct {
	ResourceType struct {
		Collection *struct{} `xml:"DAV: collection"`
	} `xml:"DAV: resourcetype"`
	ContentLength string `xml:"DAV: getcontentlength"`
	LastModified  string `xml:"DAV: getlastmodified"`
	ETag          string `xml:"DAV: getetag"`
	ContentType   string `xml:"DAV: getcontenttype"`
}

func (c *Client) propfind(ctx context.Context, rel string, depth string) ([]Entry, error) {
	header := http.Header{"Depth": {depth}, "Content-Type": {"application/xml; charset=utf-8"}}
	response, cancel, err := c.do(ctx, "PROPFIND", rel, depth == "1", strings.NewReader(propfindBody), int64(len(propfindBody)), header, c.timeout)
	if err != nil {
		return nil, err
	}
	defer cancel()
	defer response.Body.Close()
	if response.StatusCode != http.StatusMultiStatus {
		return nil, statusError("propfind", rel, response.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, maxPropfindBody+1))
	if err != nil {
		return nil, newError(CodeUnavailable, "propfind", rel, err)
	}
	if len(data) > maxPropfindBody {
		return nil, newError(CodeTooLarge, "propfind", rel, errors.New("listing is too large"))
	}
	var status multistatus
	if err := xml.NewDecoder(bytes.NewReader(data)).Decode(&status); err != nil {
		return nil, newError(CodeInvalid, "propfind", rel, err)
	}
	entries := make([]Entry, 0, len(status.Responses))
	for _, item := range status.Responses {
		entry, ok := c.entryFromResponse(item)
		if ok {
			entries = append(entries, entry)
		}
	}
	return entries, nil
}

func (c *Client) entryFromResponse(item davResponse) (Entry, bool) {
	href, err := url.Parse(strings.TrimSpace(item.Href))
	if err != nil {
		return Entry{}, false
	}
	hrefPath := href.Path
	if hrefPath == "" {
		return Entry{}, false
	}
	basePath := c.base.Path
	if !strings.HasPrefix(hrefPath+"/", basePath) {
		return Entry{}, false
	}
	rel := strings.Trim(strings.TrimPrefix(hrefPath, strings.TrimSuffix(basePath, "/")), "/")
	if rel != "" {
		clean, err := CleanPath(rel)
		if err != nil {
			return Entry{}, false
		}
		rel = clean
	}
	for _, propstat := range item.Propstats {
		if !strings.Contains(propstat.Status, " 200") {
			continue
		}
		prop := propstat.Prop
		entry := Entry{Path: rel, Dir: prop.ResourceType.Collection != nil, ETag: strings.TrimSpace(prop.ETag), ContentType: strings.TrimSpace(prop.ContentType)}
		if size, err := strconv.ParseInt(strings.TrimSpace(prop.ContentLength), 10, 64); err == nil && size >= 0 {
			entry.Size = size
		}
		if modified, err := http.ParseTime(strings.TrimSpace(prop.LastModified)); err == nil {
			entry.ModTime = modified.UTC()
		}
		return entry, true
	}
	return Entry{}, false
}

// Stat returns the entry at rel.
func (c *Client) Stat(ctx context.Context, rel string) (Entry, error) {
	rel, err := CleanPath(rel)
	if err != nil {
		return Entry{}, newError(CodeInvalid, "stat", rel, err)
	}
	entries, err := c.propfind(ctx, rel, "0")
	if err != nil {
		return Entry{}, err
	}
	for _, entry := range entries {
		if entry.Path == rel {
			return entry, nil
		}
	}
	return Entry{}, newError(CodeInvalid, "stat", rel, errors.New("server did not describe the requested resource"))
}

// List returns the direct children of the folder rel ("" is the root).
func (c *Client) List(ctx context.Context, rel string) ([]Entry, error) {
	if rel != "" {
		clean, err := CleanPath(rel)
		if err != nil {
			return nil, newError(CodeInvalid, "list", rel, err)
		}
		rel = clean
	}
	entries, err := c.propfind(ctx, rel, "1")
	if err != nil {
		return nil, err
	}
	children := make([]Entry, 0, len(entries))
	prefix := rel
	if prefix != "" {
		prefix += "/"
	}
	for _, entry := range entries {
		if entry.Path == rel || !strings.HasPrefix(entry.Path, prefix) || strings.Contains(strings.TrimPrefix(entry.Path, prefix), "/") {
			continue
		}
		children = append(children, entry)
	}
	return children, nil
}

func (c *Client) transferTimeout(size int64) time.Duration {
	return c.timeout + time.Duration(size/minTransferRate)*time.Second
}

// Download writes the file at rel to w and returns the entry the server
// described in its response headers. It fails with too_large past the
// client limit, and with invalid when the body length differs from
// expectedSize (when expectedSize >= 0).
func (c *Client) Download(ctx context.Context, rel string, expectedSize int64, w io.Writer) (Entry, error) {
	rel, err := CleanPath(rel)
	if err != nil {
		return Entry{}, newError(CodeInvalid, "download", rel, err)
	}
	if expectedSize > c.maxBytes {
		return Entry{}, newError(CodeTooLarge, "download", rel, nil)
	}
	response, cancel, err := c.do(ctx, http.MethodGet, rel, false, nil, -1, nil, c.transferTimeout(max(expectedSize, 0)))
	if err != nil {
		return Entry{}, err
	}
	defer cancel()
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return Entry{}, statusError("download", rel, response.StatusCode)
	}
	if response.ContentLength > c.maxBytes {
		return Entry{}, newError(CodeTooLarge, "download", rel, nil)
	}
	written, err := io.Copy(w, io.LimitReader(response.Body, c.maxBytes+1))
	if err != nil {
		return Entry{}, newError(CodeUnavailable, "download", rel, err)
	}
	if written > c.maxBytes {
		return Entry{}, newError(CodeTooLarge, "download", rel, nil)
	}
	if expectedSize >= 0 && written != expectedSize {
		return Entry{}, newError(CodeInvalid, "download", rel, fmt.Errorf("received %d bytes, expected %d", written, expectedSize))
	}
	entry := Entry{Path: rel, Size: written, ETag: strings.TrimSpace(response.Header.Get("ETag")), ContentType: response.Header.Get("Content-Type")}
	if modified, err := http.ParseTime(response.Header.Get("Last-Modified")); err == nil {
		entry.ModTime = modified.UTC()
	}
	return entry, nil
}

// Create stores body as a new file at rel and never replaces an existing
// file: it uploads to a hidden temporary name in the same folder and moves
// it to rel with Overwrite: F. An occupied rel fails with exists. When the
// move outcome is unknown, Create checks rel: a file of the uploaded size
// counts as created.
func (c *Client) Create(ctx context.Context, rel string, body io.ReadSeeker, size int64) (Entry, error) {
	rel, err := CleanPath(rel)
	if err != nil {
		return Entry{}, newError(CodeInvalid, "create", rel, err)
	}
	if size > c.maxBytes {
		return Entry{}, newError(CodeTooLarge, "create", rel, nil)
	}
	if _, err := c.Stat(ctx, rel); err == nil {
		return Entry{}, newError(CodeExists, "create", rel, nil)
	} else if ErrorCode(err) != CodeNotFound {
		return Entry{}, err
	}
	temporary, err := temporaryUploadPath(rel)
	if err != nil {
		return Entry{}, newError(CodeInvalid, "create", rel, err)
	}
	if err := c.put(ctx, temporary, body, size); err != nil {
		c.cleanup(temporary)
		return Entry{}, err
	}
	moveErr := c.move(ctx, temporary, rel)
	if moveErr == nil {
		return c.Stat(ctx, rel)
	}
	if code := ErrorCode(moveErr); code == CodeExists || code == CodeAuthFailed || code == CodeInvalid {
		c.cleanup(temporary)
		return Entry{}, moveErr
	}
	// Unknown outcome: the server may have moved the file.
	entry, statErr := c.Stat(ctx, rel)
	if statErr == nil && !entry.Dir && entry.Size == size {
		if _, tempErr := c.Stat(ctx, temporary); tempErr == nil {
			c.cleanup(temporary)
		}
		return entry, nil
	}
	c.cleanup(temporary)
	return Entry{}, moveErr
}

func temporaryUploadPath(rel string) (string, error) {
	var random [8]byte
	if _, err := rand.Read(random[:]); err != nil {
		return "", err
	}
	name := ".sparkclaw-upload-" + hex.EncodeToString(random[:]) + ".part"
	if dir := path.Dir(rel); dir != "." {
		return dir + "/" + name, nil
	}
	return name, nil
}

func (c *Client) put(ctx context.Context, rel string, body io.ReadSeeker, size int64) error {
	if _, err := body.Seek(0, io.SeekStart); err != nil {
		return newError(CodeInvalid, "put", rel, err)
	}
	header := http.Header{"Content-Type": {"application/octet-stream"}, "If-None-Match": {"*"}}
	response, cancel, err := c.do(ctx, http.MethodPut, rel, false, io.NopCloser(io.LimitReader(body, size)), size, header, c.transferTimeout(size))
	if err != nil {
		return err
	}
	defer cancel()
	defer response.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 64<<10))
	if response.StatusCode != http.StatusCreated && response.StatusCode != http.StatusNoContent && response.StatusCode != http.StatusOK {
		return statusError("put", rel, response.StatusCode)
	}
	return nil
}

func (c *Client) move(ctx context.Context, from, to string) error {
	header := http.Header{"Destination": {c.resourceURL(to, false)}, "Overwrite": {"F"}}
	response, cancel, err := c.do(ctx, "MOVE", from, false, nil, -1, header, c.timeout)
	if err != nil {
		return err
	}
	defer cancel()
	defer response.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 64<<10))
	if response.StatusCode != http.StatusCreated && response.StatusCode != http.StatusNoContent {
		return statusError("move", to, response.StatusCode)
	}
	return nil
}

// cleanup deletes one of our temporary uploads, best effort.
func (c *Client) cleanup(rel string) {
	if !strings.HasPrefix(path.Base(rel), ".sparkclaw-upload-") {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), c.timeout)
	defer cancel()
	response, cancelRequest, err := c.do(ctx, http.MethodDelete, rel, false, nil, -1, nil, c.timeout)
	if err != nil {
		return
	}
	defer cancelRequest()
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 64<<10))
	_ = response.Body.Close()
}
