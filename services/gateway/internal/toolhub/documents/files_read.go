package documents

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/document"
)

func (h hub) filesRead(ctx context.Context, args map[string]any, sessionID, runID string) (Result, error) {
	path, err := h.ResolveReadPath(ctx, stringArg(args, "path", ""))
	if err != nil {
		return Result{}, err
	}
	maxBytes := h.documentReadMaxBytes(args)
	read, err := h.readDocumentWorkflow(WithOCRExecution(ctx, sessionID, runID), path, maxBytes, document.EnrichmentOptions{
		ImageAnalysis: stringArg(args, "image_analysis", "targeted"),
		TargetPaths:   outputStringArray(args["image_target_paths"]),
		Question:      stringArg(args, "image_question", ""),
		Required:      boolArg(args, "image_required", false),
	})
	if err != nil {
		output, largeErr := h.largeDocumentRead(ctx, path, err)
		if largeErr != nil {
			return Result{}, largeErr
		}
		return Result{Output: output}, nil
	}
	output, err := documentReadOutput(read, maxBytes, documentImageEvidenceRunes(h.Config()))
	return Result{Output: output}, err
}

func textDocumentReadEnvelope(content string, truncated bool, maxBytes int) map[string]any {
	normalized := strings.ReplaceAll(content, "\r\n", "\n")
	lines := strings.Split(normalized, "\n")
	if normalized == "" {
		lines = []string{}
	}
	blocks := []map[string]any{}
	for index, line := range lines {
		if strings.TrimSpace(line) == "" {
			continue
		}
		lineNumber := index + 1
		blocks = append(blocks, map[string]any{
			"text": line,
			"location": map[string]any{
				"part":        "document",
				"block_type":  "line",
				"block_index": len(blocks) + 1,
				"line_start":  lineNumber,
				"line_end":    lineNumber,
				"path":        fmt.Sprintf("document.line[%d]", lineNumber),
			},
		})
	}
	evidenceBlocks := evidenceBlocksFromDocumentBlocks("", "text", blocks)
	mode := "full"
	reason := "default_full_read"
	if truncated {
		mode = "byte_limited"
		reason = "max_bytes_exceeded"
	}
	newlineStyle := "lf"
	if strings.Contains(content, "\r\n") {
		newlineStyle = "crlf"
	} else if strings.Contains(content, "\r") {
		newlineStyle = "cr"
	}
	return map[string]any{
		"schema_version": "document_read_v1",
		"format":         "text",
		"source":         "plain_text",
		"content_scope":  map[string]any{"kind": "full_document", "complete": !truncated},
		"strategy": map[string]any{
			"mode":       mode,
			"reason":     reason,
			"complete":   !truncated,
			"max_bytes":  maxBytes,
			"extensible": true,
		},
		"blocks":          blocks,
		"evidence_blocks": evidenceBlocks,
		"enrichment": map[string]any{
			"schema_version": document.EnrichmentSchemaVersion,
			"assets":         map[string]any{"images": []any{}, "charts": []any{}, "embedded_objects": []any{}},
			"annotations":    map[string]any{"comments": []any{}, "notes": []any{}, "hyperlinks": []any{}},
			"layout": map[string]any{
				"sections": []any{}, "page_settings": []any{map[string]any{
					"encoding": "utf-8", "bom": strings.HasPrefix(content, "\ufeff"), "newline_style": newlineStyle,
				}}, "slide_layouts": []any{}, "merged_ranges": []any{},
			},
			"extensions": map[string]any{"status": "deferred", "parts": []any{}},
			"coverage":   map[string]any{"content": "complete", "assets": "complete", "annotations": "complete", "layout": "complete", "extensions": "deferred"},
		},
		"stats": map[string]any{
			"blocks":   len(blocks),
			"complete": !truncated,
		},
	}
}

func attachEvidenceBlocks(document map[string]any, documentID, fileType string) {
	if document == nil {
		return
	}
	blocks := documentAnySlice(document["blocks"])
	if len(blocks) == 0 {
		return
	}
	document["evidence_blocks"] = evidenceBlocksFromAnyBlocks(documentID, fileType, blocks)
}

