package emailautomation

import (
	"crypto/subtle"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

// AttachmentServer exposes staged send attachments to the page on a loopback
// listener (contract §7). Each URL carries a single-use token bound to its
// operation and index, and expires with the operation.
type AttachmentServer struct {
	// socket, when set, is the Unix socket to listen on; baseURL is then the
	// loopback origin a host forwarder publishes it at.
	socket  string
	baseURL string

	mu       sync.Mutex
	listener net.Listener
	server   *http.Server
	grants   map[string]*attachmentGrant
	now      func() time.Time
}

type attachmentGrant struct {
	operationID string
	index       int
	token       string
	root        string
	path        string
	size        int64
	expires     time.Time
	used        bool
}

type attachmentRef struct {
	Name      string `json:"name"`
	SizeBytes int64  `json:"size_bytes"`
	SHA256    string `json:"sha256"`
	URL       string `json:"url"`
}

func NewAttachmentServer() *AttachmentServer {
	return &AttachmentServer{grants: map[string]*attachmentGrant{}, now: time.Now}
}

// NewSocketAttachmentServer listens on a Unix socket published at baseURL.
func NewSocketAttachmentServer(socket, baseURL string) *AttachmentServer {
	server := NewAttachmentServer()
	server.socket, server.baseURL = socket, strings.TrimRight(baseURL, "/")
	return server
}

func (s *AttachmentServer) start() error {
	if s.listener != nil {
		return nil
	}
	var listener net.Listener
	var err error
	if s.socket != "" {
		_ = os.Remove(s.socket)
		listener, err = net.Listen("unix", s.socket)
		if err == nil {
			err = os.Chmod(s.socket, 0o600)
		}
	} else {
		listener, err = net.Listen("tcp", "127.0.0.1:0")
	}
	if err != nil {
		return err
	}
	s.listener = listener
	s.server = &http.Server{Handler: http.HandlerFunc(s.serve), ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = s.server.Serve(listener) }()
	return nil
}

// Close stops the listener; outstanding grants become unusable.
func (s *AttachmentServer) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.grants = map[string]*attachmentGrant{}
	if s.server == nil {
		return nil
	}
	err := s.server.Close()
	s.server, s.listener = nil, nil
	return err
}

// Grant publishes attachments for one operation and returns their contract
// references and a revoke function that the caller defers. Compose stages each
// file under the workspace root and records a path relative to it (contract:
// .sparkclaw-mail-send-<hex>/<index>/<name>), so root is where those paths are
// opened; an empty root accepts only absolute paths.
func (s *AttachmentServer) Grant(operationID, root string, attachments []app.EmailSendAttachment, ttl time.Duration) ([]attachmentRef, func(), error) {
	if len(attachments) == 0 {
		return nil, func() {}, nil
	}
	if s == nil || !invocationIDPattern.MatchString(operationID) {
		return nil, func() {}, errors.New("attachment endpoint is unavailable")
	}
	for _, attachment := range attachments {
		if (root == "") != filepath.IsAbs(attachment.StagedPath) || root != "" && !filepath.IsLocal(attachment.StagedPath) {
			return nil, func() {}, errors.New("attachment staging path is invalid")
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.start(); err != nil {
		return nil, func() {}, err
	}
	base := s.baseURL
	if base == "" {
		base = fmt.Sprintf("http://127.0.0.1:%d", s.listener.Addr().(*net.TCPAddr).Port)
	}
	refs := make([]attachmentRef, 0, len(attachments))
	keys := make([]string, 0, len(attachments))
	for index, attachment := range attachments {
		grant := &attachmentGrant{operationID: operationID, index: index, token: randomHex(32), root: root, path: attachment.StagedPath, size: attachment.SizeBytes, expires: s.now().Add(ttl)}
		key := operationID + "/" + strconv.Itoa(index)
		s.grants[key] = grant
		keys = append(keys, key)
		refs = append(refs, attachmentRef{Name: attachment.Name, SizeBytes: attachment.SizeBytes, SHA256: attachment.SHA256,
			URL: fmt.Sprintf("%s/mail-attachments/%s/%d?token=%s", base, operationID, index, grant.token)})
	}
	revoke := func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		for _, key := range keys {
			delete(s.grants, key)
		}
	}
	return refs, revoke, nil
}

func (s *AttachmentServer) take(operationID string, index int, token string) (*attachmentGrant, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	grant := s.grants[operationID+"/"+strconv.Itoa(index)]
	if grant == nil || grant.used || s.now().After(grant.expires) || subtle.ConstantTimeCompare([]byte(grant.token), []byte(token)) != 1 {
		return nil, false
	}
	grant.used = true
	return grant, true
}

func (s *AttachmentServer) serve(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/mail-attachments/"), "/")
	if !strings.HasPrefix(r.URL.Path, "/mail-attachments/") || len(parts) != 2 {
		http.NotFound(w, r)
		return
	}
	index, err := strconv.Atoi(parts[1])
	if err != nil || index < 0 || index >= app.EmailSendMaxAttachments {
		http.NotFound(w, r)
		return
	}
	grant, ok := s.take(parts[0], index, r.URL.Query().Get("token"))
	if !ok {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	file, err := grant.open()
	if err != nil {
		http.Error(w, "unavailable", http.StatusGone)
		return
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() != grant.size {
		http.Error(w, "changed", http.StatusConflict)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", strconv.FormatInt(info.Size(), 10))
	w.Header().Set("Cache-Control", "no-store")
	_, _ = io.Copy(w, file)
}

// open reads a staged file without leaving the workspace root.
func (g *attachmentGrant) open() (*os.File, error) {
	if g.root == "" {
		return os.Open(g.path)
	}
	root, err := os.OpenRoot(g.root)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return root.Open(g.path)
}
