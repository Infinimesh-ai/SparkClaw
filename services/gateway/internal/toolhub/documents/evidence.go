package documents

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/document"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/executionevidence"
)

// Called only after document admission. An unbound ordinary execution performs
// no additional file access; capture errors never change its business outcome.
func (h hub) recordDocumentEvidenceSource(ctx context.Context, metadata document.Metadata) {
	recordDocumentEvidenceFile(ctx, h.Config().Workspaces.DefaultRoot, metadata, "source")
}

func recordDocumentStructureEvidence(ctx context.Context, structure document.StructureManifest, nodes []document.StructureNode, acquisition string, elapsed time.Duration) {
	if _, enabled := executionevidence.ScopeFromContext(ctx); !enabled {
		return
	}
	name := structure.SourceSHA256 + "-" + structure.StructureGeneration + ".json"
	payload, err := executionevidence.CaptureJSON(ctx, "document_structure", name, map[string]any{"structure": structure, "nodes": nodes})
	if err != nil {
		_ = executionevidence.MarkGap(ctx, "structure_capture_failed", "historical canonical structure unavailable")
		return
	}
	if err := executionevidence.Record(ctx, executionevidence.Event{Kind: "document.structure", Status: "captured", DurationMS: elapsed.Milliseconds(), PayloadIDs: []string{payload.ID},
		Data: map[string]any{"source_sha256": structure.SourceSHA256, "structure_generation": structure.StructureGeneration, "cache_result": acquisition, "parser_version": structure.ParserVersion}}); err != nil {
		_ = executionevidence.MarkGap(ctx, "structure_event_failed", "canonical structure event unavailable")
	}
}

func CaptureDocumentOutputEvidence(ctx context.Context, root, path string) {
	if _, enabled := executionevidence.ScopeFromContext(ctx); !enabled {
		return
	}
	metadata, err := document.InspectFile(ctx, root, path)
	if err != nil {
		_ = executionevidence.MarkGap(ctx, "output_unavailable", "document output could not be snapshotted")
		return
	}
	recordDocumentEvidenceFile(ctx, root, metadata, "output")
}

func recordDocumentEvidenceFile(ctx context.Context, rootPath string, metadata document.Metadata, kind string) {
	if _, enabled := executionevidence.ScopeFromContext(ctx); !enabled {
		return
	}
	gap := func(code string) {
		_ = executionevidence.MarkGap(ctx, code, "document "+kind+" snapshot unavailable or changed")
	}
	root, err := os.OpenRoot(rootPath)
	if err != nil {
		gap("source_open_failed")
		return
	}
	defer root.Close()
	rel := filepath.FromSlash(metadata.Relative)
	if !filepath.IsLocal(rel) {
		gap("source_scope_invalid")
		return
	}
	current := ""
	for _, component := range strings.Split(rel, string(os.PathSeparator)) {
		current = filepath.Join(current, component)
		info, err := root.Lstat(current)
		if err != nil || info.Mode()&os.ModeSymlink != 0 {
			gap("source_scope_invalid")
			return
		}
	}
	file, err := root.Open(rel)
	if err != nil {
		gap("source_open_failed")
		return
	}
	defer file.Close()
	before, err := file.Stat()
	if err != nil || !before.Mode().IsRegular() || before.Size() != metadata.Size || !before.ModTime().Equal(metadata.ModifiedAt) {
		gap("source_changed")
		return
	}
	payload, err := executionevidence.Capture(ctx, kind, filepath.Base(rel), metadata.ContentType, file)
	if err != nil {
		gap("source_capture_failed")
		return
	}
	after, statErr := file.Stat()
	valid := statErr == nil && before.Size() == after.Size() && before.ModTime().Equal(after.ModTime()) && payload.Bytes == metadata.Size
	valid = valid && (metadata.SHA256 == "" || metadata.SHA256 == payload.SHA256)
	status := "captured"
	if !valid {
		status = "version_mismatch"
		gap("source_changed")
	}
	if err := executionevidence.Record(ctx, executionevidence.Event{Kind: "document." + kind, Status: status,
		PayloadIDs: []string{payload.ID}, Data: map[string]any{"source": metadata, "snapshot_sha256": payload.SHA256, "version_verified": valid}}); err != nil {
		gap("source_event_failed")
	}
}
