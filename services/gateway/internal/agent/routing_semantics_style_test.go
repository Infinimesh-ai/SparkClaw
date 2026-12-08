package agent

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/capability"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/semanticrouting"
)

var intentRoutingHeldoutPath = filepath.Join("..", "..", "..", "..", "eval", "golden", "intent-routing-heldout.json")

// Style bounds for registered routing semantics. Positive examples are
// projected to the intent decision, so a variant with many more examples than
// its neighbours crowds the projection; keeping the counts in one band keeps
// the candidates comparable. Semantic boundaries (TreeDescription) say what a
// variant does and needs; distinctions from neighbours live in boundaries.
const (
	routingMinPositives       = 6
	routingMaxPositives       = 10
	routingMinNegatives       = 4
	routingMaxNegatives       = 10
	routingMaxTreeRunes       = 400
	routingMinHeldoutPerRoute = 3
)

type intentRoutingHeldoutCase struct {
	ID                 string `json:"id"`
	Language           string `json:"language"`
	Prompt             string `json:"prompt"`
	ExpectedCandidate  string `json:"expected_candidate"`
	Confusion          string `json:"confusion"`
	ExpectNoClearRoute bool   `json:"expect_no_clear_route"`
}

type intentRoutingHeldout struct {
	SchemaVersion string                     `json:"schema_version"`
	Scope         string                     `json:"scope"`
	Cases         []intentRoutingHeldoutCase `json:"cases"`
}

func loadIntentRoutingHeldout(t *testing.T) intentRoutingHeldout {
	t.Helper()
	raw, err := os.ReadFile(intentRoutingHeldoutPath)
	if err != nil {
		t.Fatal(err)
	}
	var corpus intentRoutingHeldout
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&corpus); err != nil {
		t.Fatal(err)
	}
	return corpus
}

func normalizeRoutingText(value string) string {
	return strings.ToLower(strings.Join(strings.Fields(value), " "))
}

func TestRoutingSemanticsStyle(t *testing.T) {
	graph, err := defaultWorkflowProfileRegistry().SemanticGraph(capability.MustDefaultCatalog())
	if err != nil {
		t.Fatal(err)
	}
	for _, candidate := range graph.Candidates() {
		if n := len(candidate.EmbedTexts); n < routingMinPositives || n > routingMaxPositives {
			t.Errorf("%s has %d positive examples, want %d-%d", candidate.ID, n, routingMinPositives, routingMaxPositives)
		}
		if n := len(candidate.HardNegatives); n < routingMinNegatives || n > routingMaxNegatives {
			t.Errorf("%s has %d hard negatives, want %d-%d", candidate.ID, n, routingMinNegatives, routingMaxNegatives)
		}
		if n := utf8.RuneCountInString(candidate.TreeDescription); n > routingMaxTreeRunes {
			t.Errorf("%s Tree description has %d runes, want at most %d; move distinctions into boundaries", candidate.ID, n, routingMaxTreeRunes)
		}
		if len(candidate.Boundaries) == 0 {
			t.Errorf("%s names no boundary toward a neighbouring candidate", candidate.ID)
		}
		positives := make(map[string]bool, len(candidate.EmbedTexts))
		for _, text := range candidate.EmbedTexts {
			positives[normalizeRoutingText(text)] = true
		}
		for _, text := range candidate.HardNegatives {
			if positives[normalizeRoutingText(text)] {
				t.Errorf("%s lists %q as both a positive and a hard negative", candidate.ID, text)
			}
		}
	}
}

func TestIntentRoutingHeldoutIsValidAndDisjoint(t *testing.T) {
	graph, err := defaultWorkflowProfileRegistry().SemanticGraph(capability.MustDefaultCatalog())
	if err != nil {
		t.Fatal(err)
	}
	corpus := loadIntentRoutingHeldout(t)
	if corpus.SchemaVersion != "intent_routing_heldout_v1" || len(corpus.Cases) == 0 {
		t.Fatalf("unexpected held-out corpus header: %q with %d cases", corpus.SchemaVersion, len(corpus.Cases))
	}
	examples := make(map[string]string)
	for _, entry := range routingExampleTexts(graph) {
		examples[normalizeRoutingText(entry.Text)] = entry.CandidateID
	}
	perCandidate := make(map[string]int)
	ids := make(map[string]bool, len(corpus.Cases))
	for _, sample := range corpus.Cases {
		if sample.ID == "" || ids[sample.ID] || strings.TrimSpace(sample.Prompt) == "" {
			t.Errorf("held-out case %q has a missing or duplicate identity or prompt", sample.ID)
		}
		ids[sample.ID] = true
		if owner, ok := examples[normalizeRoutingText(sample.Prompt)]; ok {
			t.Errorf("held-out case %s repeats a routing example of %s: %q", sample.ID, owner, sample.Prompt)
		}
		if sample.ExpectNoClearRoute != (sample.ExpectedCandidate == "") {
			t.Errorf("held-out case %s must set exactly one of expected_candidate and expect_no_clear_route", sample.ID)
		}
		for _, id := range []string{sample.ExpectedCandidate, sample.Confusion} {
			if _, ok := graph.Candidate(id); id != "" && !ok {
				t.Errorf("held-out case %s names unknown candidate %q", sample.ID, id)
			}
		}
		perCandidate[sample.ExpectedCandidate]++
	}
	for _, candidate := range graph.Candidates() {
		if perCandidate[candidate.ID] < routingMinHeldoutPerRoute {
			t.Errorf("%s has %d held-out cases, want at least %d", candidate.ID, perCandidate[candidate.ID], routingMinHeldoutPerRoute)
		}
	}
}

func TestTreeProjectionShowsOnlyEligibleBoundaries(t *testing.T) {
	projected := treeGraphProjection([]semanticrouting.Candidate{{
		ID: "a#read", TreeDescription: "A.",
		Boundaries: []semanticrouting.Boundary{{To: "b#read", Rule: "B things go to b."}, {To: "c#read", Rule: "C things go to c."}},
	}, {ID: "b#read", TreeDescription: "B."}})
	notFor, ok := projected[0]["not_for"].([]treeBoundaryProjection)
	if !ok || len(notFor) != 1 || notFor[0] != (treeBoundaryProjection{Requests: "B things go to b.", UseInstead: "b#read"}) {
		t.Fatalf("projection kept a boundary toward an ineligible candidate: %#v", projected[0]["not_for"])
	}
	if _, ok := projected[1]["not_for"]; ok {
		t.Fatal("projection added an empty boundary list")
	}
}

func TestRoutingBoundaryPairsResolve(t *testing.T) {
	registry := defaultWorkflowProfileRegistry()
	registrations := make([]semanticrouting.Registration, 0)
	for _, profile := range registry.sortedProfiles() {
		registrations = append(registrations, semanticrouting.Registration{Capability: profile.Capability(), Semantics: profile.RoutingSemantics()})
	}
	if skipped := attachRoutingBoundaries(registrations, routingBoundaryPairs); len(skipped) != 0 {
		t.Fatalf("boundary pairs name candidates outside the default registry: %#v", skipped)
	}
	seen := make(map[[2]string]bool, len(routingBoundaryPairs))
	for _, pair := range routingBoundaryPairs {
		key := [2]string{min(pair.A, pair.B), max(pair.A, pair.B)}
		if seen[key] {
			t.Errorf("boundary pair %s / %s is declared twice", pair.A, pair.B)
		}
		seen[key] = true
	}
}
