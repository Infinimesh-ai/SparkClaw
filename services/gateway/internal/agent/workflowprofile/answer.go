package workflowprofile

import (
	"encoding/json"
	"strconv"
	"strings"
)

// Answer screening and value helpers shared by the grounded summaries of
// the stage loop and the domain packages.

// These fragments open every runtime-built incomplete-task answer. Run state
// does not read them. They remain the vocabulary of LooksIncompleteAnswer,
// which only screens model text (finalizer output, grounded fallback
// eligibility).
const (
	BlockedAnswerTaskIncomplete   = "任务没有完成"
	BlockedAnswerCannotComplete   = "无法完成"
	BlockedAnswerCouldNotContinue = "I could not continue"
	BlockedAnswerWaitingApproval  = "waiting for approval"
	BlockedAnswerPendingApproval  = "pending approval"
)

// CleanUserFinalAnswer is the model final answer, or "" when it only reports
// the runtime's own evidence scaffolding.
func CleanUserFinalAnswer(answer string) string {
	answer = strings.TrimSpace(answer)
	if answer == "" {
		return ""
	}
	if strings.HasPrefix(answer, "Answer from ") ||
		strings.Contains(answer, "\nObserved:") ||
		strings.Contains(answer, "\nModel note:") ||
		strings.Contains(answer, "I reviewed the observed evidence") ||
		strings.Contains(answer, "prepared the bounded answer") {
		return ""
	}
	return answer
}

// ShouldPreferModelFinal reports a model final answer worth keeping over a
// grounded fallback.
func ShouldPreferModelFinal(goal, answer string) bool {
	return len([]rune(answer)) >= 12 && !LooksIncompleteAnswer(answer)
}

// LooksIncompleteAnswer screens model-written text for an answer that only
// says the task could not be finished. It never decides run state.
func LooksIncompleteAnswer(answer string) bool {
	answer = strings.TrimSpace(answer)
	lower := strings.ToLower(answer)
	return strings.HasPrefix(answer, BlockedAnswerCouldNotContinue) ||
		strings.HasPrefix(answer, BlockedAnswerTaskIncomplete) ||
		strings.HasPrefix(answer, BlockedAnswerCannotComplete) ||
		strings.Contains(lower, BlockedAnswerWaitingApproval) ||
		strings.Contains(lower, BlockedAnswerPendingApproval)
}

// FirstPresent is the first value of keys that is set.
func FirstPresent(values map[string]any, keys ...string) any {
	for _, key := range keys {
		if value, ok := values[key]; ok && strings.TrimSpace(StringValue(value)) != "" && StringValue(value) != "<nil>" {
			return value
		}
	}
	return nil
}

// UniqueNonEmpty is values trimmed, without blanks and repeats.
func UniqueNonEmpty(values []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" || seen[value] {
			continue
		}
		seen[value] = true
		out = append(out, value)
	}
	return out
}

// BrowserSessionGenerationString is a browser session generation as an
// exact positive integer string, or "".
func BrowserSessionGenerationString(value any) string {
	const maxExactJSONInteger = uint64(1<<53 - 1)
	var candidate string
	switch typed := value.(type) {
	case string:
		candidate = strings.TrimSpace(typed)
	case json.Number:
		candidate = typed.String()
	case uint64:
		if typed <= maxExactJSONInteger {
			return strconv.FormatUint(typed, 10)
		}
		return ""
	case uint:
		if uint64(typed) <= maxExactJSONInteger {
			return strconv.FormatUint(uint64(typed), 10)
		}
		return ""
	case int:
		if typed > 0 && uint64(typed) <= maxExactJSONInteger {
			return strconv.FormatUint(uint64(typed), 10)
		}
		return ""
	case int64:
		if typed > 0 && uint64(typed) <= maxExactJSONInteger {
			return strconv.FormatUint(uint64(typed), 10)
		}
		return ""
	case float64:
		if typed > 0 && typed <= float64(maxExactJSONInteger) && typed == float64(uint64(typed)) {
			return strconv.FormatUint(uint64(typed), 10)
		}
		return ""
	case float32:
		const maxExactFloat32Integer = uint64(1<<24 - 1)
		if typed > 0 && typed <= float32(maxExactFloat32Integer) && typed == float32(uint64(typed)) {
			return strconv.FormatUint(uint64(typed), 10)
		}
		return ""
	default:
		return ""
	}
	if parsed, err := strconv.ParseUint(candidate, 10, 64); err == nil && parsed <= maxExactJSONInteger {
		return strconv.FormatUint(parsed, 10)
	}
	parsed, err := strconv.ParseFloat(candidate, 64)
	if err != nil || parsed <= 0 || parsed > float64(maxExactJSONInteger) || parsed != float64(uint64(parsed)) {
		return ""
	}
	return strconv.FormatUint(uint64(parsed), 10)
}
