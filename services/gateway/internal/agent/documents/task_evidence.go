package documents

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/document"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/modelrouter"
)

const (
	DocumentTaskEvidenceMaxBatches   = 24
	documentTaskEvidenceMaxFragments = 16
)

type DocumentTaskCandidate struct {
	Call int
	Node map[string]any
}

type DocumentTaskEvidenceSelection struct {
	Processed    int      `json:"processed_content_fragments"`
	Selected     int      `json:"selected_source_fragments"`
	Batches      int      `json:"batches"`
	SourceEvents []string `json:"source_event_ids"`
	ModelCalls   []string `json:"selection_model_call_ids"`
}

func DocumentTaskDependencies(nodes []map[string]any, lookup map[string]map[string]any) ([]any, error) {
	seen := map[string]bool{}
	pending := []string{}
	for _, node := range nodes {
		seen[stringValue(node["id"])] = true
		pending = append(pending, stringListValue(node["dependencies"])...)
	}
	result := []any{}
	for len(pending) > 0 {
		id := pending[0]
		pending = pending[1:]
		if seen[id] {
			continue
		}
		seen[id] = true
		node, ok := lookup[id]
		if !ok {
			return nil, fmt.Errorf("required document task dependency is unavailable")
		}
		result = append(result, node)
		pending = append(pending, stringListValue(node["dependencies"])...)
	}
	return result, nil
}

func DocumentTaskBatchPayload(batch []DocumentTaskCandidate, lookup map[string]map[string]any) (string, error) {
	nodes := []map[string]any{}
	fragments := []any{}
	for i, candidate := range batch {
		nodes = append(nodes, candidate.Node)
		fragments = append(fragments, map[string]any{"alias": fmt.Sprintf("n%d", i+1), "source": candidate.Node})
	}
	dependencies, err := DocumentTaskDependencies(nodes, lookup)
	if err != nil {
		return "", err
	}
	raw, err := json.Marshal(map[string]any{"fragments": fragments, "dependencies": dependencies})
	return string(raw), err
}

type documentTaskPayloadRenderer func([]DocumentTaskCandidate, map[string]map[string]any) (string, error)

// DocumentTaskBatchViewPayload gives the selection model the source it must
// classify: required headings/context once, then one aliased line per
// candidate. Node IDs and dependency lists stay with the runtime lookup.
func DocumentTaskBatchViewPayload(batch []DocumentTaskCandidate, lookup map[string]map[string]any) (string, error) {
	nodes := []map[string]any{}
	for _, candidate := range batch {
		nodes = append(nodes, candidate.Node)
	}
	dependencies, err := DocumentTaskDependencies(nodes, lookup)
	if err != nil {
		return "", err
	}
	var out strings.Builder
	context := document.NewModelView()
	for _, raw := range dependencies {
		if fragment, ok := documentModelViewFragment(raw, true); ok {
			context.Add(fragment)
		}
	}
	if !context.Empty() {
		out.WriteString("Required context (headings and dependencies of these fragments; not candidates):\n")
		out.WriteString(context.String())
		out.WriteString("\n\n")
	}
	out.WriteString("Candidate fragments (classify every alias):\n")
	for i, candidate := range batch {
		fragment, ok := documentModelViewFragment(candidate.Node, false)
		if !ok {
			return "", fmt.Errorf("source fragment cannot be rendered")
		}
		view := document.NewModelView()
		view.Add(fragment)
		line := view.String()
		if line == "" {
			line = "[" + document.ModelViewLocator(fragment.Node.Locator) + "] (no text)"
		}
		fmt.Fprintf(&out, "n%d: %s\n", i+1, line)
	}
	return out.String(), nil
}

func DocumentTaskBatchesWith(candidates []DocumentTaskCandidate, lookup map[string]map[string]any, budget int, render documentTaskPayloadRenderer) ([][]DocumentTaskCandidate, error) {
	result := [][]DocumentTaskCandidate{}
	batch := []DocumentTaskCandidate{}
	for _, candidate := range candidates {
		trial := append(append([]DocumentTaskCandidate(nil), batch...), candidate)
		payload, err := render(trial, lookup)
		if err != nil {
			return nil, err
		}
		if len(payload) > budget || len(trial) > documentTaskEvidenceMaxFragments {
			if len(batch) == 0 {
				return nil, fmt.Errorf("source fragment exceeds task selection budget")
			}
			result = append(result, batch)
			batch = nil
			payload, err = render([]DocumentTaskCandidate{candidate}, lookup)
			if err != nil || len(payload) > budget {
				return nil, fmt.Errorf("source fragment and dependencies exceed task selection budget")
			}
		}
		batch = append(batch, candidate)
	}
	if len(batch) > 0 {
		result = append(result, batch)
	}
	return result, nil
}

func DocumentTaskSelectionOptions(count int) modelrouter.ChatOptions {
	properties := map[string]any{}
	required := []string{}
	for i := 1; i <= count; i++ {
		alias := fmt.Sprintf("n%d", i)
		properties[alias] = map[string]any{"type": "boolean"}
		required = append(required, alias)
	}
	return modelrouter.ChatOptions{StrictJSONSchema: &modelrouter.StrictJSONSchema{Name: "document_task_selection", Schema: map[string]any{"type": "object", "additionalProperties": false, "properties": properties, "required": required}}}
}

func ParseDocumentTaskSelection(content string, count int) ([]int, error) {
	decoder := json.NewDecoder(strings.NewReader(content))
	first, err := decoder.Token()
	if err != nil || first != json.Delim('{') {
		return nil, fmt.Errorf("selection must be a JSON object")
	}
	aliases := map[string]int{}
	for i := 0; i < count; i++ {
		aliases[fmt.Sprintf("n%d", i+1)] = i
	}
	seen, decisions := map[string]bool{}, make([]bool, count)
	for decoder.More() {
		key, err := decoder.Token()
		if err != nil {
			return nil, err
		}
		alias, ok := key.(string)
		position, known := aliases[alias]
		if !ok || !known || seen[alias] {
			return nil, fmt.Errorf("selection has an unknown or duplicate alias")
		}
		var value any
		if err := decoder.Decode(&value); err != nil {
			return nil, err
		}
		relevant, ok := value.(bool)
		if !ok {
			return nil, fmt.Errorf("selection decision must be boolean")
		}
		seen[alias], decisions[position] = true, relevant
	}
	if last, err := decoder.Token(); err != nil || last != json.Delim('}') {
		return nil, fmt.Errorf("selection object is incomplete")
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return nil, fmt.Errorf("selection has trailing content")
	}
	if len(seen) != count {
		return nil, fmt.Errorf("selection did not classify every source fragment")
	}
	selected := []int{}
	for i, relevant := range decisions {
		if relevant {
			selected = append(selected, i)
		}
	}
	return selected, nil
}
