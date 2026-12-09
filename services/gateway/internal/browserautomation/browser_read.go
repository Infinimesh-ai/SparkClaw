package browserautomation

import (
	"net/url"
	"strings"
)

// Presentation compares document routes without treating path/query case or
// trailing path separators as interchangeable. Only an empty origin path is /.
func sameClientPresentationURL(expected, observed string) bool {
	normalize := func(raw string) string {
		value, err := url.Parse(strings.TrimSpace(raw))
		if err != nil || value.Host == "" || (value.Scheme != "http" && value.Scheme != "https") {
			return ""
		}
		value.Scheme, value.Host = strings.ToLower(value.Scheme), strings.ToLower(value.Host)
		if value.Path == "" {
			value.Path = "/"
		}
		return value.String()
	}
	left, right := normalize(expected), normalize(observed)
	return left != "" && left == right
}

// settledClientPresentationPage accepts a result page whose recorded URL
// lacks the live query. Workflow results drop provider queries before they
// are persisted, so a search result page (/search?q=…) is recorded as
// /search. The page still counts as the verified result when it is exactly
// the page of the last stable observation (same page, same full URL) and
// its scheme, host, path and route fragment equal the recorded URL.
func settledClientPresentationPage(settled map[string]any, expected string, page map[string]any) bool {
	observed := firstStringValue(page, "url")
	if settled == nil || observed == "" || firstStringValue(settled, "url") != observed ||
		firstStringValue(page, "page_id") == "" || firstStringValue(settled, "page_id") != firstStringValue(page, "page_id") {
		return false
	}
	route := func(raw string) string {
		value, err := url.Parse(strings.TrimSpace(raw))
		if err != nil || value.Host == "" || (value.Scheme != "http" && value.Scheme != "https") {
			return ""
		}
		value.Scheme, value.Host = strings.ToLower(value.Scheme), strings.ToLower(value.Host)
		if value.Path == "" {
			value.Path = "/"
		}
		value.RawQuery, value.ForceQuery, value.User = "", false, nil
		if !strings.HasPrefix(value.Fragment, "/") && !strings.HasPrefix(value.Fragment, "!/") {
			value.Fragment, value.RawFragment = "", ""
		}
		return value.String()
	}
	left, right := route(expected), route(observed)
	return left != "" && left == right
}

func sameBrowserReadURL(left, right string) bool {
	left = strings.TrimSuffix(strings.TrimSpace(left), "/")
	right = strings.TrimSuffix(strings.TrimSpace(right), "/")
	return left != "" && strings.EqualFold(left, right)
}

func applyPageReadAuth(result *PageReadResult, metadata map[string]any) {
	if result == nil || metadata == nil {
		return
	}
	result.AuthState = firstStringValue(metadata, "browser_page_auth_state", "authState", "auth_state")
	result.AuthConfidence = firstStringValue(metadata, "browser_page_auth_confidence", "authConfidence", "auth_confidence")
	result.AuthSignals = firstStringSliceValue(metadata["browser_page_auth_signals"], metadata["authSignals"], metadata["auth_signals"])
	result.AuthChallengeDetected = boolValue(metadata["auth_challenge_detected"]) || boolValue(metadata["authChallengeDetected"])
}

func firstNonEmptyBrowserString(values ...string) string {
	for _, value := range values {
		if value = strings.TrimSpace(value); value != "" {
			return value
		}
	}
	return ""
}
