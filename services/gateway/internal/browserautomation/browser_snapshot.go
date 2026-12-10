package browserautomation

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/browserauth"
)

const browserSnapshotControlLimit = 24

type browserSnapshotRef struct {
	RawRef      string
	ExternalRef string
	Fingerprint string
	Role        string
	Name        string
	Clickable   bool
	Ordinal     int
	Score       int
	Index       int
	Evidence    map[string]any
	Truncated   bool
}

type browserSnapshotState struct {
	SnapshotID    string
	PageID        string
	URL           string
	Digest        string
	ContentDigest string
	ActionTaken   bool
	Refs          map[string]*browserSnapshotRef
	HasFrames     bool
}

func browserSnapshotID(generation uint64, pageID string, sequence uint64) string {
	pageNumber := strings.TrimPrefix(strings.TrimSpace(pageID), "page_")
	return fmt.Sprintf("snapshot_%d_%s_%d", generation, pageNumber, sequence)
}

func browserSnapshotControl(descriptor *browserSnapshotRef) map[string]any {
	control := map[string]any{
		"ref":             descriptor.ExternalRef,
		"short_ref":       descriptor.RawRef,
		"role":            descriptor.Role,
		"accessible_name": descriptor.Name,
		"fingerprint":     descriptor.Fingerprint[:16],
	}
	if descriptor.Ordinal > 1 {
		control["ordinal"] = descriptor.Ordinal
	}
	for key, value := range descriptor.Evidence {
		control[key] = value
	}
	return control
}

func inferBrowserSnapshotAuth(metadata map[string]any, title, pageURL string, refs []*browserSnapshotRef) map[string]any {
	result := cloneArgs(metadata)
	state := strings.ToLower(strings.TrimSpace(firstStringValue(result, "authState", "auth_state")))
	confidence := strings.ToLower(strings.TrimSpace(firstStringValue(result, "authConfidence", "auth_confidence")))
	if state == string(browserauth.Challenged) || state == string(browserauth.Authenticated) || confidence == "conflicting" {
		return result
	}
	page := browserauth.Snapshot{
		Title:      title,
		URL:        pageURL,
		Text:       firstStringValue(result, "text"),
		Tree:       firstStringValue(result, "tree"),
		Signals:    firstStringSliceValue(result["authSignals"], result["auth_signals"]),
		Confidence: confidence,
	}
	for _, ref := range refs {
		if ref == nil {
			continue
		}
		role := strings.ToLower(strings.TrimSpace(ref.Role))
		page.Controls = append(page.Controls, browserauth.SnapshotControl{Name: ref.Name, Role: role, Interactive: ref.Clickable || browserInteractiveRole(role)})
	}
	assessment := browserauth.ClassifySnapshot(page)
	result["authState"] = string(assessment.State)
	if assessment.Confidence != "" {
		result["authConfidence"] = assessment.Confidence
	}
	result["authSignals"] = assessment.Signals
	result["authChallengeDetected"] = assessment.State == browserauth.Challenged
	return result
}

func appendUniqueString(values []string, value string) []string {
	for _, current := range values {
		if current == value {
			return values
		}
	}
	return append(values, value)
}

func browserInteractiveRole(role string) bool {
	switch role {
	case "button", "link", "textbox", "input", "combobox", "checkbox", "radio", "menuitem", "tab", "option", "switch", "slider", "spinbutton":
		return true
	default:
		return false
	}
}

