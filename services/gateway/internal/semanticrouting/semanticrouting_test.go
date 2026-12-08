package semanticrouting

import (
	"testing"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/capability"
)

func TestCompileBuildsStableCatalogGroundedCandidates(t *testing.T) {
	catalog := testCatalog(t)
	graph, err := Compile(catalog, testRegistrations())
	if err != nil {
		t.Fatal(err)
	}
	if graph.CatalogRevision() != "test.v1" || graph.Revision() == graph.CatalogRevision() || len(graph.Candidates()) != 2 {
		t.Fatalf("compiled graph identity is incomplete: revision=%q candidates=%#v", graph.Revision(), graph.Candidates())
	}
	candidate, ok := graph.Candidate("test.answer#answer")
	if !ok || candidate.Route.Operation != app.RouteOperationAnswer || len(candidate.CapabilityPath) != 2 || candidate.CapabilityPath[1] != "test.answer" {
		t.Fatalf("compiled candidate lost its Catalog identity: %#v", candidate)
	}
}

func TestCompileRejectsVariantOutsideCatalogContract(t *testing.T) {
	registrations := testRegistrations()
	registrations[0].Semantics.Variants[0].Route.Operation = app.RouteOperationDelete
	if _, err := Compile(testCatalog(t), registrations); err == nil {
		t.Fatal("graph compiler accepted an operation outside the Catalog contract")
	}
}

func TestDecideFromModelMapsTheThreeDecisions(t *testing.T) {
	_, eligible := testGraphAndCandidates(t)
	route, err := DecideFromModel(eligible, ModelDecisionRoute, []string{"test.search#search"})
	if err != nil || route.Verdict != VerdictClear || len(route.Candidates) != 1 || route.Candidates[0].ID != "test.search#search" || route.ReasonCode != ReasonModelRoute {
		t.Fatalf("route decision = %#v, %v", route, err)
	}
	clarify, err := DecideFromModel(eligible, ModelDecisionClarify, []string{"test.search#search", "test.answer#answer"})
	if err != nil || clarify.Verdict != VerdictAmbiguous || len(clarify.Candidates) != 2 || clarify.Candidates[0].ID != "test.search#search" || clarify.Candidates[1].ID != "test.answer#answer" {
		t.Fatalf("clarify decision lost the model's order: %#v, %v", clarify, err)
	}
	noRoute, err := DecideFromModel(eligible, ModelDecisionNoRoute, nil)
	if err != nil || noRoute.Verdict != VerdictLow || len(noRoute.Candidates) != 0 || noRoute.ReasonCode != ReasonModelNoRoute {
		t.Fatalf("no_route decision = %#v, %v", noRoute, err)
	}
	if blocked := Unavailable(); blocked.Verdict != VerdictBlocked || blocked.ReasonCode != ReasonModelUnavailable || len(blocked.Candidates) != 0 {
		t.Fatalf("unavailable decision = %#v", blocked)
	}
}

func TestDecideFromModelRejectsAnswersOutsideTheEligibleSet(t *testing.T) {
	_, eligible := testGraphAndCandidates(t)
	for _, tc := range []struct {
		decision ModelDecision
		ids      []string
	}{
		{ModelDecisionRoute, nil},
		{ModelDecisionRoute, []string{"test.unknown#x"}},
		{ModelDecisionRoute, []string{"test.search#search", "test.answer#answer"}},
		{ModelDecisionClarify, []string{"test.search#search"}},
		{ModelDecisionClarify, []string{"test.search#search", "test.search#search"}},
		{ModelDecisionClarify, []string{"test.search#search", "test.unknown#x"}},
		{ModelDecisionNoRoute, []string{"test.search#search"}},
		{"maybe", nil},
	} {
		if decision, err := DecideFromModel(eligible, tc.decision, tc.ids); err == nil {
			t.Fatalf("accepted %s %v as %#v", tc.decision, tc.ids, decision)
		}
	}
	// A candidate that exists in the graph but is not eligible for this
	// request cannot be chosen either.
	if _, err := DecideFromModel(eligible[:1], ModelDecisionRoute, []string{eligible[1].ID}); err == nil {
		t.Fatal("accepted a graph candidate outside the eligible set")
	}
}

