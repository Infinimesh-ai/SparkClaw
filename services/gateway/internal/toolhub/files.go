package toolhub

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/workspacefiles"
)

var ErrConversationFileUnavailable = errors.New("conversation file unavailable")

func (h *ToolHub) confirmWorkspaceDataAccess(_ context.Context, args map[string]any) (Result, error) {
	return Result{Output: map[string]any{
		"status": "approval_contract_confirmed", "request_digest": strings.TrimSpace(fmt.Sprint(args["request_digest"])),
	}}, nil
}

func (h *ToolHub) filesSearch(ctx context.Context, args map[string]any) (Result, error) {
	query := strings.TrimSpace(stringArg(args, "query", ""))
	if query == "" {
		return Result{}, errors.New("query cannot be empty")
	}
	root, err := h.resolveRoot(stringArg(args, "root", ""))
	if err != nil {
		return Result{}, err
	}
	maxResults := intArg(args, "max_results", 20)
	if maxResults <= 0 || maxResults > 100 {
		maxResults = 20
	}
	search, err := workspacefiles.Search(ctx, root, workspacefiles.SearchRequest{
		Mode: workspacefiles.MatchFuzzy, Term: query, MaxResults: maxResults,
		MaxEntries: 20000, MaxDepth: 32, Timeout: 3 * time.Second,
	})
	if err != nil {
		return Result{}, err
	}
	return Result{Output: map[string]any{
		"query": query, "results": search.Matches, "count": len(search.Matches), "complete": search.Complete, "truncated": search.Truncated,
	}}, nil
}

func (h *ToolHub) filesWriteDraft(ctx context.Context, args map[string]any) (Result, error) {
	content := stringArg(args, "content", "")
	if content == "" {
		return Result{}, errors.New("content cannot be empty")
	}
	pathArg := stringArg(args, "path", "")
	if pathArg == "" {
		pathArg = filepath.Join(".sparkclaw", "drafts", "draft-"+strconv.FormatInt(time.Now().Unix(), 10)+".md")
	}
	path, err := h.resolveDraftPath(pathArg)
	if err != nil {
		return Result{}, err
	}
	select {
	case <-ctx.Done():
		return Result{}, ctx.Err()
	default:
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return Result{}, err
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		return Result{}, err
	}
	return Result{Output: map[string]any{"path": path, "bytes": len(content), "status": "draft_written"}}, nil
}

func (h *ToolHub) resolveRoot(root string) (string, error) {
	if root == "" {
		root = h.cfg.Workspaces.DefaultRoot
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	if !h.allowed(abs) {
		return "", fmt.Errorf("path %s is outside workspace allowlist", abs)
	}
	return abs, nil
}

func (h *ToolHub) resolvePath(path string) (string, error) {
	abs, err := h.resolveWorkspacePath(path)
	if err != nil {
		return "", err
	}
	if h.isConversationFilePath(abs) {
		return "", errors.New("conversation files are read-only")
	}
	return abs, nil
}

func (h *ToolHub) resolveWorkspacePath(path string) (string, error) {
	if strings.TrimSpace(path) == "" {
		return "", errors.New("path is required")
	}
	path = h.normalizePossiblyMissingRootSlash(path)
	if !filepath.IsAbs(path) {
		path = filepath.Join(h.cfg.Workspaces.DefaultRoot, path)
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	if !h.allowed(abs) {
		return "", fmt.Errorf("path %s is outside workspace allowlist", abs)
	}
	return abs, nil
}

func (h *ToolHub) isConversationFilePath(abs string) bool {
	if h.resources == nil || h.resources.MaterializeConversationFile == nil {
		return false
	}
	root := filepath.Join(h.cfg.Workspaces.DefaultRoot, "conversation-files")
	return abs == root || strings.HasPrefix(abs, root+string(os.PathSeparator))
}

// MaterializeRead is also used by route preflight before it sniffs file bytes.
func (h *ToolHub) MaterializeRead(ctx context.Context, path string) error {
	if h.resources == nil || h.resources.MaterializeConversationFile == nil {
		return nil
	}
	abs, err := h.resolveWorkspacePath(path)
	if err != nil {
		return err
	}
	if h.isConversationFilePath(abs) {
		if err := h.resources.MaterializeConversationFile(ctx, abs); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return ErrConversationFileUnavailable
		}
	}
	return nil
}

func (h *ToolHub) resolveReadPath(ctx context.Context, path string) (string, error) {
	abs, err := h.resolveWorkspacePath(path)
	if err != nil {
		return "", err
	}
	if isSparkClawStatePath(abs) {
		return "", errors.New("path cannot read SparkClaw control files")
	}
	if err = h.MaterializeRead(ctx, abs); err != nil {
		return "", err
	}
	return abs, nil
}

func (h *ToolHub) normalizePossiblyMissingRootSlash(path string) string {
	clean := filepath.Clean(strings.TrimSpace(path))
	if filepath.IsAbs(clean) {
		return path
	}
	candidate := string(os.PathSeparator) + clean
	abs, err := filepath.Abs(candidate)
	if err != nil || !h.allowed(abs) {
		return path
	}
	return candidate
}

func (h *ToolHub) resolveDraftPath(path string) (string, error) {
	if filepath.IsAbs(path) {
		return h.resolvePath(path)
	}
	clean := filepath.Clean(path)
	if strings.HasPrefix(clean, "..") {
		return "", errors.New("draft path cannot escape workspace")
	}
	return h.resolvePath(clean)
}

func (h *ToolHub) allowed(abs string) bool {
	for _, root := range h.cfg.Workspaces.Allowlist {
		cleanRoot, err := filepath.Abs(root)
		if err != nil {
			continue
		}
		if abs == cleanRoot || strings.HasPrefix(abs, cleanRoot+string(os.PathSeparator)) {
			return true
		}
	}
	return false
}

// ResolveOutputPath resolves a new output path that cannot escape the
// workspace or target SparkClaw control files (documents.Host).
func (h *ToolHub) ResolveOutputPath(path string) (string, error) {
	if strings.TrimSpace(path) == "" {
		return "", errors.New("output_path is required")
	}
	clean := filepath.Clean(path)
	if !filepath.IsAbs(clean) && strings.HasPrefix(clean, "..") {
		return "", errors.New("output_path cannot escape workspace")
	}
	abs, err := h.resolvePath(clean)
	if err != nil {
		return "", err
	}
	if isSparkClawStatePath(abs) {
		return "", errors.New("output_path cannot target SparkClaw control files")
	}
	return abs, nil
}

// isSparkClawStatePath reports whether abs is inside a .sparkclaw/state
// control directory, such as the document index.
func isSparkClawStatePath(abs string) bool {
	separator := string(os.PathSeparator)
	return strings.Contains(abs+separator, separator+".sparkclaw"+separator+"state"+separator)
}
