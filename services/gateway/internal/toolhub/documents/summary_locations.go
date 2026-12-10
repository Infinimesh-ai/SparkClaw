package documents

import (
	"fmt"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/docindex"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/document"
)

// Resolve ordering locally instead of asking a model to perform ordering over
// a long outline. Relations refer only to native siblings and include at most
// eight neighbors on each side. They are navigation facts, not body coverage.
func selectedSourceLocationRelations(index *docindex.Index, ids []string) []string {
	return sourceLocationRelations(index, ids, false)
}

// rootAware is the model-view contract: the document root is not a heading.
// Its locator is the first source block, which can equal the first heading's
// block, so naming it as a parent heading makes "top level" and "under the
// first heading" indistinguishable.
func sourceLocationRelations(index *docindex.Index, ids []string, rootAware bool) []string {
	wanted := map[string]bool{}
	for _, id := range ids {
		wanted[id] = true
	}
	locations := map[string]string{}
	for _, node := range index.Nodes {
		if index.Structure.SchemaVersion >= 2 && !node.IsContainer() {
			continue
		}
		if node.Title != "" && !(rootAware && node.Kind == "document") {
			locations[node.ID] = fmt.Sprintf("%q (%s)", node.Title, node.Locator.Block)
		}
	}
	roots := map[string]bool{}
	for _, node := range index.Nodes {
		if node.Kind == "document" {
			roots[node.ID] = true
		}
	}
	facts := []string{}
	for position, node := range index.Nodes {
		if index.Structure.SchemaVersion >= 2 && !node.IsContainer() {
			continue
		}
		if !wanted[node.ID] || node.Title == "" {
			continue
		}
		subject := locations[node.ID]
		if parent := locations[node.ParentID]; parent != "" {
			facts = append(facts, subject+" belongs to parent heading "+parent+".")
		} else if rootAware && roots[node.ParentID] {
			facts = append(facts, subject+" is a top-level heading; it belongs to no parent heading.")
		}
		before, after := []string{}, []string{}
		for i, sibling := range index.Nodes {
			if index.Structure.SchemaVersion >= 2 && !sibling.IsContainer() {
				continue
			}
			if sibling.ID == node.ID || sibling.Title == "" || sibling.ParentID != node.ParentID {
				continue
			}
			if i < position {
				before = append(before, locations[sibling.ID])
			} else {
				after = append(after, locations[sibling.ID])
			}
		}
		for _, other := range before[max(0, len(before)-8):] {
			facts = append(facts, subject+" comes AFTER "+other+" in the original source.")
		}
		for _, other := range after[:min(8, len(after))] {
			facts = append(facts, subject+" comes BEFORE "+other+" in the original source.")
		}
	}
	return facts
}

// This map is copied from native structure, never from model prose or summary
// unit ordinals. Duplicate titles remain distinct through their native blocks.
func summarySourceLocations(index *docindex.Index, unit *docindex.SummaryUnit) []map[string]any {
	return sourceLocations(index, unit, false)
}

func sourceLocations(index *docindex.Index, unit *docindex.SummaryUnit, rootAware bool) []map[string]any {
	byID := map[string]string{}
	for _, node := range index.Nodes {
		if rootAware && node.Kind == "document" {
			continue
		}
		byID[node.ID] = node.Locator.Block
	}
	start, end := 0, len(index.Nodes)
	if unit != nil {
		for i, node := range index.Nodes {
			if unit.ChunkStart < len(index.Chunks) && node.ID == index.Chunks[unit.ChunkStart].NodeID {
				start = i
			}
			if unit.ChunkEnd < len(index.Chunks) && node.ID == index.Chunks[unit.ChunkEnd].NodeID {
				end = i
			}
		}
	}
	locations := []map[string]any{}
	var selectedSpan document.StructureSpan
	treeScope := false
	if unit != nil {
		selectedSpan, treeScope = index.SummarySpan(*unit)
	}
	for i, node := range index.Nodes {
		if index.Structure.SchemaVersion >= 2 && !node.IsContainer() {
			continue
		}
		inside := i >= start && i < end
		if treeScope && node.Span != nil {
			inside = node.Span.OrdinalStart >= selectedSpan.OrdinalStart && node.Span.OrdinalEnd <= selectedSpan.OrdinalEnd
		}
		if !inside || node.Title == "" || node.Kind == "document" || node.StructureSource == "physical" {
			continue
		}
		location := map[string]any{"title": node.Title, "block": node.Locator.Block, "parent_block": byID[node.ParentID], "page": node.Locator.Page}
		if rootAware && byID[node.ParentID] == "" {
			location["top_level"] = true
		}
		if node.IsContainer() {
			location["node_id"] = node.ID
			location["structure_source"] = node.StructureSource
			location["span"] = node.Span
		}
		locations = append(locations, location)
	}
	return locations
}