func evidenceBlocksFromDocumentBlocks(documentID, fileType string, blocks []map[string]any) []map[string]any {
	raw := make([]any, 0, len(blocks))
	for _, block := range blocks {
		raw = append(raw, block)
	}
	return evidenceBlocksFromAnyBlocks(documentID, fileType, raw)
}

func evidenceBlocksFromAnyBlocks(documentID, fileType string, blocks []any) []map[string]any {
	out := []map[string]any{}
	headingPath := []string{}
	for i, item := range blocks {
		block, ok := documentAnyMap(item)
		if !ok {
			continue
		}
		text := strings.TrimSpace(documentStringValue(block["text"]))
		if text == "" || text == "<nil>" {
			continue
		}
		location, _ := documentAnyMap(block["location"])
		blockType := evidenceBlockType(fileType, block, location, text)
		if blockType == "heading" {
			headingPath = appendHeadingPath(headingPath, text)
		}
		blockID := evidenceBlockID(location, i+1)
		normalizedLocation := evidenceBlockLocation(location, headingPath)
		evidence := map[string]any{
			"blockId":    blockID,
			"documentId": documentID,
			"fileType":   fileType,
			"type":       blockType,
			"text":       text,
			"location":   normalizedLocation,
			"sourceHash": sourceHash(text),
		}
		out = append(out, evidence)
	}
	return out
}

func evidenceBlockType(fileType string, block map[string]any, location map[string]any, text string) string {
	if blockType := strings.TrimSpace(documentStringValue(location["block_type"])); blockType == "table_cell" {
		return "table_cell"
	}
	style := strings.ToLower(strings.TrimSpace(documentStringValue(block["style"])))
	if strings.Contains(style, "heading") || looksDocumentHeading(text) {
		return "heading"
	}
	switch fileType {
	case "pdf":
		return "pdf_text"
	case "pptx":
		return "slide_text"
	default:
		return "paragraph"
	}
}

func looksDocumentHeading(text string) bool {
	text = strings.TrimSpace(text)
	if text == "" || len([]rune(text)) > 40 {
		return false
	}
	prefixes := []string{"一、", "二、", "三、", "四、", "五、", "六、", "七、", "八、", "九、", "十、"}
	for _, prefix := range prefixes {
		if strings.HasPrefix(text, prefix) {
			return true
		}
	}
	return false
}

func appendHeadingPath(path []string, heading string) []string {
	next := append([]string(nil), path...)
	if len(next) == 0 {
		return []string{heading}
	}
	next[len(next)-1] = heading
	return next
}

func evidenceBlockID(location map[string]any, fallback int) string {
	if path := strings.TrimSpace(documentStringValue(location["path"])); path != "" && path != "<nil>" {
		return path
	}
	return fmt.Sprintf("blk_%d", fallback)
}

func evidenceBlockLocation(location map[string]any, headingPath []string) map[string]any {
	out := map[string]any{}
	if value := documentIntValue(location["page_number"]); value > 0 {
		out["pageNumber"] = value
	}
	if value := documentIntValue(location["paragraph_index"]); value > 0 {
		out["paragraphIndex"] = value
	}
	if value := documentIntValue(location["table_index"]); value > 0 {
		out["tableId"] = fmt.Sprintf("table_%d", value)
	}
	if value := documentIntValue(location["row_index"]); value > 0 {
		out["rowIndex"] = value
	}
	if value := documentIntValue(location["cell_index"]); value > 0 {
		out["columnIndex"] = value
	}
	if value := documentIntValue(location["slide_number"]); value > 0 {
		out["slideNumber"] = value
	}
	if len(headingPath) > 0 {
		out["headingPath"] = append([]string(nil), headingPath...)
		out["sectionPath"] = append([]string(nil), headingPath...)
	}
	if path := strings.TrimSpace(documentStringValue(location["path"])); path != "" && path != "<nil>" {
		out["path"] = path
	}
	return out
}

func sourceHash(text string) string {
	sum := sha1.Sum([]byte(text))
	return "sha1:" + hex.EncodeToString(sum[:])
}
