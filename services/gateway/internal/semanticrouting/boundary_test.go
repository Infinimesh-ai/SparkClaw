package semanticrouting

import (
	"strings"
	"testing"
)

func withBoundaries(answer, search []Boundary) []Registration {
	registrations := testRegistrations()
	registrations[0].Semantics.Variants[0].Boundaries = answer
	registrations[1].Semantics.Variants[0].Boundaries = search
	return registrations
}

func TestCompileKeepsMutualBoundariesAndChangesRevision(t *testing.T) {
	plain, err := Compile(testCatalog(t), testRegistrations())
	if err != nil {
		t.Fatal(err)
	}
	graph, err := Compile(testCatalog(t), withBoundaries(
		[]Boundary{{To: " test.search#search ", Rule: " Facts that may have changed go to search. "}},
		[]Boundary{{To: "test.answer#answer", Rule: "Settled explanations stay with answer."}},
	))
	if err != nil {
		t.Fatal(err)
	}
	if graph.Revision() == plain.Revision() {
		t.Fatal("boundaries did not change the graph revision")
	}
	candidate, _ := graph.Candidate("test.answer#answer")
	if len(candidate.Boundaries) != 1 || candidate.Boundaries[0] != (Boundary{To: "test.search#search", Rule: "Facts that may have changed go to search."}) {
		t.Fatalf("boundary was not normalized and kept: %#v", candidate.Boundaries)
	}
	candidate.Boundaries[0].Rule = "mutated"
	again, _ := graph.Candidate("test.answer#answer")
	if again.Boundaries[0].Rule == "mutated" {
		t.Fatal("graph returned a shared boundary slice")
	}
}

func TestCompileRejectsInvalidBoundaries(t *testing.T) {
	reverse := []Boundary{{To: "test.answer#answer", Rule: "Settled explanations stay with answer."}}
	for name, registrations := range map[string][]Registration{
		"unknown":  withBoundaries([]Boundary{{To: "test.missing#read", Rule: "x"}}, reverse),
		"self":     withBoundaries([]Boundary{{To: "test.answer#answer", Rule: "x"}}, nil),
		"one-side": withBoundaries([]Boundary{{To: "test.search#search", Rule: "Current facts go to search."}}, nil),
		"empty":    withBoundaries([]Boundary{{To: "test.search#search", Rule: " "}}, reverse),
		"too-long": withBoundaries([]Boundary{{To: "test.search#search", Rule: strings.Repeat("长", MaxBoundaryRuleRunes+1)}}, reverse),
		"duplicate": withBoundaries([]Boundary{
			{To: "test.search#search", Rule: "a"}, {To: "test.search#search", Rule: "b"},
		}, reverse),
	} {
		if _, err := Compile(testCatalog(t), registrations); err == nil {
			t.Errorf("%s: compiler accepted an invalid boundary", name)
		}
	}
}

func TestCompileRejectsCapabilityNamesInTreeDescription(t *testing.T) {
	registrations := testRegistrations()
	registrations[0].Semantics.Variants[0].TreeDescription = "Answer stable facts; current prices belong to test.search."
	if _, err := Compile(testCatalog(t), registrations); err == nil || !strings.Contains(err.Error(), "use a boundary") {
		t.Fatalf("compiler accepted a free-text cross reference: %v", err)
	}
}
