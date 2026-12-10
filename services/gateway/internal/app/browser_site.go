package app

import (
	"net"
	"net/url"
	"strings"

	"golang.org/x/net/publicsuffix"
)

// BrowserRouteStaysOnSite reports whether a browser that was sent to
// expectedRaw and now shows currentRaw is still on the same site: the same
// registrable domain (eTLD+1, private suffixes such as github.io count as
// public), the same explicit port, and the same scheme or an http to https
// upgrade. A server redirect from bing.com to www.bing.com stays on the
// site; a move to another registrable domain does not. IP addresses and
// single-label hosts must match exactly.
func BrowserRouteStaysOnSite(expectedRaw, currentRaw string) bool {
	expected, expectedErr := url.Parse(strings.TrimSpace(expectedRaw))
	current, currentErr := url.Parse(strings.TrimSpace(currentRaw))
	if expectedErr != nil || currentErr != nil {
		return false
	}
	expectedScheme, currentScheme := strings.ToLower(expected.Scheme), strings.ToLower(current.Scheme)
	if !browserHTTPScheme(expectedScheme) || !browserHTTPScheme(currentScheme) ||
		expectedScheme != currentScheme && (expectedScheme != "http" || currentScheme != "https") ||
		expected.Port() != current.Port() {
		return false
	}
	expectedHost := strings.TrimSuffix(strings.ToLower(expected.Hostname()), ".")
	currentHost := strings.TrimSuffix(strings.ToLower(current.Hostname()), ".")
	if expectedHost == "" || currentHost == "" {
		return false
	}
	if expectedHost == currentHost {
		return true
	}
	if net.ParseIP(expectedHost) != nil || net.ParseIP(currentHost) != nil ||
		!strings.Contains(expectedHost, ".") || !strings.Contains(currentHost, ".") {
		return false
	}
	expectedSite, expectedErr := publicsuffix.EffectiveTLDPlusOne(expectedHost)
	currentSite, currentErr := publicsuffix.EffectiveTLDPlusOne(currentHost)
	return expectedErr == nil && currentErr == nil && expectedSite == currentSite
}

// BrowserURLOrigin returns scheme://host[:port] of an http(s) URL, or "".
func BrowserURLOrigin(raw string) string {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Hostname() == "" || !browserHTTPScheme(strings.ToLower(parsed.Scheme)) {
		return ""
	}
	return strings.ToLower(parsed.Scheme) + "://" + strings.ToLower(parsed.Host)
}

func browserHTTPScheme(scheme string) bool {
	return scheme == "http" || scheme == "https"
}
