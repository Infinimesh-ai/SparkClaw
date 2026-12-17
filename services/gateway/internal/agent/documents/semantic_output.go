package documents

import (
	"slices"
	"sort"
	"strings"
	"unicode"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

// SemanticViolation reports the invalid items of a model-generated document
// action by error code and item index.
type SemanticViolation struct {
	Codes       []string
	ItemIndexes []int
}

// pptxSemanticNormalizer is the semantic normalization of one PPTX
// operation's model-generated action.
func pptxSemanticNormalizer(operation string) func(map[string]any) workflowprofile.DocumentSemanticNormalization {
	return func(args map[string]any) workflowprofile.DocumentSemanticNormalization {
		input := pptxSemanticMutationItemCount(operation, args)
		normalized, violation := NormalizePPTXSemanticMutation(operation, args)
		result := workflowprofile.DocumentSemanticNormalization{Args: normalized, InputItems: input}
		if violation != nil {
			result.Codes, result.ItemIndexes = violation.Codes, violation.ItemIndexes
			return result
		}
		result.EffectiveItems = pptxSemanticMutationItemCount(operation, normalized)
		return result
	}
}

// pdfSemanticCheck rejects pdf.transform pages that contradict the pages
// the request names.
func pdfSemanticCheck(operation string) func(app.AgentRun, map[string]any) []string {
	return func(run app.AgentRun, args map[string]any) []string {
		if err := ValidatePDFTransformRequestPages(run.Workflow.Route.Slots.Query, operation, args); err != nil {
			return []string{PDFPagesContradictRequest}
		}
		return nil
	}
}

// NormalizePPTXSemanticMutation drops the non-mutating items of a
// model-generated PPTX action and reports its invalid items.
func NormalizePPTXSemanticMutation(operation string, args map[string]any) (map[string]any, *SemanticViolation) {
	switch operation {
	case "update_slide":
		updates, validationErr := normalizePPTXTextUpdates(anySlice(args["updates"]), 0)
		args["updates"] = updates
		return args, validationErr
	case "update_deck":
		codes := []string{}
		indexes := []int{}
		effective := 0
		ordinal := 0
		for _, raw := range anySlice(args["slide_updates"]) {
			slide, ok := anyMap(raw)
			if !ok {
				codes = workflowprofile.AppendUniqueString(codes, "invalid_mutation_item")
				indexes = append(indexes, ordinal)
				ordinal++
				continue
			}
			rawUpdates := anySlice(slide["updates"])
			updates, validationErr := normalizePPTXTextUpdates(rawUpdates, ordinal)
			slide["updates"] = updates
			effective += len(updates)
			if validationErr != nil {
				for _, code := range validationErr.Codes {
					codes = workflowprofile.AppendUniqueString(codes, code)
				}
				indexes = append(indexes, validationErr.ItemIndexes...)
			}
			ordinal += len(rawUpdates)
		}
		if effective == 0 && len(codes) == 0 {
			codes = workflowprofile.AppendUniqueString(codes, "no_effective_mutation")
		}
		if len(codes) > 0 {
			return args, &SemanticViolation{Codes: codes, ItemIndexes: indexes}
		}
	case "replace_text":
		kept := []any{}
		codes := []string{}
		indexes := []int{}
		for index, raw := range anySlice(args["replacements"]) {
			replacement, ok := anyMap(raw)
			if !ok {
				codes = workflowprofile.AppendUniqueString(codes, "invalid_mutation_item")
				indexes = append(indexes, index)
				continue
			}
			find := strings.TrimSpace(stringValue(replacement["find"]))
			replace := strings.TrimSpace(stringValue(replacement["replace"]))
			if replace == "" {
				codes = workflowprofile.AppendUniqueString(codes, "replacement_text_empty")
				indexes = append(indexes, index)
				continue
			}
			if NormalizePPTXEvidenceText(find) == NormalizePPTXEvidenceText(replace) {
				continue
			}
			kept = append(kept, replacement)
		}
		args["replacements"] = kept
		if len(kept) == 0 && !slices.Contains(codes, "replacement_text_empty") {
			codes = workflowprofile.AppendUniqueString(codes, "no_effective_mutation")
		}
		if len(codes) > 0 {
			return args, &SemanticViolation{Codes: codes, ItemIndexes: indexes}
		}
	}
	return args, nil
}

func normalizePPTXTextUpdates(updates []any, offset int) ([]any, *SemanticViolation) {
	kept := make([]any, 0, len(updates))
	codes := []string{}
	indexes := []int{}
	cosmeticIndexes := []int{}
	seenShapes := map[int]bool{}
	for index, raw := range updates {
		update, ok := anyMap(raw)
		if !ok {
			codes = workflowprofile.AppendUniqueString(codes, "invalid_mutation_item")
			indexes = append(indexes, offset+index)
			continue
		}
		shapeIndex := intLikeValue(update["shape_index"])
		if shapeIndex <= 0 || seenShapes[shapeIndex] {
			codes = workflowprofile.AppendUniqueString(codes, "invalid_or_duplicate_target")
			indexes = append(indexes, offset+index)
			continue
		}
		seenShapes[shapeIndex] = true
		if alias, exists := update["replacement_text"]; exists {
			aliasText := strings.TrimSpace(stringValue(alias))
			canonicalText := strings.TrimSpace(stringValue(update["text"]))
			delete(update, "replacement_text")
			switch {
			case (canonicalText == "" || canonicalText == "<nil>") && aliasText != "" && aliasText != "<nil>":
				update["text"] = alias
			case aliasText != "" && aliasText != "<nil>" && NormalizePPTXEvidenceText(canonicalText) != NormalizePPTXEvidenceText(aliasText):
				codes = workflowprofile.AppendUniqueString(codes, "conflicting_replacement_fields")
				indexes = append(indexes, offset+index)
				continue
			}
		}
		text := strings.TrimSpace(stringValue(update["text"]))
		if text == "" || text == "<nil>" {
			codes = workflowprofile.AppendUniqueString(codes, "replacement_text_empty")
			indexes = append(indexes, offset+index)
			continue
		}
		mode := strings.ToLower(strings.TrimSpace(stringValue(update["mode"])))
		oldText := strings.TrimSpace(stringValue(update["old_text"]))
		comparisonText := oldText
		if mode == "exact_span" {
			comparisonText = stringValue(update["find"])
			if NormalizePPTXEvidenceText(comparisonText) == NormalizePPTXEvidenceText(text) {
				continue
			}
		} else if NormalizePPTXEvidenceText(oldText) == NormalizePPTXEvidenceText(text) {
			continue
		}
		if pptxSemanticContentKey(comparisonText) == pptxSemanticContentKey(text) {
			cosmeticIndexes = append(cosmeticIndexes, offset+index)
			continue
		}
		kept = append(kept, update)
	}
	if len(cosmeticIndexes) > 0 && (len(kept) == 0 || len(codes) > 0) {
		codes = workflowprofile.AppendUniqueString(codes, "cosmetic_only_change")
		indexes = append(indexes, cosmeticIndexes...)
	}
	if len(kept) == 0 && len(codes) == 0 {
		codes = workflowprofile.AppendUniqueString(codes, "no_effective_mutation")
	}
	if len(codes) > 0 {
		sort.Ints(indexes)
		return kept, &SemanticViolation{Codes: codes, ItemIndexes: indexes}
	}
	return kept, nil
}

func pptxSemanticMutationItemCount(operation string, args map[string]any) int {
	switch operation {
	case "update_slide":
		return len(anySlice(args["updates"]))
	case "update_deck":
		count := 0
		for _, raw := range anySlice(args["slide_updates"]) {
			if slide, ok := anyMap(raw); ok {
				count += len(anySlice(slide["updates"]))
			}
		}
		return count
	case "replace_text":
		return len(anySlice(args["replacements"]))
	default:
		return 0
	}
}

func pptxSemanticContentKey(value string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsNumber(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, value)
}

// SemanticRepairInstruction is the repair instruction for a document action
// that failed deterministic validation with codes; ok is false when no
// document-specific instruction applies.
func SemanticRepairInstruction(codes []string) (string, bool) {
	switch {
	case slices.Contains(codes, PDFPagesContradictRequest):
		return "The generated pdf.transform pages contradict the page numbers the owner named. pages lists the pages the operation acts on: for delete_pages the pages to remove, for extract_pages the pages to copy, for rotate_pages the pages to rotate. It is never the list of pages that remain. Return one corrected action whose pages are exactly the page numbers the owner named. Do not reread the source.", true
	case slices.Contains(codes, string(app.ToolErrorPPTXLayoutFitConflict)):
		return "The generated PPTX text failed deterministic layout preflight. Preserve every other valid effective mutation and shorten the overflowing replacement. If that optional update cannot fit, omit the entire update object; never return empty text or unchanged current_text. Keep the same slide and operation, and return one corrected action against the same projection. Do not reread, widen scope, reduce font size, or bypass layout validation.", true
	case slices.Contains(codes, string(app.ToolErrorPPTXParagraphCountConflict)):
		return "A generated PPTX text does not have as many lines as its shape has paragraphs. For every shape_record with paragraph_count, text must hold exactly that many lines separated by \\n, one per existing paragraph in order; keep a line short rather than merging or adding lines. Correct every such update, preserve the others, keep the same slides and operation, and return one corrected action against the same projection. Do not reread or widen the target scope.", true
	case slices.Contains(codes, "cosmetic_only_change"):
		return "The generated PPTX action contains cosmetic-only replacements at invalid_item_indexes; changes limited to punctuation, symbols, spacing, or letter case do not satisfy this slide/deck improvement request. Preserve every other valid substantive mutation from invalid_output. For each listed item, supply meaningful non-empty wording whose letters or numbers differ from current_text, or omit the entire update object. The corrected action must contain at least one substantive clarity, accuracy, concision, or hierarchy improvement. Never copy unchanged current_text or preserve a cosmetic-only replacement. Keep the same slide and operation, and return one corrected action against the same projection. Do not reread or widen the target scope.", true
	case slices.Contains(codes, "replacement_text_empty"):
		return "The generated PPTX action contains empty replacement text at invalid_item_indexes. Preserve every other valid effective mutation from invalid_output. For each listed item, supply meaningful non-empty text that differs from current_text or omit the entire update object. For a broad improve or polish request, the corrected action must contain at least one substantive clarity, accuracy, concision, or hierarchy improvement; a Unicode punctuation or glyph substitution alone is valid only when the owner explicitly requested it. Return only actual changes; never fill the update list by copying unchanged current_text. Keep the same slide and operation, and return one corrected action against the same projection. Do not reread or widen the target scope.", true
	case slices.Contains(codes, "no_effective_mutation"):
		return "Every proposed PPTX replacement was unchanged from current_text. Return at least one meaningful replacement that differs from current_text and include only shapes that actually change. Keep the same slide and operation, and return one corrected action against the same projection. Do not reread or widen the target scope.", true
	}
	return "", false
}