func TestDefaultCalibrationBoundsOnlyTheRoutingCalls(t *testing.T) {
	calibration := DefaultCalibration()
	if calibration.DecisionTimeoutMS != 10000 || calibration.SplitTimeoutMS != 15000 || calibration.RoutingTimeoutMS != 45000 {
		t.Fatalf("default calibration = %#v", calibration)
	}
	for _, mutate := range []func(*Calibration){
		func(c *Calibration) { c.Revision = "" },
		func(c *Calibration) { c.DecisionTimeoutMS = 0 },
		func(c *Calibration) { c.SplitTimeoutMS = -1 },
		func(c *Calibration) { c.DecisionTimeoutMS = c.RoutingTimeoutMS + 1 },
	} {
		invalid := DefaultCalibration()
		mutate(&invalid)
		if err := invalid.Validate(); err == nil {
			t.Fatalf("accepted calibration %#v", invalid)
		}
	}
}

func testGraphAndCandidates(t *testing.T) (*Graph, []Candidate) {
	t.Helper()
	graph, err := Compile(testCatalog(t), testRegistrations())
	if err != nil {
		t.Fatal(err)
	}
	return graph, graph.EligibleCandidates(app.MessageSourceWeb)
}

func testRegistrations() []Registration {
	return []Registration{
		{
			Capability: "test.answer", Workflow: app.WorkflowContractRef{ID: "test.answer", Revision: 1},
			Semantics: WorkflowSemantics{Variants: []IntentVariant{{
				Key: "answer", ClarifyLabel: ClarifyLabel{ZH: "回答问题", EN: "Answer the question"}, Route: RouteTemplate{Operation: app.RouteOperationAnswer},
				EmbedTexts: []string{"explain a stable fact"}, TreeDescription: "Answer stable facts.", HardNegatives: []string{"current price"},
			}}},
		},
		{
			Capability: "test.search", Workflow: app.WorkflowContractRef{ID: "test.search", Revision: 1},
			Semantics: WorkflowSemantics{Variants: []IntentVariant{{
				Key: "search", ClarifyLabel: ClarifyLabel{ZH: "搜索信息", EN: "Search for information"}, Route: RouteTemplate{Operation: app.RouteOperationSearch, FactScope: app.RouteFactScopeCurrentInternet},
				EmbedTexts: []string{"find the current price"}, TreeDescription: "Search current facts.", HardNegatives: []string{"stable explanation"},
			}}},
		},
	}
}

func testCatalog(t *testing.T) capability.Catalog {
	t.Helper()
	answerWorkflow := app.WorkflowContractRef{ID: "test.answer", Revision: 1}
	searchWorkflow := app.WorkflowContractRef{ID: "test.search", Revision: 1}
	catalog, err := capability.NewCatalog("test.v1", []capability.Node{
		{ID: capability.RootID, Kind: capability.NodeBranch, Description: "test capabilities"},
		{ID: "test", ParentID: capability.RootID, Kind: capability.NodeBranch, Description: "test branch"},
		{ID: "test.answer", ParentID: "test", Kind: capability.NodeLeaf, Description: "stable answers", Workflow: &answerWorkflow,
			Route: &capability.RouteContract{Operations: []app.RouteOperation{app.RouteOperationAnswer}, RequireQuery: true}},
		{ID: "test.search", ParentID: "test", Kind: capability.NodeLeaf, Description: "current search", Workflow: &searchWorkflow,
			Route: &capability.RouteContract{Operations: []app.RouteOperation{app.RouteOperationSearch}, FactScopes: []app.RouteFactScope{app.RouteFactScopeCurrentInternet}, RequireQuery: true}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return catalog
}
