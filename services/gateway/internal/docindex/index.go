package docindex

import (
	"errors"
	"fmt"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/document"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	snippetRunes = 240
	// MaxRangeChunks bounds the chunk IDs one range read accepts.
	MaxRangeChunks = 64
)

// Index is a loaded, queryable document index.
type Index struct {
	AccessScope  string
	Acquisition  string
	cursorSecret string
	Structure    document.StructureManifest
	Nodes        []document.StructureNode
	Manifest     Manifest
	Outline      []OutlineNode
	Chunks       []Chunk
	keywords     keywordIndex
	tree         *treeNavigation
}

// SearchRequest searches the whole document, or one outline node and its
// descendants when Section names a node ID.
type SearchRequest struct {
	SourceSHA256        string
	StructureGeneration string
	Keywords            []string
	TopK                int
	Section             string
	MaxBytes            int
}

type SearchHit struct {
	NodeID       string   `json:"node_id,omitempty"`
	ParentNodeID string   `json:"parent_node_id,omitempty"`
	ByteStart    int      `json:"byte_start,omitempty"`
	ByteEnd      int      `json:"byte_end,omitempty"`
	ChunkID      string   `json:"chunk_id"`
	Score        float64  `json:"score"`
	Anchor       Anchor   `json:"anchor"`
	Matched      []string `json:"matched_terms"`
	Snippet      string   `json:"snippet"`
}

// SectionHit is an outline node whose title matches the query, so a
// section can be located before its pages have text, as in a scanned PDF.
type SectionHit struct {
	ID      string   `json:"id"`
	Title   string   `json:"title"`
	Page    int      `json:"page,omitempty"`
	PageEnd int      `json:"page_end,omitempty"`
	Matched []string `json:"matched_terms"`
}

type SearchResult struct {
	SourceSHA256        string                     `json:"source_sha256"`
	StructureGeneration string                     `json:"structure_generation"`
	Coverage            document.StructureCoverage `json:"coverage"`
	Terms               []string                   `json:"terms"`
	Hits                []SearchHit                `json:"hits"`
	Sections            []SectionHit               `json:"sections"`
	Truncated           bool                       `json:"truncated"`
}

const maxSectionHits = 5

// Search ranks chunks with BM25 and returns snippets centred on the first
// matched term, stopping before the results exceed MaxBytes.
func (index *Index) Search(request SearchRequest) (SearchResult, error) {
	if err := index.ValidateVersion(request.SourceSHA256, request.StructureGeneration); err != nil {
		return SearchResult{}, err
	}
	start, end, err := index.sectionRange(request.Section)
	if err != nil {
		return SearchResult{}, err
	}
	terms := queryTerms(request.Keywords)
	if len(terms) == 0 {
		return SearchResult{}, errors.New("search keywords contain no searchable terms")
	}
	limit := request.TopK
	if limit <= 0 || limit > MaxSearchResults {
		limit = min(MaxSearchResults, max(limit, 8))
	}
	result := SearchResult{SourceSHA256: index.Manifest.SourceSHA256, StructureGeneration: index.Manifest.StructureGeneration, Coverage: index.Structure.Coverage, Terms: terms, Hits: []SearchHit{}, Sections: index.matchingSections(terms, start, end)}
	result.Coverage.Scope = "indexed_scope"
	result.Coverage.TaskCoverage = "not_assessed"
	used := 0
	var nodes map[string]int
	if index.isTree() {
		nodes = index.nodeMap()
	}
	for _, hit := range index.keywords.search(terms, start, end, limit) {
		chunk := index.Chunks[hit.Chunk]
		// The snippet centres on the rarest matched term, the one that
		// identifies this chunk rather than one every chunk shares.
		rarest := append([]string(nil), hit.Matched...)
		sort.SliceStable(rarest, func(i, j int) bool {
			return len(index.keywords.Postings[rarest[i]]) < len(index.keywords.Postings[rarest[j]])
		})
		item := SearchHit{NodeID: chunk.NodeID, ByteStart: chunk.ByteStart, ByteEnd: chunk.ByteEnd, ChunkID: chunk.ID, Score: roundScore(hit.Score), Anchor: chunk.Anchor, Matched: hit.Matched, Snippet: snippet(chunk.Text, rarest)}
		// A matching leaf locates the record, but related values may live in
		// sibling cells or paragraphs. Expose its source-bound container as a
		// navigation handle; this does not acquire or count that body as read.
		if index.isTree() {
			if position, ok := nodes[chunk.NodeID]; ok {
				item.ParentNodeID = index.Nodes[position].ParentID
			}
		}
		cost := len(item.Snippet) + len(item.ParentNodeID) + len(strings.Join(chunk.Anchor.HeadingPath, " ")) + 96
		if request.MaxBytes > 0 && used+cost > request.MaxBytes {
			result.Truncated = true
			break
		}
		used += cost
		result.Hits = append(result.Hits, item)
	}
	return result, nil
}

