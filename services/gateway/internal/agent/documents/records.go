package documents

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"mime"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/document"
)

func EnrichDocumentRecordFromWorkspace(record app.DocumentRecord, workspaceRoot string) app.DocumentRecord {
	fullPath, ok := governedDocumentFullPath(workspaceRoot, record.GovernedPath)
	if !ok {
		return record
	}
	info, err := os.Stat(fullPath)
	if err != nil || !info.Mode().IsRegular() {
		return record
	}
	record.SizeBytes = info.Size()
	if detected, err := document.DetectFormat(fullPath); err == nil {
		record.Format = detected
	}
	if record.ContentType == "" {
		record.ContentType = strings.TrimSpace(mime.TypeByExtension(strings.ToLower(filepath.Ext(fullPath))))
	}
	file, err := os.Open(fullPath)
	if err != nil {
		return record
	}
	defer file.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err == nil {
		record.SHA256 = hex.EncodeToString(hash.Sum(nil))
	}
	return record
}

func governedDocumentFullPath(workspaceRoot, governedPath string) (string, bool) {
	root, err := filepath.Abs(strings.TrimSpace(workspaceRoot))
	if err != nil || root == "" {
		return "", false
	}
	path := filepath.Clean(filepath.FromSlash(strings.TrimSpace(governedPath)))
	if path == "." || path == "" || filepath.IsAbs(path) {
		return "", false
	}
	fullPath, err := filepath.Abs(filepath.Join(root, path))
	if err != nil || fullPath == root || !strings.HasPrefix(fullPath, root+string(os.PathSeparator)) {
		return "", false
	}
	return fullPath, true
}

func DocumentFormatFromMetadata(name, contentType string) string {
	return document.InferFormatFromMetadata(name, contentType)
}

func DocumentOutputPaths(call app.ToolCall, workspaceRoot string) []string {
	output, _ := anyMap(call.Result)
	candidates := make([]string, 0)
	for _, raw := range anySlice(output["outputs"]) {
		if item, ok := anyMap(raw); ok {
			candidates = append(candidates, firstNonEmptyString(
				strings.TrimSpace(stringValue(item["output_path"])),
				strings.TrimSpace(stringValue(item["path"])),
				strings.TrimSpace(stringValue(item["rel_path"])),
			))
			continue
		}
		candidates = append(candidates, strings.TrimSpace(stringValue(raw)))
	}
	candidates = append(candidates,
		strings.TrimSpace(stringValue(output["output_path"])),
		strings.TrimSpace(stringValue(call.Arguments["output_path"])),
	)
	seen := map[string]bool{}
	paths := make([]string, 0, len(candidates))
	for _, candidate := range candidates {
		path := normalizeDocumentOutputPath(workspaceRoot, candidate)
		if path == "" || seen[path] {
			continue
		}
		seen[path] = true
		paths = append(paths, path)
	}
	return paths
}

func ToolCallProducesDocumentOutput(call app.ToolCall, workspaceRoot string) bool {
	return len(DocumentOutputPaths(call, workspaceRoot)) > 0 && call.Capability != app.ToolCapabilityDocumentRead
}

func ToolResultDocumentPath(result any) string {
	output, _ := anyMap(result)
	return firstNonEmptyString(
		strings.TrimSpace(stringValue(output["rel_path"])),
		strings.TrimSpace(stringValue(output["path"])),
	)
}

func CompletedToolCallTime(call app.ToolCall) time.Time {
	if call.CompletedAt != nil {
		return *call.CompletedAt
	}
	return call.StartedAt
}

func NormalizeGovernedDocumentPath(value string) string {
	value = strings.TrimSpace(value)
	if value == "" || value == "<nil>" {
		return ""
	}
	cleaned := filepath.Clean(filepath.FromSlash(value))
	if cleaned == "." {
		return ""
	}
	return filepath.ToSlash(cleaned)
}

func normalizeDocumentOutputPath(workspaceRoot, value string) string {
	path := NormalizeGovernedDocumentPath(value)
	if path == "" || !filepath.IsAbs(filepath.FromSlash(path)) {
		return path
	}
	workspaceRoot = strings.TrimSpace(workspaceRoot)
	if workspaceRoot == "" {
		return ""
	}
	root, err := filepath.Abs(workspaceRoot)
	if err != nil {
		return ""
	}
	absolute, err := filepath.Abs(filepath.FromSlash(path))
	if err != nil {
		return ""
	}
	relative, err := filepath.Rel(root, absolute)
	if err != nil || relative == "." || relative == ".." || strings.HasPrefix(relative, ".."+string(os.PathSeparator)) {
		return ""
	}
	return NormalizeGovernedDocumentPath(relative)
}
