package emailautomation

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

// providerUnavailableScriptCodes are the codes the fixed scripts emit that
// intentionally classify as a provider outage: the browser runtime failed
// around the script rather than the page contract, the input, or the send
// verification. Every entry must still be emitted by some script.
var providerUnavailableScriptCodes = map[string]bool{
	"email_provider_unavailable":      true,
	"browser_extension_unavailable":   true,
	"browser_runtime_unavailable":     true,
	"email_browser_failed":            true,
	"email_probe_configuration_error": true,
	"email_tab_cleanup_failed":        true,
	"email_capture_unavailable":       true,
	"email_network_read_failed":       true,
	// The maintained native send could not be used before any dispatch
	// release (page, script or template unavailable); nothing was sent.
	"email_native_send_unavailable": true,
	"login_probe_browser_failure":   true,
	// The Controller envelope substitutes this code when a script error
	// carries no well-formed code of its own.
	"provider_script_failed": true,
	// The opt-in, redacted phase diagnostic uses this fallback when the
	// original exception has no safe code. It never proves a send outcome.
	"unavailable": true,
}

// providerUnavailableScriptCodeFamilies lists the template-built code
// families that cannot be enumerated statically; they classify as a provider
// outage by construction.
var providerUnavailableScriptCodeFamilies = map[string]bool{
	"${phase}_failed": true,
}

