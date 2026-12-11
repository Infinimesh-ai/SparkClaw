package documents

import (
	"slices"
	"testing"
)

func TestPPTXSemanticMutationValidationRemovesNoopsAndRejectsInvalidItems(t *testing.T) {
	args, validationErr := NormalizePPTXSemanticMutation("update_slide", map[string]any{
		"updates": []any{
			map[string]any{"shape_index": 1, "old_text": "Existing title", "text": "Existing title"},
			map[string]any{"shape_index": 2, "old_text": "Subtitle", "text": "   "},
			map[string]any{"shape_index": 3, "old_text": "Body", "text": "Improved body"},
			map[string]any{"shape_index": 4, "old_text": "Wi‑Fi", "text": "Wi-Fi"},
			map[string]any{"shape_index": 5, "old_text": "Legacy body", "replacement_text": "Improved legacy body"},
		},
	})
	updates := anySlice(args["updates"])
	if validationErr == nil || !slices.Contains(validationErr.Codes, "replacement_text_empty") ||
		!slices.Contains(validationErr.Codes, "cosmetic_only_change") || len(validationErr.ItemIndexes) != 2 ||
		validationErr.ItemIndexes[0] != 1 || validationErr.ItemIndexes[1] != 3 || len(updates) != 2 ||
		intLikeValue(updates[0].(map[string]any)["shape_index"]) != 3 ||
		stringValue(updates[1].(map[string]any)["text"]) != "Improved legacy body" ||
		updates[1].(map[string]any)["replacement_text"] != nil {
		t.Fatalf("PPTX mutation normalization did not retain only effective valid changes: args=%#v err=%#v", args, validationErr)
	}

	_, validationErr = NormalizePPTXSemanticMutation("update_slide", map[string]any{
		"updates": []any{map[string]any{"shape_index": 1, "old_text": "Same", "text": "Same"}},
	})
	if validationErr == nil || !slices.Contains(validationErr.Codes, "no_effective_mutation") {
		t.Fatalf("PPTX no-op-only mutation was accepted: %#v", validationErr)
	}

	args, validationErr = NormalizePPTXSemanticMutation("replace_text", map[string]any{
		"replacements": []any{map[string]any{"find": "Wi‑Fi", "replace": "Wi-Fi"}},
	})
	if validationErr != nil || len(anySlice(args["replacements"])) != 1 {
		t.Fatalf("explicit PPTX text replacement rejected a cosmetic copy edit: args=%#v err=%#v", args, validationErr)
	}

	_, validationErr = NormalizePPTXSemanticMutation("update_slide", map[string]any{
		"updates": []any{map[string]any{
			"shape_index": 1, "old_text": "Original", "text": "First proposal", "replacement_text": "Conflicting proposal",
		}},
	})
	if validationErr == nil || !slices.Contains(validationErr.Codes, "conflicting_replacement_fields") ||
		len(validationErr.ItemIndexes) != 1 || validationErr.ItemIndexes[0] != 0 {
		t.Fatalf("conflicting PPTX replacement aliases were accepted: %#v", validationErr)
	}

	args, validationErr = NormalizePPTXSemanticMutation("update_slide", map[string]any{
		"updates": []any{
			map[string]any{"shape_index": 1, "old_text": "Original title", "text": "A clearer title"},
			map[string]any{"shape_index": 2, "old_text": "Wi‑Fi", "text": "Wi-Fi"},
		},
	})
	updates = anySlice(args["updates"])
	if validationErr != nil || len(updates) != 1 || intLikeValue(updates[0].(map[string]any)["shape_index"]) != 1 {
		t.Fatalf("cosmetic PPTX update was not filtered beside a substantive update: args=%#v err=%#v", args, validationErr)
	}
}