// matchingSections ranks outline nodes inside [start, end) by how many query
// terms their titles contain, keeping document order among equals.
func (index *Index) matchingSections(terms []string, start, end int) []SectionHit {
	type scored struct {
		hit   SectionHit
		count int
	}
	candidates := []scored{}
	for _, node := range index.Outline {
		if node.ChunkStart < start || (end > start && node.ChunkStart > end) {
			continue
		}
		titleTerms := map[string]bool{}
		for _, term := range Terms(node.Title) {
			titleTerms[term] = true
		}
		matched := []string{}
		for _, term := range terms {
			if titleTerms[term] {
				matched = append(matched, term)
			}
		}
		if len(matched) > 0 {
			candidates = append(candidates, scored{hit: SectionHit{ID: node.ID, Title: node.Title, Page: node.Page, PageEnd: node.PageEnd, Matched: matched}, count: len(matched)})
		}
	}
	sort.SliceStable(candidates, func(i, j int) bool { return candidates[i].count > candidates[j].count })
	out := []SectionHit{}
	for _, candidate := range candidates[:min(len(candidates), maxSectionHits)] {
		out = append(out, candidate.hit)
	}
	return out
}

// UnindexedPagesIn lists the requested pages that have no text yet, in page
// order: those of a page range, or of a section's page range.
func (index *Index) UnindexedPagesIn(request RangeRequest) ([]int, error) {
	if request.All {
		return append([]int{}, index.Manifest.UnindexedPages...), nil
	}
	if len(request.NodeIDs) > 0 {
		selected, err := index.selectedNodes(request)
		if err != nil {
			return nil, err
		}
		pages := []int{}
		for _, i := range selected {
			node := index.Nodes[i]
			if node.Availability == document.NodeUnrecognized && node.Locator.Page > 0 {
				pages = append(pages, node.Locator.Page)
			}
		}
		return pages, nil
	}
	first, last := request.PageStart, max(request.PageEnd, request.PageStart)
	if strings.TrimSpace(request.Section) != "" {
		node, ok := index.outlineNode(request.Section)
		if !ok {
			return nil, fmt.Errorf("section %q is not in this document outline", request.Section)
		}
		first, last = node.Page, max(node.PageEnd, node.Page)
	}
	if first <= 0 {
		return nil, nil
	}
	pages := []int{}
	for _, page := range index.Manifest.UnindexedPages {
		if page >= first && page <= last {
			pages = append(pages, page)
		}
	}
	return pages, nil
}

func (index *Index) outlineNode(id string) (OutlineNode, bool) {
	for _, node := range index.Outline {
		if node.ID == strings.TrimSpace(id) {
			return node, true
		}
	}
	return index.outlineNodeByTitle(id)
}

// outlineNodeByTitle resolves a section given as its heading instead of its
// ID, which models do with a heading path such as "Chapter 3 > Methods". The
// whole text or its last path segment must equal exactly one heading.
func (index *Index) outlineNodeByTitle(text string) (OutlineNode, bool) {
	candidates := []string{strings.TrimSpace(text)}
	if at := strings.LastIndexAny(text, ">›/"); at >= 0 {
		candidates = append(candidates, strings.TrimSpace(text[at+1:]))
	}
	for _, candidate := range candidates {
		if candidate == "" {
			continue
		}
		var found OutlineNode
		matches := 0
		for _, node := range index.Outline {
			if strings.TrimSpace(node.Title) == candidate {
				found = node
				matches++
			}
		}
		if matches == 1 {
			return found, true
		}
	}
	return OutlineNode{}, false
}

// RangeRequest selects chunks by ID, by page range, or by outline node.
// Context adds that many neighbouring chunks on each side of listed IDs.
type RangeRequest struct {
	NodeIDs             []string
	IncludeDescendants  bool
	All                 bool
	Cursor              string
	SourceSHA256        string
	StructureGeneration string
	ChunkIDs            []string
	PageStart           int
	PageEnd             int
	Section             string
	Context             int
	MaxBytes            int
}

type RangeSpan struct {
	ChunkIDs []string `json:"chunk_ids"`
	Anchor   Anchor   `json:"anchor"`
}

type RangeResult struct {
	SourceSHA256        string                     `json:"source_sha256"`
	StructureGeneration string                     `json:"structure_generation"`
	NextCursor          string                     `json:"next_cursor,omitempty"`
	Nodes               []NodeFragment             `json:"nodes,omitempty"`
	Dependencies        []document.StructureNode   `json:"dependencies,omitempty"`
	Coverage            document.StructureCoverage `json:"coverage"`
	Text                string                     `json:"text"`
	Spans               []RangeSpan                `json:"spans"`
	Truncated           bool                       `json:"truncated"`
	NextChunkID         string                     `json:"next_chunk_id,omitempty"`
}