func TestScriptErrorCodesCoverEveryEmittedCode(t *testing.T) {
	emitted := map[string][]string{}
	root := filepath.Join(repositoryRoot(t), "tools", "mail-userscripts", "src")
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".mjs") {
			return err
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		relative, _ := filepath.Rel(root, path)
		for _, code := range userscriptErrorCodes(string(raw)) {
			emitted[code] = append(emitted[code], relative)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(emitted) < 20 {
		t.Fatalf("extracted only %d userscript error codes; the extractor no longer matches the scripts", len(emitted))
	}
	for _, code := range sortedKeys(emitted) {
		if normalizeScriptErrorCode(code) == app.ToolErrorEmailProviderUnavailable && !providerUnavailableScriptCodes[code] {
			t.Errorf("userscript code %q (%s) falls through to provider-unavailable; map it in scriptErrorCodes or allowlist it", code, strings.Join(emitted[code], ", "))
		}
	}
	for source := range scriptErrorCodes {
		if normalizeScriptErrorCode(source) != scriptErrorCodes[source] {
			t.Errorf("scriptErrorCodes entry %q is shadowed by the canonical pass-through", source)
		}
	}
}

// userscriptErrorCodes extracts the literal codes a mail userscript fails with.
func userscriptErrorCodes(source string) []string {
	codes := []string{}
	for _, pattern := range []*regexp.Regexp{
		regexp.MustCompile(`\b(?:fail|failure|MailError|errorResult)\(\s*['"]([a-z0-9_]{3,64})['"]`),
		regexp.MustCompile(`\bnew MailError\(\s*['"]([a-z0-9_]{3,64})['"]`),
	} {
		for _, match := range pattern.FindAllStringSubmatch(source, -1) {
			codes = append(codes, match[1])
		}
	}
	return codes
}

var (
	scriptErrorConstructorPattern = regexp.MustCompile(`new (?:QQMailScriptError|OutlookCliError|GmailCliError)\(\s*"([a-z0-9_]+)"`)
	// Browser-evaluated attachment checks throw Error with a bounded email code.
	scriptPageErrorPattern     = regexp.MustCompile(`new Error\(\s*["'](email_[a-z0-9_]+)["']`)
	scriptErrorFallbackPattern = regexp.MustCompile(`\b(?:fail|failure|error|networkError|managedSendError)\([^;\n]*\|\|\s*["']([a-z0-9_]+)["']\s*\)`)
	scriptErrorTemplatePattern = regexp.MustCompile("new QQMailScriptError\\(\\s*`([^`]*)`")
	envelopeCodePattern        = regexp.MustCompile(`\b(?:code|error):\s*["']([a-z0-9_]+)["']`)
	classifierReturnPattern    = regexp.MustCompile(`\breturn "([a-z0-9]+(?:_[a-z0-9]+)+)"`)
	codeParameterHelperPattern = regexp.MustCompile(`function (\w+)\(([^)]*)\)`)
	codeParameterPattern       = regexp.MustCompile(`^(?:errorCode|invalidCode|code)(?:\s*=\s*"([a-z0-9_]+)")?$`)
	literalArgumentPattern     = regexp.MustCompile(`^"([a-z0-9_]+)"$`)
)

// scriptErrorCodeLiterals extracts every failure code a provider script can
// place in the Controller failure envelope: literal error-class constructor
// codes, `code:` properties, classifier return values, and literal codes
// passed to helpers whose trailing parameter names the code to throw.
func scriptErrorCodeLiterals(source string) []string {
	codes := []string{}
	for _, match := range regexp.MustCompile(`\b(?:fail|failure|error|networkError|managedSendError)\(\s*["']([a-z0-9_]+)["']`).FindAllStringSubmatch(source, -1) {
		codes = append(codes, match[1])
	}
	for _, match := range scriptErrorConstructorPattern.FindAllStringSubmatch(source, -1) {
		codes = append(codes, match[1])
	}
	for _, pattern := range []*regexp.Regexp{scriptPageErrorPattern, scriptErrorFallbackPattern} {
		for _, match := range pattern.FindAllStringSubmatch(source, -1) {
			codes = append(codes, match[1])
		}
	}
	codes = append(codes, envelopeCodeLiterals(source)...)
	for _, match := range classifierReturnPattern.FindAllStringSubmatch(source, -1) {
		codes = append(codes, match[1])
	}
	for _, match := range codeParameterHelperPattern.FindAllStringSubmatch(source, -1) {
		parameters := strings.Split(match[2], ",")
		last := strings.TrimSpace(parameters[len(parameters)-1])
		parameter := codeParameterPattern.FindStringSubmatch(last)
		if parameter == nil {
			continue
		}
		if parameter[1] != "" {
			codes = append(codes, parameter[1])
		}
		codes = append(codes, trailingLiteralArguments(source, match[1])...)
	}
	return codes
}

func envelopeCodeLiterals(source string) []string {
	codes := []string{}
	for _, match := range envelopeCodePattern.FindAllStringSubmatch(source, -1) {
		codes = append(codes, match[1])
	}
	return codes
}

func scriptErrorCodeTemplates(source string) []string {
	families := []string{}
	for _, match := range scriptErrorTemplatePattern.FindAllStringSubmatch(source, -1) {
		families = append(families, match[1])
	}
	return families
}

// trailingLiteralArguments returns the literal final argument of every call
// to helper within source, skipping the helper's own declaration.
func trailingLiteralArguments(source, helper string) []string {
	codes := []string{}
	needle := helper + "("
	for offset := 0; ; {
		index := strings.Index(source[offset:], needle)
		if index < 0 {
			return codes
		}
		index += offset
		offset = index + len(needle)
		if index > 0 && (isIdentifierByte(source[index-1]) || strings.HasSuffix(source[:index], "function ")) {
			continue
		}
		arguments, ok := balancedArguments(source[offset:])
		if !ok {
			continue
		}
		last := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(arguments[len(arguments)-1]), ","))
		if match := literalArgumentPattern.FindStringSubmatch(last); match != nil {
			codes = append(codes, match[1])
		}
	}
}

// balancedArguments splits the text after an opening parenthesis into its
// top-level comma-separated arguments, stopping at the matching close.
func balancedArguments(text string) ([]string, bool) {
	depth := 0
	start := 0
	arguments := []string{}
	for index := 0; index < len(text); index++ {
		switch text[index] {
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			if depth == 0 {
				arguments = append(arguments, text[start:index])
				return arguments, true
			}
			depth--
		case ',':
			if depth == 0 {
				arguments = append(arguments, text[start:index])
				start = index + 1
			}
		}
	}
	return nil, false
}

func isIdentifierByte(value byte) bool {
	return value == '_' || value == '.' || value >= 'a' && value <= 'z' || value >= 'A' && value <= 'Z' || value >= '0' && value <= '9'
}

// The consumer validates error projections against the actual pinned package,
// so plain Go tests do not depend on an npm install or a sibling checkout.

func repositoryRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", "..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "tools", "mail-userscripts", "build.mjs")); err != nil {
		t.Fatalf("repository root %s has no mail userscripts: %v", root, err)
	}
	return root
}

func sortedKeys[V any](values map[string]V) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
