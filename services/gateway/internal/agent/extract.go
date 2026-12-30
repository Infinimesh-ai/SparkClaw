package agent

import (
	"net/url"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"golang.org/x/net/publicsuffix"
)

func extractPath(content string) string {
	paths := extractPaths(content)
	if len(paths) > 0 {
		return paths[0]
	}
	return ""
}

func extractPaths(content string) []string {
	patterns := []*regexp.Regexp{
		regexp.MustCompile("`([^`]+)`"),
		regexp.MustCompile(`(?i)(?:read|open|summarize|读取|打开|总结)\s+([A-Za-z0-9_./\\-]+\.[A-Za-z0-9]+)`),
		regexp.MustCompile(`(?i)(?:delete|remove|删除|移除)\s+([A-Za-z0-9_./\\-]+\.[A-Za-z0-9]+)`),
		regexp.MustCompile(`[A-Za-z0-9_./\\-]+\.[A-Za-z0-9]+`),
	}
	seen := map[string]bool{}
	out := []string{}
	for _, pattern := range patterns {
		matches := pattern.FindAllStringSubmatchIndex(content, -1)
		for _, match := range matches {
			if len(match) < 2 {
				continue
			}
			start, end := match[0], match[1]
			if len(match) >= 4 && match[2] >= 0 && match[3] >= 0 {
				start, end = match[2], match[3]
			}
			value := content[start:end]
			value = strings.Trim(value, "`'\".,;:()[]{}")
			if value == "" || !looksLikeLocalPathToken(content, start, end, value) {
				continue
			}
			clean := filepath.Clean(value)
			if clean == "." || clean == "/" || clean == `\` || seen[clean] {
				continue
			}
			seen[clean] = true
			out = append(out, clean)
		}
	}
	return out
}

func looksLikeLocalPathToken(content string, start, end int, value string) bool {
	lower := strings.ToLower(value)
	if strings.Contains(lower, "://") || strings.Contains(value, "@") {
		return false
	}
	for _, prefix := range []string{"browser.", "files.", "memory.", "code.", "shell.", "notify."} {
		if strings.HasPrefix(lower, prefix) {
			return false
		}
	}
	tokenStart := strings.LastIndexAny(content[:start], " \t\r\n\"'`<>") + 1
	tokenEndRel := strings.IndexAny(content[end:], " \t\r\n\"'`<>")
	tokenEnd := len(content)
	if tokenEndRel >= 0 {
		tokenEnd = end + tokenEndRel
	}
	wholeToken := strings.ToLower(content[tokenStart:tokenEnd])
	if strings.Contains(wholeToken, "://") || strings.Contains(wholeToken, "@") {
		return false
	}
	prefixStart := start - 8
	if prefixStart < 0 {
		prefixStart = 0
	}
	if strings.Contains(strings.ToLower(content[prefixStart:start]), "://") {
		return false
	}
	if start > 0 && content[start-1] == '@' {
		return false
	}
	onlyNumericHost := true
	for _, ch := range value {
		if !(ch >= '0' && ch <= '9' || ch == '.' || ch == ':' || ch == '-') {
			onlyNumericHost = false
			break
		}
	}
	if onlyNumericHost {
		return false
	}
	return strings.Contains(value, ".")
}

func extractURLs(content string) []string {
	matches := regexp.MustCompile(`(?i)(?:https?://|www\.)[^\s<>"')，。！？；、（）「」『』【】《》“”]+`).FindAllString(content, -1)
	seen := map[string]bool{}
	out := []string{}
	for _, match := range matches {
		value := strings.TrimRight(match, ".,;!?，。！？")
		if strings.HasPrefix(strings.ToLower(value), "www.") {
			value = "https://" + value
		}
		if value != "" && !seen[value] {
			seen[value] = true
			out = append(out, value)
		}
	}
	return out
}

// Bare domains are accepted only for explicit browser navigation requests.
// An ICANN suffix avoids treating ordinary attachment names as web addresses.
func extractBrowserBareURLs(content string) []string {
	lower := strings.ToLower(content)
	if !workflowprofile.ContainsAny(lower, "浏览器", "browser") || !workflowprofile.ContainsAny(lower, "打开", "访问", "open", "visit") {
		return nil
	}
	pattern := regexp.MustCompile(`(?i)[a-z0-9](?:[a-z0-9-]*[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]*[a-z0-9])?)+(?:/[^\s<>"')，。！？；、]*)?`)
	seen := map[string]bool{}
	var out []string
	for _, match := range pattern.FindAllStringIndex(content, -1) {
		if match[0] > 0 && strings.ContainsRune("@/:._-", rune(content[match[0]-1])) {
			continue
		}
		raw := strings.TrimRight(content[match[0]:match[1]], ".,;!?，。！？")
		candidate, err := url.Parse("https://" + raw)
		if err != nil || candidate.Hostname() == "" {
			continue
		}
		suffix, icann := publicsuffix.PublicSuffix(strings.ToLower(candidate.Hostname()))
		if !icann || suffix == candidate.Hostname() || suffix == "" {
			continue
		}
		value := candidate.String()
		if !seen[value] {
			seen[value] = true
			out = append(out, value)
		}
	}
	return out
}

func isCodeInspectionTask(content string) bool {
	return workflowprofile.ContainsAny(content,
		"inspect repo", "read repo", "explain repo", "repo", "repository", "codebase",
		"failing test", "failed test", "test failure", "解释代码", "读代码",
	)
}

func isTerminalTask(content string) bool {
	return workflowprofile.ContainsAny(content,
		"shell", "terminal", "exec", "run command", "sandbox command",
		"run tests", "run test", "sandboxed test", "failing test", "failed test",
		"go test", "npm test", "pytest", "cargo test", "命令", "终端", "测试",
	)
}

func trimForEpisode(value string, limit int) string {
	value = strings.TrimSpace(value)
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	return string(runes[:limit]) + "..."
}

func firstURL(content string) string {
	urls := extractURLs(content)
	if len(urls) == 0 {
		return ""
	}
	return urls[0]
}