// ReadRange returns canonical source fragments. NextCursor resumes the exact
// selected node/byte boundary; legacy chunk IDs remain locators, not cursors.
func (index *Index) ReadRange(request RangeRequest) (RangeResult, error) {
	return index.readNodes(request)
}

func (index *Index) rangeOrdinals(request RangeRequest) ([]int, error) {
	selected := map[int]bool{}
	switch {
	case len(request.ChunkIDs) > 0:
		if len(request.ChunkIDs) > MaxRangeChunks {
			return nil, fmt.Errorf("at most %d chunk_ids can be read at once", MaxRangeChunks)
		}
		context := max(0, min(request.Context, 2))
		for _, id := range request.ChunkIDs {
			ordinal, ok := chunkOrdinal(strings.TrimSpace(id), len(index.Chunks))
			if !ok {
				return nil, fmt.Errorf("chunk_id %q is not in this document index", id)
			}
			for neighbour := ordinal - context; neighbour <= ordinal+context; neighbour++ {
				if neighbour >= 0 && neighbour < len(index.Chunks) {
					selected[neighbour] = true
				}
			}
		}
	case request.PageStart > 0:
		last := max(request.PageEnd, request.PageStart)
		for ordinal, chunk := range index.Chunks {
			if chunkLastPage(chunk) >= request.PageStart && max(chunk.Anchor.Page, 1) <= last {
				selected[ordinal] = true
			}
		}
	case strings.TrimSpace(request.Section) != "":
		start, end, err := index.sectionRange(request.Section)
		if err != nil {
			return nil, err
		}
		for ordinal := start; ordinal < end; ordinal++ {
			selected[ordinal] = true
		}
	default:
		return nil, errors.New("read_range requires chunk_ids, a page range, or a section")
	}
	if len(selected) == 0 {
		return nil, errors.New("the requested range contains no indexed text")
	}
	ordinals := make([]int, 0, len(selected))
	for ordinal := range selected {
		ordinals = append(ordinals, ordinal)
	}
	sort.Ints(ordinals)
	return ordinals, nil
}

func (index *Index) sectionRange(section string) (int, int, error) {
	section = strings.TrimSpace(section)
	if section == "" {
		return 0, len(index.Chunks), nil
	}
	if node, ok := index.outlineNode(section); ok {
		return node.ChunkStart, node.ChunkEnd, nil
	}
	return 0, 0, fmt.Errorf("section %q is not in this document outline; pass the id of an outline node or of a search sections entry", section)
}

// chunkOrdinal parses the stable "c00012" chunk ID format.
func chunkOrdinal(id string, count int) (int, bool) {
	if !strings.HasPrefix(id, "c") {
		return 0, false
	}
	number, err := strconv.Atoi(id[1:])
	if err != nil || number < 1 || number > count {
		return 0, false
	}
	return number - 1, true
}

// spanHeader names a span's location. PDF pages are labelled as PDF page
// indexes because recognized text often carries the book's own printed page
// numbers, which differ.
func spanHeader(format string, chunk Chunk) string {
	parts := []string{}
	if chunk.Anchor.Page > 0 {
		label := "page "
		switch format {
		case "pdf":
			label = "PDF page "
		case "pptx":
			label = "slide "
		}
		parts = append(parts, label+strconv.Itoa(chunk.Anchor.Page))
	}
	if len(chunk.Anchor.HeadingPath) > 0 {
		parts = append(parts, strings.Join(chunk.Anchor.HeadingPath, " > "))
	}
	parts = append(parts, chunk.ID)
	return "[" + strings.Join(parts, " | ") + "]"
}

func snippet(text string, matched []string) string {
	runes := []rune(text)
	if len(runes) <= snippetRunes {
		return text
	}
	center := 0
	lower := strings.ToLower(text)
	for _, term := range matched {
		if at := strings.Index(lower, term); at >= 0 {
			center = utf8.RuneCountInString(lower[:at])
			break
		}
	}
	start := max(0, min(center-snippetRunes/3, len(runes)-snippetRunes))
	out := string(runes[start : start+snippetRunes])
	if start > 0 {
		out = "…" + out
	}
	if start+snippetRunes < len(runes) {
		out += "…"
	}
	return out
}

func boundedPrefix(text string, maxBytes int) string {
	if len(text) <= maxBytes {
		return text
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	return text[:cut]
}

func roundScore(score float64) float64 {
	return float64(int(score*1000+0.5)) / 1000
}