func buildBrowserSnapshotRefs(refs map[string]any, goal string) []*browserSnapshotRef {
	keys := make([]string, 0, len(refs))
	for rawRef := range refs {
		if browserRefNumber(rawRef) > 0 {
			keys = append(keys, rawRef)
		}
	}
	sort.Slice(keys, func(i, j int) bool {
		leftFrame, leftRef := browserRefParts(keys[i])
		rightFrame, rightRef := browserRefParts(keys[j])
		if leftFrame != rightFrame {
			return leftFrame < rightFrame
		}
		return leftRef < rightRef
	})
	ordinals := map[string]int{}
	result := make([]*browserSnapshotRef, 0, len(keys))
	for index, rawRef := range keys {
		values := mapValue(refs[rawRef])
		role := firstStringValue(values, "role")
		if role == "" {
			role = "control"
		}
		name := firstStringValue(values, "name", "accessible_name")
		clickable := boolValue(values["clickable"])
		ordinalKey := role + "\x00" + name
		ordinals[ordinalKey]++
		ordinal := ordinals[ordinalKey]
		fingerprint := snapshotRefFingerprint(role, name, ordinal)
		result = append(result, &browserSnapshotRef{
			RawRef: rawRef, Fingerprint: fingerprint, Role: role, Name: name, Clickable: clickable,
			Ordinal: ordinal, Score: scoreBrowserRef(role, name, goal, clickable), Index: index,
			Evidence: mapValue(values["evidence"]), Truncated: boolValue(values["evidence_truncated"]),
		})
	}
	return result
}

func projectBrowserTreeRefs(refs []*browserSnapshotRef) string {
	if len(refs) == 0 {
		return ""
	}
	lines := make([]string, 0, len(refs))
	for _, descriptor := range refs {
		role := strings.TrimSpace(descriptor.Role)
		if role == "" {
			role = "control"
		}
		line := "- " + role
		if descriptor.Name != "" {
			encoded, _ := json.Marshal(descriptor.Name)
			line += " " + string(encoded)
		}
		line += " [ref=" + descriptor.ExternalRef + "]"
		if descriptor.Clickable {
			line += " clickable"
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}

func scoreBrowserRef(role, name, goal string, clickable bool) int {
	role = strings.ToLower(strings.TrimSpace(role))
	name = strings.ToLower(strings.TrimSpace(name))
	goal = strings.ToLower(strings.TrimSpace(goal))
	score := 0
	if clickable || role == "button" || role == "link" || role == "textbox" || role == "input" || role == "combobox" || role == "checkbox" || role == "radio" || role == "menuitem" || role == "tab" || role == "option" || role == "switch" {
		score++
	}
	if goal == "" {
		return score
	}
	if name != "" && strings.Contains(goal, name) {
		score += 200
	}
	if name != "" && strings.Contains(name, goal) {
		score += 100
	}
	for _, token := range strings.Fields(goal) {
		if len([]rune(token)) > 1 && strings.Contains(name, token) {
			score += 30
		}
	}
	return score
}

func snapshotRefFingerprint(role, name string, ordinal int) string {
	digest := sha256.Sum256([]byte(role + "\x00" + name + "\x00" + strconv.Itoa(ordinal)))
	return hex.EncodeToString(digest[:])
}

func digestBrowserSnapshot(url, title, tree, pageText string, refs []*browserSnapshotRef) string {
	semantic := make([]map[string]any, 0, len(refs))
	for _, ref := range refs {
		semantic = append(semantic, map[string]any{"role": ref.Role, "name": ref.Name, "ordinal": ref.Ordinal})
	}
	raw, _ := json.Marshal(map[string]any{"url": url, "title": title, "tree": tree, "page_text": pageText, "refs": semantic})
	digest := sha256.Sum256(raw)
	return hex.EncodeToString(digest[:])
}

var browserElementRefPattern = regexp.MustCompile(`^(?:f([1-9][0-9]*))?e([1-9][0-9]*)$`)

func browserRefParts(value string) (int, int) {
	parts := browserElementRefPattern.FindStringSubmatch(value)
	if parts == nil {
		return 0, 0
	}
	frame := 0
	if parts[1] != "" {
		var err error
		frame, err = strconv.Atoi(parts[1])
		if err != nil {
			return 0, 0
		}
	}
	element, err := strconv.Atoi(parts[2])
	if err != nil {
		return 0, 0
	}
	return frame, element
}

func browserRefNumber(value string) int {
	_, element := browserRefParts(value)
	return element
}

func nonEmptyStrings(values ...string) []string {
	out := make([]string, 0, len(values))
	for _, value := range values {
		if value = strings.TrimSpace(value); value != "" {
			out = append(out, value)
		}
	}
	return out
}
